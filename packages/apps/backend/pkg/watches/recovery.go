package watches

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
)

// RecoveryCap is how long after confirmation a finding's recovery buckets are read.
const RecoveryCap = 4 * time.Hour

// assessedRecoveryBuckets is how many of the newest assessed recovery buckets the current error rate pools.
const assessedRecoveryBuckets = 2

// RecoveryStarts are the starts of a finding's recovery buckets: aligned to the evaluation's buckets, from the end of
// its last whole bucket, while they end by the recovery cap.
func RecoveryStarts(evalStart, evalEnd, recoveryEndsAt time.Time) []time.Time {
	start := evalStart.Add(time.Duration(len(BucketStarts(evalStart, evalEnd))) * BucketSize)
	return BucketStarts(start, recoveryEndsAt)
}

// RecoveryDeadline is when an active finding's recovery is decided whatever has been read: once the bucket ending
// at its cap is ingested. A finding not recovered by then is unverified, even when its evaluation, extended by a
// late finish, has not yet ended and no recovery bucket was read.
func RecoveryDeadline(recoveryEndsAt time.Time) time.Time {
	return recoveryEndsAt.Add(IngestionDelay)
}

// RecoveryEndsAt is a regression's recovery cap from when it was confirmed.
func RecoveryEndsAt(thresholds schematypes.WatchThresholds, confirmedAt time.Time) time.Time {
	return confirmedAt.Add(time.Duration(thresholds.RecoveryCapMinutes) * time.Minute)
}

// RecoveryTolerance is the highest error rate a recovery bucket may have to be within tolerance: the larger of
// the baseline rate times the ratio and the baseline rate plus the increase. Dropping below the regression's ratio
// is not enough.
func (c Comparison) RecoveryTolerance() float64 {
	baseline := c.Baseline.Rate()
	return max(baseline*c.Thresholds.RecoveryRateRatio, baseline+c.Thresholds.RecoveryRateIncrease)
}

// ClassifyRecovery is what a recovery bucket's counts show: recovered within tolerance with enough requests,
// elevated above it, and inadequate traffic with too few requests, which is never a recovery.
func (c Comparison) ClassifyRecovery(requests, errors float64) (CheckStatus, schematypes.WatchCheckReason) {
	switch {
	case c.Baseline.ReadBuckets == 0:
		return CheckMissing, schematypes.WatchReasonBaselineUnavailable
	case requests < c.Thresholds.MinBucketRequests:
		return CheckInadequateTraffic, schematypes.WatchReasonLowBucketTraffic
	case errors/requests <= c.RecoveryTolerance():
		return CheckRecovered, ""
	}
	return CheckElevated, ""
}

type RecoveryVerdict string

const (
	RecoveryVerdictRecovered        RecoveryVerdict = "recovered"
	RecoveryVerdictUnchangedOrWorse RecoveryVerdict = "unchanged_or_worse"
	RecoveryVerdictUnknown          RecoveryVerdict = "unknown"
)

// RecoveryMeasurement is a settled regression's recovery verdict.
type RecoveryMeasurement struct {
	Verdict RecoveryVerdict
	// Peak and Current are the highest qualifying evaluation rate and the pooled rate of the newest assessed
	// recovery buckets; Current is set only when there were enough of them.
	Peak    *float64
	Current *float64
}

// MeasureRecovery is the recovery verdict of a settled regression whose recovery was decided at finishedAt. A
// watch assessed recovered is recovered, as it decided it; otherwise the two newest assessed recovery buckets
// before finishedAt show no recovery, and fewer is unknown. A watch that finished unverified is never recovered.
func (j JudgedResults) MeasureRecovery(status schematypes.WatchStatus, finishedAt time.Time) RecoveryMeasurement {
	measurement := RecoveryMeasurement{Verdict: RecoveryVerdictUnknown}
	for i, result := range j.Results {
		judgment := j.Judgments[i]
		if result.Phase != wcr.PhaseEvaluation || !judgment.InWindow || judgment.Status != CheckQualifying {
			continue
		}
		values := ErrorRatioValues(result)
		if values == nil || values.Requests <= 0 {
			continue
		}
		if rate := values.Errors / values.Requests; measurement.Peak == nil || rate > *measurement.Peak {
			measurement.Peak = &rate
		}
	}

	if status == schematypes.WatchStatusRecovered {
		measurement.Verdict = RecoveryVerdictRecovered
		return measurement
	}

	var requests, errors float64
	assessed := 0
	for i := len(j.Results) - 1; i >= 0 && assessed < assessedRecoveryBuckets; i-- {
		result := j.Results[i]
		if result.Phase != wcr.PhaseRecovery || !result.BucketStart.Before(finishedAt) {
			continue
		}
		values := ErrorRatioValues(result)
		if !j.Judgments[i].Status.Assessed() || values == nil {
			continue
		}
		requests += values.Requests
		errors += values.Errors
		assessed++
	}
	if assessed < assessedRecoveryBuckets || requests <= 0 || measurement.Peak == nil {
		return measurement
	}
	current := errors / requests
	measurement.Current = &current
	measurement.Verdict = RecoveryVerdictUnchangedOrWorse
	return measurement
}

// RecoveryObservationIDs are the IDs of the results a settled regression's recovery was measured from: its
// qualifying evaluation results in the window and every recovery result starting before finishedAt.
func (j JudgedResults) RecoveryObservationIDs(finishedAt time.Time) []uuid.UUID {
	var ids []uuid.UUID
	for i, result := range j.Results {
		switch result.Phase {
		case wcr.PhaseEvaluation:
			if judgment := j.Judgments[i]; judgment.InWindow && judgment.Status == CheckQualifying {
				ids = append(ids, result.ID)
			}
		case wcr.PhaseRecovery:
			if result.BucketStart.Before(finishedAt) {
				ids = append(ids, result.ID)
			}
		}
	}
	return ids
}

// Summary states the verdict with the rates it was decided on, against the baseline rate.
func (m RecoveryMeasurement) Summary(baselineRate float64) string {
	percent := func(rate float64) string { return fmt.Sprintf("%.1f%%", rate*100) }
	switch m.Verdict {
	case RecoveryVerdictRecovered:
		return fmt.Sprintf("The error rate returned within recovery tolerance of its %s baseline.", percent(baselineRate))
	case RecoveryVerdictUnchangedOrWorse:
		if m.Peak != nil && m.Current != nil {
			return fmt.Sprintf("The error rate did not recover: %s baseline, %s peak, %s at the end of the recovery watch.",
				percent(baselineRate), percent(*m.Peak), percent(*m.Current))
		}
	}
	return "Recovery could not be measured: fewer than two recovery buckets were assessed."
}
