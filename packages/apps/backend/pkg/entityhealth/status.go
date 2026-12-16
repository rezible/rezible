package entityhealth

import (
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

// CheckInput is what is stored about one configured check of a profile's current version.
type CheckInput struct {
	Check *ent.EntityHealthCheck
	// BindingInvalid is a check whose read binding is known to be invalid until it is verified and confirmed again.
	BindingInvalid bool
	// Latest is the check's latest assessment by evidence time in the profile's current version; nil when it has
	// none.
	Latest *ent.EntityHealthAssessment
}

// StatusAt is the check's status at asOf. A known invalid binding overrides even a fresh assessment, and an
// assessment expires at its ValidUntil whether or not a later poll ran.
func (c CheckInput) StatusAt(asOf time.Time) rez.EntityHealthCheckStatus {
	status := rez.EntityHealthCheckStatus{Check: c.Check, Verdict: schematypes.EntityHealthUnknown, Latest: c.Latest}
	switch {
	case c.BindingInvalid:
		status.Reasons = []schematypes.EntityHealthReason{schematypes.EntityHealthReasonBindingRevalidationRequired}
	case c.Latest == nil:
		status.Reasons = []schematypes.EntityHealthReason{schematypes.EntityHealthReasonAwaitingFirstSample}
	case !asOf.Before(c.Latest.ValidUntil):
		status.Reasons = []schematypes.EntityHealthReason{schematypes.EntityHealthReasonExpired}
	default:
		status.Verdict = c.Latest.Verdict
		status.Reasons = c.Latest.Reasons
		status.Covered = c.Latest.Sufficient
	}
	return status
}

// EnvironmentState is whether the profile's environment is watched.
type EnvironmentState string

const (
	EnvironmentWatched  EnvironmentState = "watched"
	EnvironmentPassive  EnvironmentState = "passive"
	EnvironmentArchived EnvironmentState = "archived"
)

// EnvironmentStateOf is the environment's state.
func EnvironmentStateOf(env *ent.Environment) EnvironmentState {
	switch {
	case env.ArchivedAt != nil:
		return EnvironmentArchived
	case env.WatchMode == environment.WatchModeWatched:
		return EnvironmentWatched
	default:
		return EnvironmentPassive
	}
}

// ProfileStateOf is the profile's state; unconfigured for none.
func ProfileStateOf(profile *ent.EntityHealthProfile) rez.EntityHealthProfileState {
	switch {
	case profile == nil:
		return rez.EntityHealthProfileUnconfigured
	case profile.RetiredAt != nil:
		return rez.EntityHealthProfileRetired
	case profile.Enabled:
		return rez.EntityHealthProfileEnabled
	default:
		return rez.EntityHealthProfileDisabled
	}
}

// HealthInput is what is stored about an entity's health in one environment.
type HealthInput struct {
	Profile     rez.EntityHealthProfileState
	Environment EnvironmentState
	// Checks are the checks of the profile's current version.
	Checks []CheckInput
}

// HealthAt is the entity's health at asOf. A profile or environment that does not poll makes every check unknown
// for that reason. Otherwise any unhealthy check makes the entity unhealthy, even with gaps elsewhere, and the entity
// is healthy only when it has a check and every check is healthy.
func (in HealthInput) HealthAt(asOf time.Time) rez.EntityHealth {
	health := rez.EntityHealth{AsOf: asOf, ProfileState: in.Profile, Verdict: schematypes.EntityHealthUnknown, Total: len(in.Checks)}
	if reason, inactive := in.inactiveReason(); inactive {
		health.Reasons = []schematypes.EntityHealthReason{reason}
		for _, check := range in.Checks {
			health.Checks = append(health.Checks, rez.EntityHealthCheckStatus{
				Check:   check.Check,
				Verdict: schematypes.EntityHealthUnknown,
				Reasons: health.Reasons,
				Latest:  check.Latest,
			})
		}
		return health
	}
	if len(in.Checks) == 0 {
		health.Reasons = []schematypes.EntityHealthReason{schematypes.EntityHealthReasonNoChecks}
		return health
	}

	healthy, unhealthy := 0, false
	var reasons reasonList
	for _, check := range in.Checks {
		status := check.StatusAt(asOf)
		health.Checks = append(health.Checks, status)
		if status.Covered {
			health.Covered++
		}
		switch status.Verdict {
		case schematypes.EntityHealthHealthy:
			healthy++
		case schematypes.EntityHealthUnhealthy:
			unhealthy = true
		default:
			reasons.add(status.Reasons...)
		}
	}
	switch {
	case unhealthy:
		health.Verdict = schematypes.EntityHealthUnhealthy
	case healthy == len(in.Checks):
		health.Verdict = schematypes.EntityHealthHealthy
	}
	health.Reasons = reasons
	return health
}

// inactiveReason is why the profile does not poll, if it does not. Only an enabled profile in a watched environment
// polls: an environment in any other state is not watched, and a profile in any other state is not enabled.
func (in HealthInput) inactiveReason() (schematypes.EntityHealthReason, bool) {
	switch {
	case in.Profile == rez.EntityHealthProfileUnconfigured:
		return schematypes.EntityHealthReasonUnconfigured, true
	case in.Profile == rez.EntityHealthProfileRetired:
		return schematypes.EntityHealthReasonProfileRetired, true
	case in.Environment == EnvironmentArchived:
		return schematypes.EntityHealthReasonEnvironmentArchived, true
	case in.Environment != EnvironmentWatched:
		return schematypes.EntityHealthReasonEnvironmentPassive, true
	case in.Profile != rez.EntityHealthProfileEnabled:
		return schematypes.EntityHealthReasonProfileDisabled, true
	}
	return "", false
}
