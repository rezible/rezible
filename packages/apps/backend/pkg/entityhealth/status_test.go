package entityhealth

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

// assessed is a check's recorded assessment of the pair, read at the window's due time on the schedule.
func assessed(t *testing.T, config schematypes.EntityHealthCheckConfig, schedule Schedule, dueAt time.Time, older, newer *BucketCounts) *ent.EntityHealthAssessment {
	t.Helper()
	window, due := schedule.LatestWindow(dueAt)
	require.True(t, due)
	assessment := evaluate(t, config, readingOf(window, older, newer))
	return &ent.EntityHealthAssessment{
		ID:         uuid.New(),
		Config:     assessment.Config,
		Verdict:    assessment.Verdict,
		Reasons:    assessment.Reasons,
		Sufficient: assessment.Sufficient,
		Evidence:   assessment.Evidence,
		EvidenceAt: assessment.EvidenceAt,
		ValidUntil: assessment.ValidUntil,
	}
}

func enabled(checks ...CheckInput) HealthInput {
	return HealthInput{Profile: rez.EntityHealthProfileEnabled, Environment: EnvironmentWatched, Checks: checks}
}

func checkOf(latest *ent.EntityHealthAssessment) CheckInput {
	return CheckInput{Check: &ent.EntityHealthCheck{ID: uuid.New()}, Latest: latest}
}

func TestWorkedExample(t *testing.T) {
	onePercent := errorRatioConfig(0.01)
	schedule := Schedule{Anchor: testActivation}
	// check is the checkout check with its latest assessment of the profile's current version.
	check := func(latest *ent.EntityHealthAssessment) HealthInput {
		return enabled(checkOf(latest))
	}
	requireHealth := func(input HealthInput, asOf time.Time, verdict schematypes.EntityHealthVerdict, covered int, reasons ...schematypes.EntityHealthReason) {
		t.Helper()
		health := input.HealthAt(asOf)
		require.Equal(t, verdict, health.Verdict)
		require.Equal(t, covered, health.Covered)
		require.Equal(t, 1, health.Total)
		if len(reasons) == 0 {
			reasons = nil
		}
		require.Equal(t, reasons, health.Reasons)
	}

	requireHealth(check(nil), at(10, 0), schematypes.EntityHealthUnknown, 0, schematypes.EntityHealthReasonAwaitingFirstSample)

	first := assessed(t, onePercent, schedule, at(10, 12), counted(5, 1000), counted(10, 1000))
	requireHealth(check(first), at(10, 12), schematypes.EntityHealthHealthy, 1)

	breached := assessed(t, onePercent, schedule, at(10, 22), counted(30, 1000), counted(20, 1000))
	requireHealth(check(breached), at(10, 22), schematypes.EntityHealthUnhealthy, 1)

	noSignal := assessed(t, onePercent, schedule, at(10, 32), counted(4, 1000), &BucketCounts{Missing: true})
	requireHealth(check(noSignal), at(10, 32), schematypes.EntityHealthUnknown, 0, schematypes.EntityHealthReasonNoSignal)

	beforeOutage := assessed(t, onePercent, schedule, at(10, 42), counted(5, 1000), counted(5, 1000))
	require.Equal(t, at(10, 40), beforeOutage.EvidenceAt)
	requireHealth(check(beforeOutage), at(10, 42), schematypes.EntityHealthHealthy, 1)
	requireHealth(check(beforeOutage), at(11, 0).Add(-time.Nanosecond), schematypes.EntityHealthHealthy, 1)
	requireHealth(check(beforeOutage), at(11, 0), schematypes.EntityHealthUnknown, 0, schematypes.EntityHealthReasonExpired)
	require.Equal(t, schematypes.EntityHealthHealthy, beforeOutage.Verdict, "expiry leaves the recorded verdict")

	resumed := assessed(t, onePercent, schedule, at(11, 2), counted(8, 1000), counted(8, 1000))
	require.Equal(t, at(10, 50), resumed.Evidence.RequestErrorRatio.Older.Start)
	requireHealth(check(resumed), at(11, 2), schematypes.EntityHealthHealthy, 1)

	// The threshold edit starts version 2 at 11:05 with no assessment.
	halfPercent := errorRatioConfig(0.005)
	edited := Schedule{Anchor: at(11, 5)}
	requireHealth(check(nil), at(11, 5), schematypes.EntityHealthUnknown, 0, schematypes.EntityHealthReasonAwaitingFirstSample)

	versionTwo := assessed(t, halfPercent, edited, at(11, 17), counted(8, 1000), counted(8, 1000))
	require.Equal(t, at(11, 5), versionTwo.Evidence.RequestErrorRatio.Older.Start)
	requireHealth(check(versionTwo), at(11, 17), schematypes.EntityHealthUnhealthy, 1)
	require.Equal(t, 0.01, resumed.Config.RequestErrorRatio.MaxErrorRatio, "the earlier assessment keeps its rule")
	require.Equal(t, schematypes.EntityHealthHealthy, resumed.Verdict)
}

func TestHealthAt(t *testing.T) {
	config := errorRatioConfig(0.01)
	schedule := Schedule{Anchor: testActivation}
	// Assessments of the 10:10–10:20 window are current until 10:40; the 10:00–10:10 window expired at 10:30.
	asOf := at(10, 32)
	healthy := assessed(t, config, schedule, at(10, 22), counted(5, 1000), counted(5, 1000))
	unhealthy := assessed(t, config, schedule, at(10, 22), counted(30, 1000), counted(30, 1000))
	gap := assessed(t, config, schedule, at(10, 22), counted(0, 10), counted(5, 1000))
	pendingConfirmation := assessed(t, config, schedule, at(10, 22), counted(5, 1000), counted(30, 1000))
	possibleRecovery := assessed(t, config, schedule, at(10, 22), counted(30, 1000), counted(5, 1000))
	expired := assessed(t, config, schedule, at(10, 12), counted(5, 1000), counted(5, 1000))

	t.Run("a current unhealthy check wins over gaps elsewhere", func(t *testing.T) {
		health := enabled(checkOf(gap), checkOf(unhealthy), checkOf(nil), checkOf(healthy)).HealthAt(asOf)

		require.Equal(t, schematypes.EntityHealthUnhealthy, health.Verdict)
		require.Equal(t, 2, health.Covered, "the unhealthy and healthy checks have sufficient evidence")
		require.Equal(t, 4, health.Total)
		require.Equal(t, []schematypes.EntityHealthReason{
			schematypes.EntityHealthReasonInsufficientTraffic, schematypes.EntityHealthReasonAwaitingFirstSample,
		}, health.Reasons)
	})

	t.Run("every check must be healthy", func(t *testing.T) {
		require.Equal(t, schematypes.EntityHealthHealthy, enabled(checkOf(healthy), checkOf(healthy)).HealthAt(asOf).Verdict)

		health := enabled(checkOf(healthy), checkOf(expired)).HealthAt(asOf)
		require.Equal(t, schematypes.EntityHealthUnknown, health.Verdict)
		require.Equal(t, []schematypes.EntityHealthReason{schematypes.EntityHealthReasonExpired}, health.Reasons)
		require.Equal(t, 1, health.Covered)
	})

	t.Run("a mixed pair counts toward coverage but is unknown", func(t *testing.T) {
		for _, mixed := range []*ent.EntityHealthAssessment{pendingConfirmation, possibleRecovery} {
			health := enabled(checkOf(mixed)).HealthAt(asOf)
			require.Equal(t, schematypes.EntityHealthUnknown, health.Verdict)
			require.Equal(t, 1, health.Covered)
		}
	})

	t.Run("a mixed pair after an unhealthy pair is unknown", func(t *testing.T) {
		// The previous poll breached twice; only the latest assessment is current.
		previous := assessed(t, config, schedule, at(10, 12), counted(30, 1000), counted(30, 1000))
		require.Equal(t, schematypes.EntityHealthUnhealthy, enabled(checkOf(previous)).HealthAt(at(10, 12)).Verdict)
		health := enabled(checkOf(possibleRecovery)).HealthAt(at(10, 22))
		require.Equal(t, schematypes.EntityHealthUnknown, health.Verdict)
		require.Equal(t, []schematypes.EntityHealthReason{schematypes.EntityHealthReasonPossibleRecovery}, health.Reasons)
	})

	t.Run("breaches on either side of a poll boundary do not confirm together", func(t *testing.T) {
		earlier := assessed(t, config, schedule, at(10, 12), counted(5, 1000), counted(30, 1000))
		later := assessed(t, config, schedule, at(10, 22), counted(30, 1000), counted(5, 1000))
		require.Equal(t, schematypes.EntityHealthUnknown, enabled(checkOf(earlier)).HealthAt(at(10, 12)).Verdict)
		require.Equal(t, schematypes.EntityHealthUnknown, enabled(checkOf(later)).HealthAt(at(10, 22)).Verdict)
	})

	t.Run("a known invalid binding overrides a fresh assessment", func(t *testing.T) {
		invalid := checkOf(unhealthy)
		invalid.BindingInvalid = true
		health := enabled(invalid, checkOf(healthy)).HealthAt(asOf)

		require.Equal(t, schematypes.EntityHealthUnknown, health.Verdict)
		require.Equal(t, []schematypes.EntityHealthReason{schematypes.EntityHealthReasonBindingRevalidationRequired}, health.Reasons)
		require.Equal(t, 1, health.Covered)
		require.Same(t, unhealthy, health.Checks[0].Latest, "the latest assessment is still referenced")
	})

	inactive := map[string]struct {
		input  HealthInput
		reason schematypes.EntityHealthReason
	}{
		"an unconfigured profile":      {HealthInput{Profile: rez.EntityHealthProfileUnconfigured, Environment: EnvironmentWatched}, schematypes.EntityHealthReasonUnconfigured},
		"a disabled profile":           {HealthInput{Profile: rez.EntityHealthProfileDisabled, Environment: EnvironmentWatched}, schematypes.EntityHealthReasonProfileDisabled},
		"a retired profile":            {HealthInput{Profile: rez.EntityHealthProfileRetired, Environment: EnvironmentWatched}, schematypes.EntityHealthReasonProfileRetired},
		"a passive environment":        {HealthInput{Profile: rez.EntityHealthProfileDisabled, Environment: EnvironmentPassive}, schematypes.EntityHealthReasonEnvironmentPassive},
		"an archived environment":      {HealthInput{Profile: rez.EntityHealthProfileDisabled, Environment: EnvironmentArchived}, schematypes.EntityHealthReasonEnvironmentArchived},
		"an unknown profile state":     {HealthInput{Profile: "paused", Environment: EnvironmentWatched}, schematypes.EntityHealthReasonProfileDisabled},
		"no profile state":             {HealthInput{Environment: EnvironmentWatched}, schematypes.EntityHealthReasonProfileDisabled},
		"an unknown environment state": {HealthInput{Profile: rez.EntityHealthProfileEnabled, Environment: "draining"}, schematypes.EntityHealthReasonEnvironmentPassive},
		"no environment state":         {HealthInput{Profile: rez.EntityHealthProfileEnabled}, schematypes.EntityHealthReasonEnvironmentPassive},
	}
	for name, tc := range inactive {
		t.Run(name+" is unknown", func(t *testing.T) {
			input := tc.input
			if input.Profile != rez.EntityHealthProfileUnconfigured {
				input.Checks = []CheckInput{checkOf(healthy)}
			}
			health := input.HealthAt(asOf)

			require.Equal(t, schematypes.EntityHealthUnknown, health.Verdict)
			require.Equal(t, []schematypes.EntityHealthReason{tc.reason}, health.Reasons)
			require.Zero(t, health.Covered)
			for _, status := range health.Checks {
				require.Equal(t, schematypes.EntityHealthUnknown, status.Verdict)
				require.False(t, status.Covered)
			}
		})
	}

	t.Run("a profile without checks is unknown", func(t *testing.T) {
		health := enabled().HealthAt(asOf)
		require.Equal(t, schematypes.EntityHealthUnknown, health.Verdict)
		require.Equal(t, []schematypes.EntityHealthReason{schematypes.EntityHealthReasonNoChecks}, health.Reasons)
	})
}
