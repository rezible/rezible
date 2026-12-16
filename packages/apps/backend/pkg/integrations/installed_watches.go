package integrations

import (
	"context"
	"fmt"
	"time"

	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/watches"
)

// WatchMetricReader reads a watch's request and error counts. The integration builds every query
// from the provider-neutral definition and escapes every value; callers never pass query text.
type WatchMetricReader interface {
	// WatchDatasource identifies the datasource the installation reads watch metrics from now, as an opaque value
	// that changes whenever the datasource does. It returns why the installation cannot read watch metrics, without
	// calling the provider.
	WatchDatasource() (string, error)
	// VerifyWatchMetric checks the definition over the watches.VerificationWindow before params.End. A definition
	// that fails is a result with its failure, not an error; an error is a request that could not be made.
	VerifyWatchMetric(ctx context.Context, params WatchMetricVerifyParams) (*WatchMetricVerification, error)
	// ReadWatchBuckets reads the request and error counts of the aligned buckets in the range, one range read
	// each, from params.Datasource; it is ErrWatchDatasourceChanged when the installation now reads another. When
	// a read was sent and failed, the result is still returned beside the error, with the reads sent.
	ReadWatchBuckets(ctx context.Context, params WatchBucketReadParams) (*WatchBucketReadResult, error)
}

// ErrWatchDatasourceChanged is a watch read for a datasource the installation no longer reads.
var ErrWatchDatasourceChanged = fmt.Errorf("%w: the installation reads another datasource", errs.ErrConflict)

type WatchMetricVerifyParams struct {
	Definition schematypes.RequestErrorRatioRead
	End        time.Time
}

// WatchMetricVerification is a verification's outcome with the reads it made. Result names its Datasource and
// holds only safe values; ReadErr is the failed read's own error, for logs only.
type WatchMetricVerification struct {
	Result schematypes.WatchVerification
	// SeriesSample is a bounded, redacted sample of the matched request series, from SampleSeriesLabels. A
	// verification whose request read failed has none.
	SeriesSample []map[string]string
	Reads        []ReadRecord
	ReadErr      error
}

// MaxVerificationSeriesSample bounds the request series a verification samples.
const MaxVerificationSeriesSample = 5

// SampleSeriesLabels samples up to MaxVerificationSeriesSample distinct request series, each keeping only the
// labels the definition's service and error matchers name. Every other label may hold anything, so it is dropped.
func SampleSeriesLabels(definition schematypes.RequestErrorRatioRead, series []map[string]string) []map[string]string {
	named := make(map[string]bool)
	for _, matcher := range definition.ServiceMatchers {
		named[matcher.Label] = true
	}
	for _, matcher := range definition.Errors.ErrorMatchers {
		named[matcher.Label] = true
	}
	seen := make(map[string]bool)
	var sample []map[string]string
	for _, labels := range series {
		kept := make(map[string]string)
		for name, value := range labels {
			if named[name] {
				kept[name] = value
			}
		}
		key := fmt.Sprint(kept)
		if seen[key] {
			continue
		}
		seen[key] = true
		sample = append(sample, kept)
		if len(sample) == MaxVerificationSeriesSample {
			break
		}
	}
	return sample
}

// WatchBucketReadParams is a range of whole buckets, [Start, End), read from Datasource.
type WatchBucketReadParams struct {
	Definition schematypes.RequestErrorRatioRead
	// Datasource is the WatchDatasource the watch was verified against.
	Datasource string
	Start      time.Time
	End        time.Time
}

func (p WatchBucketReadParams) Validate() error {
	if p.Datasource == "" {
		return fmt.Errorf("%w: the datasource is required", errs.ErrInvalidInput)
	}
	if rangeErr := validateReadRange(p.Start, p.End); rangeErr != nil {
		return rangeErr
	}
	if p.End.Sub(p.Start)%watches.BucketSize != 0 {
		return fmt.Errorf("%w: the range must be whole buckets of %s", errs.ErrInvalidInput, watches.BucketSize)
	}
	return nil
}

// WatchBucketCounts is one bucket's counts, [Start, End). Counts are as the provider returned them, fractions
// included.
type WatchBucketCounts struct {
	Start time.Time
	End   time.Time
	// Missing is a bucket the request query returned no series for. Its counts are zero and mean nothing: a
	// missing request series is never zero traffic.
	Missing  bool
	Requests float64
	// Errors is zero when the error query returned no series for a bucket with requests, since an error series
	// often does not exist until the first error.
	Errors float64
	// Invalid is a bucket a query returned a negative or non-finite count for. Its counts are zero and mean
	// nothing.
	Invalid bool
}

// WatchReadFailureReason is why a provider read failed, safe to store and show: it never holds the provider's
// own message, a query or a URL.
type WatchReadFailureReason string

const (
	WatchReadTimeout          WatchReadFailureReason = "timeout"
	WatchReadResponseTooLarge WatchReadFailureReason = "response_too_large"
	WatchReadRejected         WatchReadFailureReason = "provider_rejected"
	WatchReadUnavailable      WatchReadFailureReason = "provider_unavailable"
)

type WatchBucketReadResult struct {
	// Buckets are every bucket of the range, oldest first.
	Buckets []WatchBucketCounts
	// RequestRead and ErrorRead are the reads that filled the buckets; ErrorRead is nil when it was not sent.
	RequestRead *ReadRecord
	ErrorRead   *ReadRecord
	// FailureReason is why a sent read failed, safe to store and show; empty when every read sent succeeded.
	FailureReason WatchReadFailureReason
}
