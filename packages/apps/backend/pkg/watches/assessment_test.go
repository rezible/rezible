package watches

import (
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/autowatchdefinition"
	"github.com/rezible/rezible/ent/schema/schematypes"
	entwatch "github.com/rezible/rezible/ent/watch"
	"github.com/rezible/rezible/ent/watchfinding"
)

func TestClassify(t *testing.T) {
	thresholds := DefaultThresholds()
	cases := []struct {
		name     string
		baseline Baseline
		requests float64
		errors   float64
		status   CheckStatus
		reason   schematypes.WatchCheckReason
	}{
		{"a bucket well above the baseline qualifies", Baseline{Requests: 1000, Errors: 20, ReadBuckets: 12}, 200, 10, CheckQualifying, ""},
		{"twice the baseline but under a point above it is clear", Baseline{Requests: 1000, Errors: 5, ReadBuckets: 12}, 1000, 12, CheckClear, ""},
		{"a point above but under twice the baseline is clear", Baseline{Requests: 1000, Errors: 50, ReadBuckets: 12}, 200, 16, CheckClear, ""},
		{"a zero baseline still needs a point above it", Baseline{Requests: 1000, ReadBuckets: 12}, 1000, 9, CheckClear, ""},
		{"a zero baseline qualifies with five errors a point above it", Baseline{Requests: 1000, ReadBuckets: 12}, 400, 5, CheckQualifying, ""},
		{"a zero baseline needs five errors", Baseline{Requests: 1000, ReadBuckets: 12}, 100, 4, CheckClear, ""},
		{"a quiet baseline is inadequate", Baseline{Requests: 199, Errors: 0, ReadBuckets: 12}, 500, 100, CheckInadequateTraffic, schematypes.WatchReasonLowBaselineTraffic},
		{"a quiet bucket is inadequate", Baseline{Requests: 1000, ReadBuckets: 12}, 99, 50, CheckInadequateTraffic, schematypes.WatchReasonLowBucketTraffic},
		{"an unread baseline assesses nothing", Baseline{}, 500, 100, CheckMissing, schematypes.WatchReasonBaselineUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, reason := Comparison{Thresholds: thresholds, Baseline: tc.baseline}.Classify(tc.requests, tc.errors)
			assert.Equal(t, tc.status, status)
			assert.Equal(t, tc.reason, reason)
		})
	}
}

// assessmentAt is a deployment at 10:00 with a 1% baseline in every baseline bucket, assessed under the default
// thresholds, with results that callers add.
type assessmentAt struct {
	deployedAt time.Time
	results    []*ent.WatchCheckResult
	// retrying is the recovery read held for its job's retry, if any.
	retrying *BucketRange
}

func newAssessmentAt() *assessmentAt {
	a := &assessmentAt{deployedAt: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	for start := a.deployedAt.Add(-BaselineWindow); start.Before(a.deployedAt); start = start.Add(BucketSize) {
		a.counts(wcr.PhaseBaseline, start, 1000, 10)
	}
	return a
}

func (a *assessmentAt) at(minutes int) time.Time {
	return a.deployedAt.Add(time.Duration(minutes) * time.Minute)
}

func (a *assessmentAt) counts(phase wcr.Phase, start time.Time, requests, errors float64) {
	rate := errors / requests
	a.results = append(a.results, &ent.WatchCheckResult{
		Phase: phase, BucketStart: start, BucketEnd: start.Add(BucketSize),
		Status: wcr.StatusSucceeded,
		Values: schematypes.WatchCheckValues{ErrorRatio: &schematypes.WatchErrorRatioValues{Requests: requests, Errors: errors, ErrorRate: &rate}},
	})
}

// evaluation adds evaluation results from the deployment, one per bucket: q qualifies, c is clear, f failed and
// n found no signal.
func (a *assessmentAt) evaluation(kinds string) *assessmentAt {
	return a.phase(wcr.PhaseEvaluation, a.deployedAt, kinds)
}

// recovery adds recovery results from the start: r is within tolerance and e elevated.
func (a *assessmentAt) recovery(from time.Time, kinds string) *assessmentAt {
	return a.phase(wcr.PhaseRecovery, from, kinds)
}

func (a *assessmentAt) phase(phase wcr.Phase, from time.Time, kinds string) *assessmentAt {
	for i, kind := range kinds {
		start := from.Add(time.Duration(i) * BucketSize)
		switch kind {
		case 'q', 'e':
			a.counts(phase, start, 1000, 50)
		case 'c', 'r':
			a.counts(phase, start, 1000, 10)
		case 'f':
			reason := schematypes.WatchCheckReason("timeout")
			a.results = append(a.results, &ent.WatchCheckResult{Phase: phase, BucketStart: start, BucketEnd: start.Add(BucketSize), Status: wcr.StatusFailed, Reason: &reason})
		case 'n':
			reason := schematypes.WatchReasonNoRequestSeries
			a.results = append(a.results, &ent.WatchCheckResult{Phase: phase, BucketStart: start, BucketEnd: start.Add(BucketSize), Status: wcr.StatusNoSignal, Reason: &reason})
		}
	}
	return a
}

func (a *assessmentAt) assess(evalEnd time.Time, provisional bool, endsAt *time.Time, now time.Time) Assessment {
	return AssessErrorRatio(AssessmentInput{
		Thresholds: DefaultThresholds(),
		Windows: Windows{
			BaselineStart: a.deployedAt.Add(-BaselineWindow), BaselineEnd: a.deployedAt,
			EvalStart: a.deployedAt, EvalEnd: evalEnd, Provisional: provisional,
		},
		EndsAt:           endsAt,
		Results:          a.results,
		Now:              now,
		RetryingRecovery: a.retrying,
	})
}

func TestAssessErrorRatio(t *testing.T) {
	twelve := func(kinds string) string { return kinds + strings.Repeat("c", 12-len(kinds)) }
	t.Run("a complete evaluation without a regression is clear", func(t *testing.T) {
		a := newAssessmentAt().evaluation(twelve("qc"))
		got := a.assess(a.at(60), false, nil, a.at(70))
		assert.Equal(t, Assessment{Status: schematypes.WatchStatusClear}, got)
	})
	t.Run("an evaluation with results left is watching", func(t *testing.T) {
		a := newAssessmentAt().evaluation("cc")
		assert.Equal(t, schematypes.WatchStatusWatching, a.assess(a.at(60), false, nil, a.at(20)).Status)
	})
	t.Run("an ended evaluation with results left is settled from what was recorded", func(t *testing.T) {
		a := newAssessmentAt().evaluation("cc")
		endsAt := a.at(20)
		assert.Equal(t, schematypes.WatchStatusClear, a.assess(a.at(60), false, &endsAt, a.at(20)).Status)
	})
	t.Run("failures and missing signals are unassessable and break a streak", func(t *testing.T) {
		a := newAssessmentAt().evaluation("qfqnq" + strings.Repeat("n", 7))
		assert.Equal(t, schematypes.WatchStatusClear, a.assess(a.at(60), false, nil, a.at(70)).Status)
		b := newAssessmentAt().evaluation(strings.Repeat("f", 6) + strings.Repeat("n", 6))
		assert.Equal(t, schematypes.WatchStatusUnassessable, b.assess(b.at(60), false, nil, b.at(70)).Status)
	})
	t.Run("two qualifying results confirm a regression watched for recovery", func(t *testing.T) {
		a := newAssessmentAt().evaluation(twelve("cqq"))
		got := a.assess(a.at(60), false, nil, a.at(70))
		assert.Equal(t, schematypes.WatchStatusRegression, got.Status)
		assert.Equal(t, a.at(15), *got.ConfirmedAt)
		assert.Nil(t, got.RegressionFinishedAt)
	})
	t.Run("two recovered results recover it at the end of the second", func(t *testing.T) {
		a := newAssessmentAt().evaluation(twelve("cqq")).recovery(newAssessmentAt().at(60), "err")
		got := a.assess(a.at(60), false, nil, a.at(80))
		assert.Equal(t, schematypes.WatchStatusRecovered, got.Status)
		assert.Equal(t, a.at(75), *got.RegressionFinishedAt)
	})
	t.Run("the recovery deadline settles it unverified without a read", func(t *testing.T) {
		a := newAssessmentAt().evaluation(twelve("cqq")).recovery(newAssessmentAt().at(60), "e")
		recoveryEndsAt := a.at(15).Add(RecoveryCap)
		before := a.assess(a.at(60), false, nil, RecoveryDeadline(recoveryEndsAt).Add(-time.Second))
		assert.Equal(t, schematypes.WatchStatusRegression, before.Status)
		got := a.assess(a.at(60), false, nil, RecoveryDeadline(recoveryEndsAt))
		assert.Equal(t, schematypes.WatchStatusRecoveryUnverified, got.Status)
		assert.Equal(t, recoveryEndsAt, *got.RegressionFinishedAt)
	})
	t.Run("a watch ending before the cap settles it unverified at its end", func(t *testing.T) {
		a := newAssessmentAt().evaluation(twelve("cqq"))
		endsAt := a.at(90)
		got := a.assess(a.at(60), false, &endsAt, a.at(90))
		assert.Equal(t, schematypes.WatchStatusRecoveryUnverified, got.Status)
		assert.Equal(t, endsAt, *got.RegressionFinishedAt)
	})
	t.Run("a provisional end reads no recovery", func(t *testing.T) {
		a := newAssessmentAt().evaluation(twelve("cqq")).recovery(newAssessmentAt().at(60), "rr")
		assert.Equal(t, schematypes.WatchStatusRegression, a.assess(a.at(70), true, nil, a.at(80)).Status)
	})
	t.Run("an earlier finish excludes the confirming results and keeps them recorded", func(t *testing.T) {
		// Confirmed by the 13th and 14th buckets under a provisional end at 70 minutes.
		a := newAssessmentAt().evaluation(strings.Repeat("c", 12) + "qq")
		provisional := a.assess(a.at(70), true, nil, a.at(72))
		assert.Equal(t, schematypes.WatchStatusRegression, provisional.Status)
		corrected := a.assess(a.at(62), false, nil, a.at(72))
		assert.Equal(t, Assessment{Status: schematypes.WatchStatusClear}, corrected)
		assert.Len(t, a.results, 26, "the correction leaves the results intact")
	})
}

func TestARetryingRecoveryReadDefersTheDeadline(t *testing.T) {
	// The regression confirms at 15 minutes; its recovery runs from the evaluation end at 60 to its cap.
	regression := func(retrying BucketRange) *assessmentAt {
		a := newAssessmentAt().evaluation("cqq" + strings.Repeat("c", 9))
		a.retrying = &retrying
		return a
	}
	recoveryEndsAt := newAssessmentAt().at(15).Add(RecoveryCap)
	deadline := RecoveryDeadline(recoveryEndsAt)

	t.Run("a missing bucket of the read keeps the regression active past the deadline", func(t *testing.T) {
		a := regression(BucketRange{Start: newAssessmentAt().at(60), End: newAssessmentAt().at(70)})
		got := a.assess(a.at(60), false, nil, deadline)
		assert.Equal(t, schematypes.WatchStatusRegression, got.Status)
		assert.Equal(t, a.at(15), *got.ConfirmedAt)
		assert.Nil(t, got.RegressionFinishedAt)
	})
	t.Run("its buckets recorded failed, at its final failure, cutoff or exhausted budget, settle it", func(t *testing.T) {
		a := regression(BucketRange{Start: newAssessmentAt().at(60), End: newAssessmentAt().at(70)})
		a.recovery(a.at(60), "ff")
		got := a.assess(a.at(60), false, nil, deadline)
		assert.Equal(t, schematypes.WatchStatusRecoveryUnverified, got.Status)
		assert.Equal(t, recoveryEndsAt, *got.RegressionFinishedAt)
	})
	t.Run("its retry recovering it settles it recovered", func(t *testing.T) {
		a := regression(BucketRange{Start: newAssessmentAt().at(60), End: newAssessmentAt().at(70)})
		a.recovery(a.at(60), "rr")
		got := a.assess(a.at(60), false, nil, deadline)
		assert.Equal(t, schematypes.WatchStatusRecovered, got.Status)
		assert.Equal(t, a.at(70), *got.RegressionFinishedAt)
	})
	t.Run("a stop settles it at the end", func(t *testing.T) {
		a := regression(BucketRange{Start: newAssessmentAt().at(60), End: newAssessmentAt().at(70)})
		endsAt := deadline.Add(-time.Minute)
		got := a.assess(a.at(60), false, &endsAt, deadline)
		assert.Equal(t, schematypes.WatchStatusRecoveryUnverified, got.Status)
		assert.Equal(t, recoveryEndsAt, *got.RegressionFinishedAt)
	})
	t.Run("a provisional evaluation has no recovery to wait for", func(t *testing.T) {
		a := regression(BucketRange{Start: newAssessmentAt().at(70), End: newAssessmentAt().at(80)})
		got := a.assess(a.at(70), true, nil, deadline)
		assert.Equal(t, schematypes.WatchStatusRecoveryUnverified, got.Status)
	})
	t.Run("a read the corrected recovery no longer covers defers nothing", func(t *testing.T) {
		a := regression(BucketRange{Start: newAssessmentAt().at(60), End: newAssessmentAt().at(70)})
		got := a.assess(a.at(80), false, nil, deadline)
		assert.Equal(t, schematypes.WatchStatusRecoveryUnverified, got.Status)
	})
}

func TestJudgeErrorRatioLeavesOutEvaluationResultsPastTheEnd(t *testing.T) {
	a := newAssessmentAt().evaluation(strings.Repeat("c", 12) + "qn")
	judged := JudgeErrorRatio(DefaultThresholds(), a.at(60), a.results)
	last := judged.Judgments[len(judged.Judgments)-1]
	assert.Equal(t, Judgment{Status: CheckMissing, Reason: schematypes.WatchReasonNoRequestSeries}, last)
	assert.Equal(t, BucketTotals{BaselineRequests: 12000, BaselineErrors: 120, BaselineReadBuckets: 12, EvaluationRecorded: 12, EvaluationAssessed: 12}, judged.Totals())
}

func TestNoticeDecision(t *testing.T) {
	disabledAt := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	notices := &ent.Watch{Mode: entwatch.ModeNoticesEnabled}
	cases := []struct {
		name       string
		watch      *ent.Watch
		definition *ent.AutoWatchDefinition
		notice     watchfinding.Notice
		reason     watchfinding.SuppressionReason
	}{
		{"a notices watch of an enabled notices definition is allowed", notices, &ent.AutoWatchDefinition{Mode: autowatchdefinition.ModeNoticesEnabled}, watchfinding.NoticeAllowed, ""},
		{"a standalone watch is suppressed", notices, nil, watchfinding.NoticeSuppressed, watchfinding.SuppressionReasonStandaloneWatch},
		{"a watch created in shadow is suppressed", &ent.Watch{Mode: entwatch.ModeShadow}, &ent.AutoWatchDefinition{Mode: autowatchdefinition.ModeNoticesEnabled}, watchfinding.NoticeSuppressed, watchfinding.SuppressionReasonShadowWatch},
		{"a definition since disabled suppresses it", notices, &ent.AutoWatchDefinition{Mode: autowatchdefinition.ModeNoticesEnabled, DisabledAt: &disabledAt}, watchfinding.NoticeSuppressed, watchfinding.SuppressionReasonDefinitionDisabled},
		{"a definition since switched to shadow suppresses it", notices, &ent.AutoWatchDefinition{Mode: autowatchdefinition.ModeShadow}, watchfinding.NoticeSuppressed, watchfinding.SuppressionReasonDefinitionShadow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			notice, reason := NoticeDecision(tc.watch, tc.definition)
			assert.Equal(t, tc.notice, notice)
			if tc.reason == "" {
				assert.Nil(t, reason)
				return
			}
			assert.Equal(t, tc.reason, *reason)
		})
	}
}
