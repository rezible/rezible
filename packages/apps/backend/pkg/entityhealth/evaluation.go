package entityhealth

import (
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
)

// Reading is what one poll of a check read for its window. Exactly the struct of the check's kind is set.
type Reading struct {
	Window            Window
	RequestErrorRatio *RequestErrorRatioReading
}

// RequestErrorRatioReading is one range read of a window's two buckets.
type RequestErrorRatioReading struct {
	// Failure is the safe reason the read failed, an integrations.WatchReadFailureReason; empty when it succeeded.
	// A failed read judges no bucket, whatever it returned.
	Failure schematypes.EntityHealthReason
	// Buckets are the buckets the read returned.
	Buckets []BucketCounts
	// ProviderReadID is the recorded provider read of the range, if any.
	ProviderReadID *uuid.UUID
}

// BucketCounts is one bucket's counts as the provider returned them, [Start, End).
type BucketCounts struct {
	Start time.Time
	End   time.Time
	// Missing is a bucket the request query returned no series for.
	Missing bool
	// Invalid is a bucket a query returned a negative or non-finite count for.
	Invalid  bool
	Requests float64
	// Errors is zero when the error query succeeded without a series for the bucket.
	Errors float64
}

// Assessment is the decision on one window of one check: the rule it judged, the evidence, the verdict and its
// reasons, whether the evidence was sufficient and when it expires. Once recorded it never changes; expiry and later
// edits only change the status derived from it.
type Assessment struct {
	// Config is the check's configuration when it was judged.
	Config     schematypes.EntityHealthCheckConfig
	Verdict    schematypes.EntityHealthVerdict
	Reasons    []schematypes.EntityHealthReason
	Sufficient bool
	Evidence   schematypes.EntityHealthEvidence
	EvidenceAt time.Time
	ValidUntil time.Time
}

// Evaluate judges a check's reading of its window against the check's configuration. The verdict describes the
// window alone: no earlier result contributes.
func Evaluate(config schematypes.EntityHealthCheckConfig, reading Reading) (*Assessment, error) {
	if configErr := ValidateConfig(config); configErr != nil {
		return nil, configErr
	}
	if reading.Window.End.Sub(reading.Window.Start) != PollInterval {
		return nil, fmt.Errorf("%w: a window is %s", errs.ErrInvalidInput, PollInterval)
	}
	assessment := &Assessment{
		Config:     config,
		EvidenceAt: reading.Window.EvidenceAt(),
		ValidUntil: reading.Window.ValidUntil(),
		Evidence:   schematypes.EntityHealthEvidence{Kind: config.Kind},
	}
	switch config.Kind {
	case schematypes.EntityHealthCheckRequestErrorRatio:
		if reading.RequestErrorRatio == nil {
			return nil, fmt.Errorf("%w: a request error ratio check needs a request error ratio reading", errs.ErrInvalidInput)
		}
		evidence := evaluateRequestErrorRatio(*config.RequestErrorRatio, reading.Window, *reading.RequestErrorRatio)
		assessment.Evidence.RequestErrorRatio = evidence
		assessment.Verdict, assessment.Reasons = requestErrorRatioVerdict(*evidence)
		assessment.Sufficient = evidence.Older.Assessable() && evidence.Newer.Assessable()
	}
	return assessment, nil
}

// evaluateRequestErrorRatio judges each of the window's buckets on its own. Counts are never pooled across them.
func evaluateRequestErrorRatio(config schematypes.RequestErrorRatioObjectiveConfig, window Window, reading RequestErrorRatioReading) *schematypes.RequestErrorRatioObjectiveEvidence {
	judge := func(start, end time.Time) schematypes.RequestErrorRatioBucket {
		bucket := schematypes.RequestErrorRatioBucket{Start: start, End: end}
		if reading.Failure != "" {
			return gap(bucket, reading.Failure)
		}
		for _, counts := range reading.Buckets {
			if counts.Start.Equal(start) && counts.End.Equal(end) {
				return judgeBucket(config, bucket, counts)
			}
		}
		return gap(bucket, schematypes.EntityHealthReasonIncompleteRange)
	}
	return &schematypes.RequestErrorRatioObjectiveEvidence{
		Older:          judge(window.Start, window.Middle()),
		Newer:          judge(window.Middle(), window.End),
		ProviderReadID: reading.ProviderReadID,
	}
}

// judgeBucket compares one bucket's counts with the rule. Low volume alone never breaches.
func judgeBucket(config schematypes.RequestErrorRatioObjectiveConfig, bucket schematypes.RequestErrorRatioBucket, counts BucketCounts) schematypes.RequestErrorRatioBucket {
	switch {
	case counts.Missing:
		return gap(bucket, schematypes.EntityHealthReasonNoSignal)
	case counts.Invalid || !validCount(counts.Requests) || !validCount(counts.Errors):
		return gap(bucket, schematypes.EntityHealthReasonInvalidCounts)
	}
	requests, errors := counts.Requests, counts.Errors
	bucket.Requests, bucket.Errors = &requests, &errors
	switch {
	case errors > requests:
		return gap(bucket, schematypes.EntityHealthReasonInvalidCounts)
	case requests < config.MinRequests:
		return gap(bucket, schematypes.EntityHealthReasonInsufficientTraffic)
	case errors/requests <= config.MaxErrorRatio:
		bucket.Result = schematypes.RequestErrorRatioBucketPass
	default:
		bucket.Result = schematypes.RequestErrorRatioBucketBreach
	}
	return bucket
}

func gap(bucket schematypes.RequestErrorRatioBucket, reason schematypes.EntityHealthReason) schematypes.RequestErrorRatioBucket {
	bucket.Result = schematypes.RequestErrorRatioBucketGap
	bucket.Reason = reason
	return bucket
}

func validCount(value float64) bool {
	return finite(value) && value >= 0
}

// requestErrorRatioVerdict judges the pair: two passes are healthy and two breaches unhealthy. A mixed pair is unknown, since one
// bucket can neither confirm a breach nor establish recovery, and a gap in either bucket is unknown with its reasons.
func requestErrorRatioVerdict(pair schematypes.RequestErrorRatioObjectiveEvidence) (schematypes.EntityHealthVerdict, []schematypes.EntityHealthReason) {
	older, newer := pair.Older, pair.Newer
	if !older.Assessable() || !newer.Assessable() {
		var reasons reasonList
		for _, bucket := range []schematypes.RequestErrorRatioBucket{older, newer} {
			if !bucket.Assessable() {
				reasons.add(bucket.Reason)
			}
		}
		return schematypes.EntityHealthUnknown, reasons
	}
	switch {
	case older.Result == newer.Result && older.Result == schematypes.RequestErrorRatioBucketPass:
		return schematypes.EntityHealthHealthy, nil
	case older.Result == newer.Result:
		return schematypes.EntityHealthUnhealthy, nil
	case newer.Result == schematypes.RequestErrorRatioBucketBreach:
		return schematypes.EntityHealthUnknown, []schematypes.EntityHealthReason{schematypes.EntityHealthReasonPendingConfirmation}
	default:
		return schematypes.EntityHealthUnknown, []schematypes.EntityHealthReason{schematypes.EntityHealthReasonPossibleRecovery}
	}
}

// reasonList is reasons in the order first given, each once.
type reasonList []schematypes.EntityHealthReason

func (l *reasonList) add(reasons ...schematypes.EntityHealthReason) {
	for _, reason := range reasons {
		if !slices.Contains(*l, reason) {
			*l = append(*l, reason)
		}
	}
}
