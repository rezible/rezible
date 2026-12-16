// Package watches holds the pure rules of watches: the limits of a definition and its check, the fixed windows and
// thresholds frozen onto each watch, how a watch's results are judged and assessed, and the reads a watch costs.
package watches

import (
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
)

// Fixed windows. They are server constants, frozen onto each watch's check when the watch is created.
const (
	// BucketSize is the length of one bucket of request and error counts.
	BucketSize = 5 * time.Minute
	// BaselineWindow is how long before a deployment its baseline is read.
	BaselineWindow = 60 * time.Minute
	// EvaluationWindow is how long after a deployment finishes it is watched.
	EvaluationWindow = 60 * time.Minute
	// VerificationWindow is how far back verifying a definition reads.
	VerificationWindow = 60 * time.Minute
	// ReadsPerBucket is the request and error queries a bucket costs.
	ReadsPerBucket = 2
)

// Limits of a watch metric definition.
const (
	MaxServiceMatchers    = 8
	MaxErrorMatchers      = 4
	MaxMatcherValueLength = 200
	// MaxNameLength bounds metric and label names.
	MaxNameLength = 200
)

var (
	metricNamePattern = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelNamePattern  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// ReadEstimate is what one deployment's watch reads.
type ReadEstimate struct {
	// PerDeployment is the reads of the baseline hour and an evaluation window with no rollout time.
	PerDeployment int
	// PerRolloutBucket is the reads added per BucketSize of rollout between start and finish.
	PerRolloutBucket int
	// PerRecoveryBucket is the reads per BucketSize of recovery while a finding stays active.
	PerRecoveryBucket int
}

// EstimateReads is the read cost of one deployment's watch: one read each of requests and errors for the
// whole baseline hour, and the same per evaluation bucket.
func EstimateReads() ReadEstimate {
	evaluationBuckets := int(EvaluationWindow / BucketSize)
	return ReadEstimate{
		PerDeployment:     ReadsPerBucket + ReadsPerBucket*evaluationBuckets,
		PerRolloutBucket:  ReadsPerBucket,
		PerRecoveryBucket: ReadsPerBucket,
	}
}

// ValidateScope checks that a definition's or a watch's scope names an environment, an entity or both.
func ValidateScope(scope rez.WatchScopeParams) error {
	if scope.EnvironmentID == nil && scope.EntityID == nil {
		return errs.New(errs.CodeInvalidInput, "Scope the watch to an environment, an entity or both.")
	}
	return nil
}

// DefinitionCheck is a valid check as a definition stores it: what a watch resolves when it is created, its
// datasource and whether it may read, is left empty.
func DefinitionCheck(check schematypes.WatchCheckConfig) schematypes.WatchCheckConfig {
	read := *check.ProviderRead
	read.Datasource = ""
	read.ReadEligibility = ""
	check.ProviderRead = &read
	return check
}

// ValidateCheckConfig checks a definition's check against the limits: exactly the struct its kind and read name
// is set, and the error ratio read is within the limits. Errors are errs.CodeInvalidInput with a message for people.
func ValidateCheckConfig(check schematypes.WatchCheckConfig) error {
	if check.Kind != schematypes.WatchCheckProviderRead || check.ProviderRead == nil {
		return invalid("A watch's check is a provider read.")
	}
	read := check.ProviderRead
	if read.IntegrationID == uuid.Nil {
		return invalid("Choose the metrics installation the watch reads.")
	}
	if read.Read != schematypes.WatchReadErrorRatio || read.ErrorRatio == nil {
		return invalid("A watch's provider read is an error ratio.")
	}
	return ValidateErrorRatioRead(*read.ErrorRatio)
}

// ValidateErrorRatioRead checks an error ratio read against the limits.
func ValidateErrorRatioRead(ratio schematypes.RequestErrorRatioRead) error {
	if !validMetricName(ratio.RequestMetric) {
		return invalid("The request metric %q is not a metric name.", ratio.RequestMetric)
	}
	if len(ratio.ServiceMatchers) == 0 || len(ratio.ServiceMatchers) > MaxServiceMatchers {
		return invalid("A watch needs 1 to %d service matchers.", MaxServiceMatchers)
	}
	if matchersErr := validateMatchers(ratio.ServiceMatchers); matchersErr != nil {
		return matchersErr
	}
	errorDefinition := ratio.Errors
	switch errorDefinition.Kind {
	case schematypes.WatchErrorLabelMatch:
		if errorDefinition.ErrorMetric != "" {
			return invalid("Errors matched by label have no error metric.")
		}
		if len(errorDefinition.ErrorMatchers) == 0 || len(errorDefinition.ErrorMatchers) > MaxErrorMatchers {
			return invalid("Errors matched by label need 1 to %d error matchers.", MaxErrorMatchers)
		}
		return validateMatchers(errorDefinition.ErrorMatchers)
	case schematypes.WatchErrorSeparateCounter:
		if len(errorDefinition.ErrorMatchers) > 0 {
			return invalid("Errors read from a separate counter have no error matchers.")
		}
		if !validMetricName(errorDefinition.ErrorMetric) {
			return invalid("The error metric %q is not a metric name.", errorDefinition.ErrorMetric)
		}
		return nil
	default:
		return invalid("Errors are matched by label or read from a separate counter.")
	}
}

func validateMatchers(matchers []schematypes.WatchLabelMatcher) error {
	for _, matcher := range matchers {
		if len(matcher.Label) > MaxNameLength || !labelNamePattern.MatchString(matcher.Label) {
			return invalid("The label %q is not a label name.", matcher.Label)
		}
		length := utf8.RuneCountInString(matcher.Value)
		if length == 0 || length > MaxMatcherValueLength {
			return invalid("The value for %q must be 1 to %d characters.", matcher.Label, MaxMatcherValueLength)
		}
		switch matcher.Op {
		case schematypes.WatchMatcherOpEq:
		case schematypes.WatchMatcherOpRegex:
			if _, compileErr := regexp.Compile(matcher.Value); compileErr != nil {
				return invalid("The pattern for %q is not a valid regular expression.", matcher.Label)
			}
		default:
			return invalid("The matcher for %q must be eq or regex.", matcher.Label)
		}
	}
	return nil
}

func validMetricName(name string) bool {
	return len(name) <= MaxNameLength && metricNamePattern.MatchString(name)
}

func invalid(format string, args ...any) error {
	return errs.New(errs.CodeInvalidInput, fmt.Sprintf(format, args...))
}

// WatchCheck is a watch's copy of its definition's check: with the definition's thresholds, or DefaultThresholds when
// it sets none, and the datasource the watch reads and whether it could read when it was created.
func WatchCheck(definition schematypes.WatchCheckConfig, datasource string, eligibility rez.WatchReadEligibility) schematypes.WatchCheckConfig {
	check := definition
	if definition.ProviderRead != nil {
		read := *definition.ProviderRead
		if read.Thresholds == nil {
			thresholds := DefaultThresholds()
			read.Thresholds = &thresholds
		}
		read.Datasource = datasource
		read.ReadEligibility = string(eligibility)
		check.ProviderRead = &read
	}
	return check
}

// SameScope is whether two scopes, each an optional environment and an optional entity, name the same ones.
func SameScope(environmentID, entityID, otherEnvironmentID, otherEntityID *uuid.UUID) bool {
	same := func(a, b *uuid.UUID) bool {
		return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
	}
	return same(environmentID, otherEnvironmentID) && same(entityID, otherEntityID)
}

// EligibilityInput is the state a watch's reads depend on.
type EligibilityInput struct {
	// VerifiedAt is set when the current definition passed verification.
	VerifiedAt   *time.Time
	Verification schematypes.WatchVerification
	// IntegrationRemoved is set when the check's installation no longer exists.
	IntegrationRemoved bool
	// Datasource is the installation's current WatchDatasource; empty when the installation cannot read watch
	// metrics now.
	Datasource string
}

// Eligibility is whether a watch may read now. A verification holds only for the datasource it was made against, so a changed datasource makes the watch ineligible until it is verified again.
func Eligibility(in EligibilityInput) rez.WatchReadEligibility {
	switch {
	case in.IntegrationRemoved:
		return rez.WatchReadIntegrationRemoved
	case in.Datasource == "":
		return rez.WatchReadInstallationUnavailable
	case in.VerifiedAt == nil:
		return rez.WatchReadNotVerified
	case in.Verification.Datasource != in.Datasource:
		return rez.WatchReadStaleDatasource
	default:
		return rez.WatchReadEligible
	}
}
