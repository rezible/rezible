package schematypes

import (
	"time"

	"github.com/google/uuid"
)

// WatchMatcherOp is how a watch label matcher compares a label's value.
type WatchMatcherOp string

const (
	WatchMatcherOpEq    WatchMatcherOp = "eq"
	WatchMatcherOpRegex WatchMatcherOp = "regex"
)

// WatchLabelMatcher selects series by one label. A regex value is RE2 and matches the whole label value.
type WatchLabelMatcher struct {
	Label string         `json:"label"`
	Op    WatchMatcherOp `json:"op"`
	Value string         `json:"value"`
}

// WatchCheckKind is what kind of check a watch runs.
type WatchCheckKind string

const (
	// WatchCheckProviderRead reads a metric from an installation.
	WatchCheckProviderRead WatchCheckKind = "provider_read"
)

// WatchCheckConfig is what a watch checks and how it judges it. A definition states it, and each watch it creates
// keeps its own copy. Exactly the struct Kind names is set.
type WatchCheckConfig struct {
	Kind         WatchCheckKind          `json:"kind"`
	ProviderRead *WatchProviderReadCheck `json:"provider_read,omitempty"`
}

// Thresholds are how the check's results are judged; zero when the check states none, which a watch's copy never
// does.
func (c WatchCheckConfig) Thresholds() WatchThresholds {
	if c.ProviderRead == nil || c.ProviderRead.Thresholds == nil {
		return WatchThresholds{}
	}
	return *c.ProviderRead.Thresholds
}

// WatchProviderReadKind is which read a provider read check makes.
type WatchProviderReadKind string

const (
	// WatchReadErrorRatio reads the ratio of errors to requests.
	WatchReadErrorRatio WatchProviderReadKind = "error_ratio"
)

// WatchProviderReadCheck reads a metric from one installation. Exactly the struct Read names is set.
type WatchProviderReadCheck struct {
	IntegrationID uuid.UUID              `json:"integration_id"`
	Read          WatchProviderReadKind  `json:"read"`
	ErrorRatio    *RequestErrorRatioRead `json:"error_ratio,omitempty"`
	// Thresholds are how the read is judged. A definition may leave them unset; a watch always has them.
	Thresholds *WatchThresholds `json:"thresholds,omitempty"`
	// Datasource and ReadEligibility are resolved when a watch is created. A definition leaves them empty. A watch
	// that could not read reads nothing and records why on every bucket.
	Datasource      string `json:"datasource,omitempty"`
	ReadEligibility string `json:"read_eligibility,omitempty"`
}

// RequestErrorRatioRead selects a service's handled requests and says which of them are errors. It is
// provider-neutral data: the metrics integration builds its queries from it.
type RequestErrorRatioRead struct {
	// RequestMetric is the name of a counter of handled requests.
	RequestMetric   string               `json:"request_metric"`
	ServiceMatchers []WatchLabelMatcher  `json:"service_matchers"`
	Errors          WatchErrorDefinition `json:"errors"`
}

// WatchErrorDefinitionKind is how a watch counts errors among the requests.
type WatchErrorDefinitionKind string

const (
	// WatchErrorLabelMatch counts the requests that also match ErrorMatchers.
	WatchErrorLabelMatch WatchErrorDefinitionKind = "label_match"
	// WatchErrorSeparateCounter reads ErrorMetric with the service matchers.
	WatchErrorSeparateCounter WatchErrorDefinitionKind = "separate_counter"
)

// WatchErrorDefinition says which of the filtered requests are errors.
type WatchErrorDefinition struct {
	Kind          WatchErrorDefinitionKind `json:"kind"`
	ErrorMatchers []WatchLabelMatcher      `json:"error_matchers,omitempty"`
	ErrorMetric   string                   `json:"error_metric,omitempty"`
}

// WatchVerificationFailure is why a watch metric definition failed verification.
type WatchVerificationFailure string

const (
	// WatchVerificationNoRequestSeries is a request query that matched no series. A watch also fails with it a
	// definition whose matched series had no requests in the hour.
	WatchVerificationNoRequestSeries WatchVerificationFailure = "no_request_series"
	// WatchVerificationErrorLabelAbsent is error matcher labels that no matched request series carries together.
	WatchVerificationErrorLabelAbsent WatchVerificationFailure = "error_label_absent"
	// WatchVerificationUnknownErrorMetric is an error counter the installation has no series of.
	WatchVerificationUnknownErrorMetric WatchVerificationFailure = "unknown_error_metric"
	// WatchVerificationInvalidSamples is a read that returned a negative or non-finite count.
	WatchVerificationInvalidSamples WatchVerificationFailure = "invalid_samples"
	// WatchVerificationReadFailed is a verification read that failed. FailureDetail is an
	// integrations.WatchReadFailureReason.
	WatchVerificationReadFailed WatchVerificationFailure = "read_failed"
)

// WatchVerification is the outcome of checking a watch metric definition against its metrics installation over
// the hour before CheckedAt.
type WatchVerification struct {
	CheckedAt time.Time `json:"checked_at"`
	// Failure is empty when the definition verified.
	Failure WatchVerificationFailure `json:"failure,omitempty"`
	// FailureDetail names what failed: the absent labels, the unknown metric, or the
	// integrations.WatchReadFailureReason. It holds only names the definition states or fixed values.
	FailureDetail string `json:"failure_detail,omitempty"`
	// Datasource identifies the datasource the check read, as the integration names it. A verification holds
	// only for that datasource.
	Datasource string `json:"datasource,omitempty"`
	// SeriesCount is the number of request series the definition matched.
	SeriesCount int `json:"series_count"`
	// Requests and Errors are the hour's counts, as the provider returned them.
	Requests float64 `json:"requests"`
	Errors   float64 `json:"errors"`
}

// Verified reports whether the definition passed.
func (v WatchVerification) Verified() bool {
	return v.Failure == ""
}

// ZeroTraffic reports whether the request query matched series that had no requests in the hour. The checks after
// the request query still ran, so a verification with zero traffic may have passed or failed; each caller decides
// whether zero traffic is enough.
func (v WatchVerification) ZeroTraffic() bool {
	return v.SeriesCount > 0 && v.Requests == 0
}

// WatchStatus is the state of a watch's current assessment of its check's results.
type WatchStatus string

const (
	// WatchStatusWatching is an assessment with results still to record and no confirmed regression.
	WatchStatusWatching WatchStatus = "watching"
	// WatchStatusClear is a complete evaluation with assessable results and no confirmed regression.
	WatchStatusClear WatchStatus = "clear"
	// WatchStatusRegression is a confirmed regression whose recovery is still being watched.
	WatchStatusRegression WatchStatus = "regression"
	// WatchStatusRecovered is a confirmed regression whose error rate returned within recovery tolerance.
	WatchStatusRecovered WatchStatus = "recovered"
	// WatchStatusRecoveryUnverified is a confirmed regression not seen to recover by its recovery cap or the
	// watch's end. It is never a recovery.
	WatchStatusRecoveryUnverified WatchStatus = "recovery_unverified"
	// WatchStatusUnassessable is a complete evaluation none of whose results could be assessed.
	WatchStatusUnassessable WatchStatus = "unassessable"
)

func (WatchStatus) Values() []string {
	return []string{
		string(WatchStatusWatching), string(WatchStatusClear), string(WatchStatusRegression),
		string(WatchStatusRecovered), string(WatchStatusRecoveryUnverified), string(WatchStatusUnassessable),
	}
}

// Confirmed reports whether the assessment confirmed a regression, whatever its recovery.
func (s WatchStatus) Confirmed() bool {
	return s == WatchStatusRegression || s == WatchStatusRecovered || s == WatchStatusRecoveryUnverified
}

// WatchCheckValues are a successful result's values. Exactly the struct of the watch's check kind is set.
type WatchCheckValues struct {
	ErrorRatio *WatchErrorRatioValues `json:"error_ratio,omitempty"`
}

// WatchErrorRatioValues are one bucket's request and error counts as the provider returned them.
type WatchErrorRatioValues struct {
	Requests float64 `json:"requests"`
	Errors   float64 `json:"errors"`
	// ErrorRate is Errors over Requests; nil without requests.
	ErrorRate *float64 `json:"error_rate,omitempty"`
}

// WatchCheckReason is why a result failed or found no signal, or why its watch did not assess it. It holds fixed
// values only: the constants below, an integrations.WatchReadFailureReason for a failed read, or the watch's read
// eligibility for a watch that could not read.
type WatchCheckReason string

const (
	// WatchReasonNoRequestSeries is a bucket the request query returned no series for.
	WatchReasonNoRequestSeries WatchCheckReason = "no_request_series"
	// WatchReasonInvalidSamples is a bucket a query returned a negative or non-finite count for.
	WatchReasonInvalidSamples WatchCheckReason = "invalid_samples"
	// WatchReasonLowBucketTraffic is an evaluation bucket with too few requests.
	WatchReasonLowBucketTraffic WatchCheckReason = "low_bucket_traffic"
	// WatchReasonLowBaselineTraffic is an evaluation bucket whose baseline hour had too few requests.
	WatchReasonLowBaselineTraffic WatchCheckReason = "low_baseline_traffic"
	// WatchReasonBaselineUnavailable is an evaluation bucket whose baseline hour has no bucket that was read.
	WatchReasonBaselineUnavailable WatchCheckReason = "baseline_unavailable"
	// WatchReasonReadLimit is a bucket skipped because the watch used its read limit.
	WatchReasonReadLimit WatchCheckReason = "read_limit"
	// WatchReasonDatasourceChanged is a bucket not read because the installation now reads another datasource.
	WatchReasonDatasourceChanged WatchCheckReason = "datasource_changed"
)

// WatchThresholds are the server constants a watch's check was created with, frozen onto it so it stays
// inspectable when the constants change.
type WatchThresholds struct {
	BucketMinutes             int `json:"bucket_minutes"`
	BaselineMinutes           int `json:"baseline_minutes"`
	EvaluationMinutes         int `json:"evaluation_minutes"`
	ProvisionalRolloutMinutes int `json:"provisional_rollout_minutes"`
	IngestionDelaySeconds     int `json:"ingestion_delay_seconds"`
	// MinBaselineRequests, MinBucketRequests and MinBucketErrors are the counts a bucket needs to qualify.
	MinBaselineRequests float64 `json:"min_baseline_requests"`
	MinBucketRequests   float64 `json:"min_bucket_requests"`
	MinBucketErrors     float64 `json:"min_bucket_errors"`
	// MinRateIncrease is how far above the baseline rate a qualifying bucket's rate is, as a fraction (0.01 is one
	// percentage point), and MinRateRatio how many times the baseline rate it is.
	MinRateIncrease float64 `json:"min_rate_increase"`
	MinRateRatio    float64 `json:"min_rate_ratio"`
	// ConfirmationBuckets is how many consecutive qualifying evaluation buckets confirm a regression.
	ConfirmationBuckets int `json:"confirmation_buckets"`
	// RecoveryRateRatio and RecoveryRateIncrease are the recovery tolerance: a recovery bucket is within it when its
	// rate is at most the larger of the baseline rate times the ratio and the baseline rate plus the increase.
	// RecoveryBuckets is how many consecutive recovery buckets within it, each with at least MinBucketRequests,
	// recover a finding, and RecoveryCapMinutes how long after confirmation recovery buckets are read.
	RecoveryRateRatio    float64 `json:"recovery_rate_ratio"`
	RecoveryRateIncrease float64 `json:"recovery_rate_increase"`
	RecoveryBuckets      int     `json:"recovery_buckets"`
	RecoveryCapMinutes   int     `json:"recovery_cap_minutes"`
	// MaxReads is how many provider queries the watch may send.
	MaxReads int `json:"max_reads"`
}
