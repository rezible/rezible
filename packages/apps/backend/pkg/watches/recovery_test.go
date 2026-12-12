package watches

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/ent/schema/schematypes"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
)

func TestClassifyRecovery(t *testing.T) {
	// A 2% baseline: recovery tolerance is max(2% x 1.25, 2% + 0.5 pp) = 2.5%.
	comparison := Comparison{Thresholds: DefaultThresholds(), Baseline: Baseline{Requests: 10000, Errors: 200, ReadBuckets: 12}}
	cases := []struct {
		name     string
		requests float64
		errors   float64
		status   CheckStatus
		reason   schematypes.WatchCheckReason
	}{
		{"still at the regression's rate is elevated", 1000, 80, CheckElevated, ""},
		{"below twice the baseline but above tolerance is elevated", 1000, 35, CheckElevated, ""},
		{"within tolerance is recovered", 1000, 22, CheckRecovered, ""},
		{"at tolerance is recovered", 1000, 25, CheckRecovered, ""},
		{"too few requests is never recovered", 99, 0, CheckInadequateTraffic, schematypes.WatchReasonLowBucketTraffic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, reason := comparison.ClassifyRecovery(tc.requests, tc.errors)
			assert.Equal(t, tc.status, status)
			assert.Equal(t, tc.reason, reason)
		})
	}
	t.Run("a low baseline tolerates half a point", func(t *testing.T) {
		low := Comparison{Thresholds: DefaultThresholds(), Baseline: Baseline{Requests: 10000, Errors: 10, ReadBuckets: 12}}
		assert.InDelta(t, 0.006, low.RecoveryTolerance(), 1e-9)
	})
}

func TestRecoveryStartsFollowTheEvaluationBuckets(t *testing.T) {
	evalStart := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	// A 67-minute evaluation has 13 whole buckets; recovery continues on the same grid from 11:05, while buckets
	// end by the cap.
	starts := RecoveryStarts(evalStart, evalStart.Add(67*time.Minute), evalStart.Add(82*time.Minute))
	assert.Equal(t, []time.Time{evalStart.Add(65 * time.Minute), evalStart.Add(70 * time.Minute), evalStart.Add(75 * time.Minute)}, starts)
}

func judge(a *assessmentAt) JudgedResults {
	return JudgeErrorRatio(DefaultThresholds(), a.at(60), a.results)
}

func TestMeasureRecovery(t *testing.T) {
	// The evaluation buckets are cc qq from minute 0; recovery buckets follow from minute 20.
	regression := func(recovery string) *assessmentAt {
		a := newAssessmentAt().evaluation("ccqq")
		return a.recovery(a.at(20), recovery)
	}
	cases := []struct {
		name   string
		status schematypes.WatchStatus
		kinds  string
		want   RecoveryVerdict
	}{
		{"two recovered buckets recover", schematypes.WatchStatusRecovered, "err", RecoveryVerdictRecovered},
		{"a recovered watch is recovered even when its recovery buckets are missing or short", schematypes.WatchStatusRecovered, "rn", RecoveryVerdictRecovered},
		{"an improvement short of recovery is unchanged or worse", schematypes.WatchStatusRecoveryUnverified, "eer", RecoveryVerdictUnchangedOrWorse},
		{"fewer than two assessed recovery buckets is unknown", schematypes.WatchStatusRecoveryUnverified, "en", RecoveryVerdictUnknown},
		{"an unverified watch is never recovered, even within tolerance", schematypes.WatchStatusRecoveryUnverified, "rr", RecoveryVerdictUnchangedOrWorse},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := regression(tc.kinds)
			assert.Equal(t, tc.want, judge(a).MeasureRecovery(tc.status, a.at(100)).Verdict)
		})
	}

	t.Run("no qualifying evaluation result is unknown", func(t *testing.T) {
		a := newAssessmentAt().evaluation("cc")
		a.recovery(a.at(10), "ee")
		measurement := judge(a).MeasureRecovery(schematypes.WatchStatusRecoveryUnverified, a.at(100))
		assert.Equal(t, RecoveryVerdictUnknown, measurement.Verdict)
		assert.Nil(t, measurement.Peak)
	})

	t.Run("an out-of-window evaluation result never sets the peak", func(t *testing.T) {
		a := newAssessmentAt().evaluation(strings.Repeat("q", 12))
		a.counts(wcr.PhaseEvaluation, a.at(60), 1000, 900)
		a.recovery(a.at(65), "ee")
		measurement := judge(a).MeasureRecovery(schematypes.WatchStatusRecoveryUnverified, a.at(100))
		require.NotNil(t, measurement.Peak)
		assert.InDelta(t, 0.05, *measurement.Peak, 1e-9)
	})

	t.Run("a recovery result starting at the finish is excluded", func(t *testing.T) {
		a := regression("eer")
		measurement := judge(a).MeasureRecovery(schematypes.WatchStatusRecoveryUnverified, a.at(30))
		require.NotNil(t, measurement.Current)
		assert.InDelta(t, 0.05, *measurement.Current, 1e-9)
	})

	t.Run("only the newest two assessed buckets contribute to the weighted rate", func(t *testing.T) {
		a := regression("een")
		a.counts(wcr.PhaseRecovery, a.at(35), 9000, 90)
		measurement := judge(a).MeasureRecovery(schematypes.WatchStatusRecoveryUnverified, a.at(100))
		require.NotNil(t, measurement.Current)
		assert.InDelta(t, 140.0/10000, *measurement.Current, 1e-9)
	})
}

func TestRecoveryObservationIDs(t *testing.T) {
	// Baseline results, then evaluation buckets c q q c from minute 0 and one past the window end at minute 60,
	// then recovery buckets e n r e from minute 20.
	a := newAssessmentAt().evaluation("cqqc")
	a.counts(wcr.PhaseEvaluation, a.at(60), 1000, 50)
	a.recovery(a.at(20), "enre")
	for _, result := range a.results {
		result.ID = uuid.New()
	}
	byStart := func(phase wcr.Phase, minutes ...int) []uuid.UUID {
		var ids []uuid.UUID
		for _, result := range a.results {
			for _, minute := range minutes {
				if result.Phase == phase && result.BucketStart.Equal(a.at(minute)) {
					ids = append(ids, result.ID)
				}
			}
		}
		return ids
	}
	// Recovery at minutes 20, 25 (missing) and 30 start before the finish at 35; 35 starts at it.
	want := append(byStart(wcr.PhaseEvaluation, 5, 10), byStart(wcr.PhaseRecovery, 20, 25, 30)...)
	got := judge(a).RecoveryObservationIDs(a.at(35))
	assert.ElementsMatch(t, want, got)
	assert.Len(t, got, 5)
}
