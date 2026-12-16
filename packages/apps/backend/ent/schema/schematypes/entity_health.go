package schematypes

import (
	"time"

	"github.com/google/uuid"
)

// EntityHealthCheckKind is what kind of objective an entity health check judges. It discriminates both the check's
// configuration and its assessments' evidence.
type EntityHealthCheckKind string

const (
	// EntityHealthCheckRequestErrorRatio is a maximum ratio of errors to requests in each five-minute bucket.
	EntityHealthCheckRequestErrorRatio EntityHealthCheckKind = "request_error_ratio"
)

// EntityHealthCheckConfig is what an entity health check reads and the rule it judges against. Exactly the struct
// Kind names is set.
type EntityHealthCheckConfig struct {
	Kind              EntityHealthCheckKind             `json:"kind"`
	RequestErrorRatio *RequestErrorRatioObjectiveConfig `json:"request_error_ratio,omitempty"`
}

// RequestErrorRatioObjectiveConfig is a verified request error ratio read with an absolute rule. Each bucket's ratio
// must be at most MaxErrorRatio, and is only meaningful with at least MinRequests requests in the bucket.
type RequestErrorRatioObjectiveConfig struct {
	IntegrationID uuid.UUID `json:"integration_id"`
	// Datasource is the installation's WatchDatasource the read was verified against.
	Datasource string                `json:"datasource"`
	Read       RequestErrorRatioRead `json:"read"`
	// MaxErrorRatio is in [0, 1].
	MaxErrorRatio float64 `json:"max_error_ratio"`
	// MinRequests is the positive request count per five-minute bucket below which a bucket is not assessable.
	MinRequests float64 `json:"min_requests"`
}

// EntityHealthVerdict is whether an entity, or one of its checks, meets its declared responsibilities.
type EntityHealthVerdict string

const (
	EntityHealthHealthy   EntityHealthVerdict = "healthy"
	EntityHealthUnhealthy EntityHealthVerdict = "unhealthy"
	EntityHealthUnknown   EntityHealthVerdict = "unknown"
)

// EntityHealthReason is why a verdict is what it is, or why a bucket is a gap. It holds fixed values only: the
// constants below, or an integrations.WatchReadFailureReason for a failed provider read.
type EntityHealthReason string

const (
	// EntityHealthReasonIncompleteRange is a bucket the provider read did not return.
	EntityHealthReasonIncompleteRange EntityHealthReason = "incomplete_range"
	// EntityHealthReasonNoSignal is a bucket the request query returned no series for.
	EntityHealthReasonNoSignal EntityHealthReason = "no_signal"
	// EntityHealthReasonInvalidCounts is a bucket with a negative or non-finite count, or more errors than requests.
	EntityHealthReasonInvalidCounts EntityHealthReason = "invalid_counts"
	// EntityHealthReasonInsufficientTraffic is a bucket with fewer requests than the check's minimum, zero included.
	EntityHealthReasonInsufficientTraffic EntityHealthReason = "insufficient_traffic"
	// EntityHealthReasonPendingConfirmation is a pass followed by a breach.
	EntityHealthReasonPendingConfirmation EntityHealthReason = "pending_confirmation"
	// EntityHealthReasonPossibleRecovery is a breach followed by a pass. It never establishes recovery.
	EntityHealthReasonPossibleRecovery EntityHealthReason = "possible_recovery"

	// EntityHealthReasonAwaitingFirstSample is a check with no assessment in its profile's current version.
	EntityHealthReasonAwaitingFirstSample EntityHealthReason = "awaiting_first_sample"
	// EntityHealthReasonExpired is a check whose latest assessment is past its expiry.
	EntityHealthReasonExpired EntityHealthReason = "expired"
	// EntityHealthReasonBindingRevalidationRequired is a check whose read binding is known to be invalid.
	EntityHealthReasonBindingRevalidationRequired EntityHealthReason = "binding_revalidation_required"

	// EntityHealthReasonUnconfigured is an entity with no health profile in the environment.
	EntityHealthReasonUnconfigured EntityHealthReason = "unconfigured"
	// EntityHealthReasonProfileDisabled is a profile that is not enabled.
	EntityHealthReasonProfileDisabled EntityHealthReason = "profile_disabled"
	// EntityHealthReasonProfileRetired is a profile retired by a merge.
	EntityHealthReasonProfileRetired EntityHealthReason = "profile_retired"
	// EntityHealthReasonEnvironmentPassive is an environment that is neither watched nor archived.
	EntityHealthReasonEnvironmentPassive EntityHealthReason = "environment_passive"
	// EntityHealthReasonEnvironmentArchived is an archived environment.
	EntityHealthReasonEnvironmentArchived EntityHealthReason = "environment_archived"
	// EntityHealthReasonNoChecks is a profile without checks.
	EntityHealthReasonNoChecks EntityHealthReason = "no_checks"
)

// EntityHealthEvidence is the summary of what an assessment measured. Kind is its check's kind, and exactly the
// struct it names is set.
type EntityHealthEvidence struct {
	Kind              EntityHealthCheckKind               `json:"kind"`
	RequestErrorRatio *RequestErrorRatioObjectiveEvidence `json:"request_error_ratio,omitempty"`
}

// RequestErrorRatioObjectiveEvidence is the two consecutive five-minute buckets one poll read in one range read.
type RequestErrorRatioObjectiveEvidence struct {
	Older RequestErrorRatioBucket `json:"older"`
	Newer RequestErrorRatioBucket `json:"newer"`
	// ProviderReadID is the provider read of the range; nil when no read was recorded.
	ProviderReadID *uuid.UUID `json:"provider_read_id,omitempty"`
}

// RequestErrorRatioBucketResult is how one bucket compares with the rule.
type RequestErrorRatioBucketResult string

const (
	RequestErrorRatioBucketPass   RequestErrorRatioBucketResult = "pass"
	RequestErrorRatioBucketBreach RequestErrorRatioBucketResult = "breach"
	// RequestErrorRatioBucketGap is a bucket that cannot be judged. Its Reason says why.
	RequestErrorRatioBucketGap RequestErrorRatioBucketResult = "gap"
)

// RequestErrorRatioBucket is one bucket's bounds, result and counts, [Start, End). Counts are as the provider
// returned them, fractions included, and absent when the provider returned none that are valid.
type RequestErrorRatioBucket struct {
	Start    time.Time                     `json:"start"`
	End      time.Time                     `json:"end"`
	Result   RequestErrorRatioBucketResult `json:"result"`
	Reason   EntityHealthReason            `json:"reason,omitempty"`
	Requests *float64                      `json:"requests,omitempty"`
	Errors   *float64                      `json:"errors,omitempty"`
}

// Assessable reports whether the bucket was judged against the rule.
func (b RequestErrorRatioBucket) Assessable() bool {
	return b.Result == RequestErrorRatioBucketPass || b.Result == RequestErrorRatioBucketBreach
}

func (EntityHealthCheckKind) Values() []string {
	return []string{string(EntityHealthCheckRequestErrorRatio)}
}

func (EntityHealthVerdict) Values() []string {
	return []string{string(EntityHealthHealthy), string(EntityHealthUnhealthy), string(EntityHealthUnknown)}
}

// EntityHealthAttribution is a manager's confirmation of the subject a check's read measures: the entity,
// environment and optional segment its selectors isolate, as verified against the installation's datasource.
type EntityHealthAttribution struct {
	ConfirmedBy   uuid.UUID  `json:"confirmed_by"`
	ConfirmedAt   time.Time  `json:"confirmed_at"`
	EntityID      uuid.UUID  `json:"entity_id"`
	EnvironmentID uuid.UUID  `json:"environment_id"`
	SegmentID     *uuid.UUID `json:"segment_id,omitempty"`
	// Verification is the server-side verification the confirmation was accepted with.
	Verification WatchVerification `json:"verification"`
}

// EntityHealthBindingInvalidation is why a check's read binding is known to be invalid. The check reads nothing
// until it is verified and confirmed again.
type EntityHealthBindingInvalidation string

const (
	// EntityHealthBindingDatasourceChanged is an installation that now reads another datasource, or none.
	EntityHealthBindingDatasourceChanged EntityHealthBindingInvalidation = "datasource_changed"
	// EntityHealthBindingSegmentArchived is a check scoped to a segment that was archived.
	EntityHealthBindingSegmentArchived EntityHealthBindingInvalidation = "segment_archived"
	// EntityHealthBindingIntegrationRemoved is an installation that was deleted.
	EntityHealthBindingIntegrationRemoved EntityHealthBindingInvalidation = "integration_removed"
	// EntityHealthBindingEntityMerged is a check whose entity was merged into another, so its attribution no longer
	// names the subject it measures.
	EntityHealthBindingEntityMerged EntityHealthBindingInvalidation = "entity_merged"
)

func (EntityHealthBindingInvalidation) Values() []string {
	return []string{
		string(EntityHealthBindingDatasourceChanged),
		string(EntityHealthBindingSegmentArchived),
		string(EntityHealthBindingIntegrationRemoved),
		string(EntityHealthBindingEntityMerged),
	}
}
