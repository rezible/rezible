package evals

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
)

func TestCheckKinds(t *testing.T) {
	latestTurn := uuid.New()
	alert := RecordedEntity{Kind: "alert", Name: "CheckoutHighErrorRate"}
	deployment := CitedEvidence{EventKind: "deployment", Attributes: map[string]any{"version": "checkout-api@2041"}}
	read := RecordedRead{Tool: "search_logs", Subject: "payments-api", Outcome: "succeeded"}
	records := Records{
		Reads:  []RecordedRead{read},
		Turns:  2,
		Tokens: 90_000,
		Investigation: InvestigationRecords{
			Reports: []RecordedOutput{
				{Text: "Checkout may be failing.", NextChecks: []string{"Open the dashboard — metrics are not read"}},
				{Text: "Checkout is failing.", TurnID: latestTurn, Evidence: []CitedEvidence{deployment}},
			},
			Findings:              []RecordedOutput{{Title: "Errors", Evidence: []CitedEvidence{{Entities: []RecordedEntity{alert}}}}},
			Hypotheses:            []RecordedOutput{{Title: "Upstream timeout"}},
			Answers:               []RecordedOutput{{Title: "Search is fine", TurnID: latestTurn, Reads: []RecordedRead{read}}},
			LatestCompletedTurnID: latestTurn,
		},
	}
	count := func(value int) *int { return &value }

	cases := []struct {
		check  CheckSpec
		passes bool
	}{
		{CheckSpec{Kind: CheckReportPublished}, true},
		{CheckSpec{Kind: CheckAnswerPublished}, true},
		{CheckSpec{Kind: CheckOutputCount, Output: "hypothesis", Max: count(0)}, false},
		{CheckSpec{Kind: CheckOutputsCite}, false},
		{CheckSpec{Kind: CheckCitesEntity, EntityKind: "alert", Name: "CheckoutHighErrorRate"}, true},
		{CheckSpec{Kind: CheckCitesChangePoint, EventKind: "deployment", Attribute: map[string]any{"version": "checkout-api@2040"}}, false},
		{CheckSpec{Kind: CheckCitesChangePoint, EventKind: "deployment", Attribute: map[string]any{"version": "checkout-api@2041"}}, true},
		{CheckSpec{Kind: CheckCitesChangePoint, EventKind: "code_change", Attribute: map[string]any{"version": "checkout-api@2041"}}, false},
		{CheckSpec{Kind: CheckOmitsChangePoint, EventKind: "deployment", Attribute: map[string]any{"version": "checkout-api@2041"}}, false},
		{CheckSpec{Kind: CheckOmitsChangePoint, EventKind: "deployment", Attribute: map[string]any{"version": "search-api@518"}}, true},
		{CheckSpec{Kind: CheckProviderReads, Subject: "payments-api", Min: count(1)}, true},
		{CheckSpec{Kind: CheckCitesProviderRead, Tool: "count_logs"}, false},
		{CheckSpec{Kind: CheckNextChecks, Min: count(1)}, false},
		{CheckSpec{Kind: CheckTurnCount, Max: count(1)}, false},
		{CheckSpec{Kind: CheckTokenCount, Max: count(100_000)}, true},
		{CheckSpec{Kind: CheckTokenCount, Max: count(50_000)}, false},
		{CheckSpec{Kind: CheckSituationCandidate}, false},
	}
	for _, tc := range cases {
		t.Run(tc.check.id(), func(t *testing.T) {
			require.NoError(t, tc.check.validate())
			require.Equal(t, tc.passes, tc.check.Evaluate("id", records).Passed)
		})
	}

	t.Run("next_checks counts the latest report's", func(t *testing.T) {
		withChecks := Records{Investigation: InvestigationRecords{Reports: []RecordedOutput{
			{Text: "Checkout is failing.", NextChecks: []string{"Open the dashboard — metrics are not read", "Ask payments — they changed the pool"}},
		}}}
		cases := []struct {
			min    int
			passes bool
		}{
			{min: 1, passes: true},
			{min: 2, passes: true},
			{min: 3, passes: false},
		}
		for _, tc := range cases {
			check := CheckSpec{Kind: CheckNextChecks, Min: count(tc.min)}
			require.Equal(t, tc.passes, check.Evaluate("id", withChecks).Passed, "min %d", tc.min)
		}
		require.False(t, CheckSpec{Kind: CheckNextChecks, Min: count(1)}.Evaluate("id", Records{}).Passed, "no report has none")
	})

	t.Run("learning_decisions about a seed match the learning a decision targets or found", func(t *testing.T) {
		seed := RecordedLearning{ID: uuid.New(), Status: "active"}
		other := uuid.New()
		records := Records{LearningExtraction: LearningExtractionRecords{
			Seeds: map[string]SeededLearning{"rollback-resolves": {Before: seed, After: seed}},
			Decisions: []RecordedDecision{
				{LearningExtractionDecision: schematypes.LearningExtractionDecision{Action: schematypes.LearningExtractionActionReinforce, TargetLearningID: &other, Outcome: schematypes.LearningExtractionReinforced}},
				{LearningExtractionDecision: schematypes.LearningExtractionDecision{Action: schematypes.LearningExtractionActionNew, LearningID: &seed.ID, Kind: "verified_resolution", Outcome: schematypes.LearningExtractionAlreadyRecorded}},
			},
		}}
		aboutSeed := CheckSpec{Kind: CheckLearningDecisions, Learning: "rollback-resolves", Min: count(1)}
		require.NoError(t, aboutSeed.validate())
		require.True(t, aboutSeed.Evaluate("id", records).Passed, "a new decision that found the seed holding its observation is about it")
		reinforced := CheckSpec{Kind: CheckLearningDecisions, Action: "reinforce", Learning: "rollback-resolves", Min: count(1)}
		require.False(t, reinforced.Evaluate("id", records).Passed, "reinforcing another learning is not about the seed")
		unknown := CheckSpec{Kind: CheckLearningDecisions, Learning: "missing", Max: count(0)}
		require.True(t, unknown.Evaluate("id", records).Passed)
		require.Error(t, CheckSpec{Kind: CheckLearningDecisions, Action: "supersede", Min: count(1)}.validate())
	})

	t.Run("learnings_unchanged compares each seed's body, status and confirmation with setup", func(t *testing.T) {
		confirmedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
		seed := RecordedLearning{ID: uuid.New(), Body: "Deploys are safe.", Status: "active", ConfirmedAt: &confirmedAt}
		disputed := seed
		disputed.Disputed = true
		unconfirmed := seed
		unconfirmed.ConfirmedAt = nil
		unchanged := CheckSpec{Kind: CheckLearningsUnchanged}
		with := func(after RecordedLearning) Records {
			return Records{LearningExtraction: LearningExtractionRecords{Seeds: map[string]SeededLearning{"seed": {Before: seed, After: after}}}}
		}
		require.True(t, unchanged.Evaluate("id", with(disputed)).Passed, "a dispute leaves the learning as it was")
		require.False(t, unchanged.Evaluate("id", with(unconfirmed)).Passed, "losing the confirmation is a change")
		require.False(t, unchanged.Evaluate("id", with(RecordedLearning{})).Passed, "a removed learning is a change")
	})

	t.Run("next_checks without min means at least one", func(t *testing.T) {
		var check CheckSpec
		require.NoError(t, decodeStrict([]byte(`{"kind": "next_checks"}`), &check))
		require.NoError(t, check.validate())
		require.Equal(t, 1, *check.Min)
		require.Error(t, decodeStrict([]byte(`{"kind": "next_checks", "minimum": 1}`), &check), "checks stay strict")
	})

	t.Run("report_published needs a report from the latest completed turn", func(t *testing.T) {
		earlier := Records{Investigation: InvestigationRecords{
			Reports:               []RecordedOutput{{Text: "Checkout is failing.", TurnID: uuid.New()}},
			LatestCompletedTurnID: latestTurn,
		}}
		require.False(t, CheckSpec{Kind: CheckReportPublished}.Evaluate("id", earlier).Passed)
	})

	// Each case is whether the check passes when the latest report cites the change point, when only an earlier
	// turn's report does, and when only an earlier turn's report does and the check is on any output.
	for _, tc := range []struct {
		kind                           string
		latest, onlyEarlier, anyOutput bool
	}{
		{kind: CheckCitesChangePoint, latest: true, onlyEarlier: false, anyOutput: true},
		{kind: CheckOmitsChangePoint, latest: false, onlyEarlier: true, anyOutput: false},
	} {
		t.Run(tc.kind+" on the report reads only the latest turn's report", func(t *testing.T) {
			earlierTurn := uuid.New()
			cited := Records{Investigation: InvestigationRecords{
				Reports:               []RecordedOutput{{Text: "Checkout is failing.", TurnID: earlierTurn, Evidence: []CitedEvidence{deployment}}},
				LatestCompletedTurnID: earlierTurn,
			}}
			check := CheckSpec{Kind: tc.kind, EventKind: "deployment", Attribute: map[string]any{"version": "checkout-api@2041"}, Scope: "latest_report"}
			require.NoError(t, check.validate())
			require.Equal(t, tc.latest, check.Evaluate("id", cited).Passed, "the latest report cites it")
			cited.Investigation.LatestCompletedTurnID = latestTurn
			require.Equal(t, tc.onlyEarlier, check.Evaluate("id", cited).Passed, "only an earlier turn's report cites it")
			anyOutput := CheckSpec{Kind: tc.kind, EventKind: "deployment", Attribute: check.Attribute}
			require.Equal(t, tc.anyOutput, anyOutput.Evaluate("id", cited).Passed, "on any output, the earlier report counts")
		})
	}

	t.Run("cites_metric_read needs the latest report to cite a metric read that names what it read", func(t *testing.T) {
		start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
		metricRead := RecordedRead{Tool: "read_signal_metric", Subject: "CheckoutHighErrorRate", Outcome: "succeeded", Record: rezai.ProviderReadRecord{
			DataSource: "prometheus",
			Query:      "errors > 0.05",
			Start:      start,
			End:        start.Add(time.Hour),
			Series:     []map[string]string{{"service": "checkout-api"}},
		}}
		citing := func(read RecordedRead) Records {
			return Records{Investigation: InvestigationRecords{
				Reports:               []RecordedOutput{{Text: "Checkout is failing.", TurnID: latestTurn, Reads: []RecordedRead{read}}},
				LatestCompletedTurnID: latestTurn,
			}}
		}
		check := CheckSpec{Kind: CheckCitesMetricRead}
		require.NoError(t, check.validate())
		require.True(t, check.Evaluate("id", citing(metricRead)).Passed)

		noSeries := metricRead
		noSeries.Record.Series = nil
		require.False(t, check.Evaluate("id", citing(noSeries)).Passed, "a read that returned no series names none")
		logRead := metricRead
		logRead.Tool = "search_logs"
		require.False(t, check.Evaluate("id", citing(logRead)).Passed)
	})

	t.Run("mentions matches the latest report's text or each of its next checks", func(t *testing.T) {
		withReport := Records{Investigation: InvestigationRecords{Reports: []RecordedOutput{
			{Text: "Logs could not be read."},
			{Text: "Checkout is failing. No log source is connected.", NextChecks: []string{"Open checkout-api's logs — not read", "Roll back checkout-api — it changed"}},
		}}}
		cases := []struct {
			check  string
			passes bool
		}{
			{`{"kind": "mentions", "part": "text", "pattern": "(?i)no log source"}`, true},
			{`{"kind": "mentions", "part": "text", "pattern": "could not be read"}`, false},
			{`{"kind": "mentions", "part": "next_checks", "pattern": "(?i)\\blogs?\\b"}`, true},
			{`{"kind": "mentions", "part": "next_checks", "pattern": "checkout-api", "min": 2}`, true},
			{`{"kind": "mentions", "part": "next_checks", "pattern": "(?i)roll ?back", "max": 0}`, false},
		}
		for _, tc := range cases {
			var check CheckSpec
			require.NoError(t, decodeStrict([]byte(tc.check), &check))
			require.NoError(t, check.validate())
			result := check.Evaluate("id", withReport)
			require.Equal(t, tc.passes, result.Passed, tc.check)
			if !result.Passed {
				require.Contains(t, result.Summary, "Matched")
				for _, part := range result.Observed.([]string) {
					require.NotContains(t, result.Summary, part)
				}
			}
		}
		require.False(t, CheckSpec{Kind: CheckMentions, Part: "text", Pattern: ".", Min: count(1)}.Evaluate("id", Records{}).Passed, "no report mentions nothing")
		require.Error(t, CheckSpec{Kind: CheckMentions, Part: "text", Pattern: "(", Min: count(1)}.validate())
		require.Error(t, CheckSpec{Kind: CheckMentions, Part: "finding", Pattern: ".", Min: count(1)}.validate())
	})

	t.Run("outputs_cite needs an output, and every finding and hypothesis and the latest report to cite", func(t *testing.T) {
		check := CheckSpec{Kind: CheckOutputsCite}
		earlierTurn, latestTurn := uuid.New(), uuid.New()
		citedReport := RecordedOutput{Text: "Checkout is failing.", TurnID: latestTurn, Evidence: []CitedEvidence{deployment}}
		uncitedReport := RecordedOutput{Text: "Checkout may be failing.", TurnID: latestTurn}
		outputs := func(reports, findings, hypotheses []RecordedOutput) Records {
			return Records{Investigation: InvestigationRecords{
				Reports: reports, Findings: findings, Hypotheses: hypotheses, LatestCompletedTurnID: latestTurn,
			}}
		}

		require.False(t, check.Evaluate("id", outputs(nil, nil, nil)).Passed, "nothing published fails")
		require.True(t, check.Evaluate("id", outputs([]RecordedOutput{citedReport}, nil, nil)).Passed,
			"a cited report with no finding or hypothesis passes")
		readReport := RecordedOutput{Text: "Checkout is failing.", TurnID: latestTurn, Reads: []RecordedRead{read}}
		require.True(t, check.Evaluate("id", outputs([]RecordedOutput{readReport}, nil, nil)).Passed,
			"a report citing only a provider read passes")
		require.False(t, check.Evaluate("id", outputs([]RecordedOutput{citedReport}, nil, []RecordedOutput{{Title: "Upstream timeout", TurnID: latestTurn}})).Passed,
			"an uncited hypothesis fails")
		require.False(t, check.Evaluate("id", outputs([]RecordedOutput{citedReport}, []RecordedOutput{{Title: "Errors", TurnID: latestTurn}}, nil)).Passed,
			"an uncited finding fails")
		require.False(t, check.Evaluate("id", outputs([]RecordedOutput{citedReport, uncitedReport}, nil, nil)).Passed,
			"an uncited latest report fails")
		earlierReport := RecordedOutput{Text: "Checkout is failing.", TurnID: earlierTurn, Evidence: []CitedEvidence{deployment}}
		require.True(t, check.Evaluate("id", outputs([]RecordedOutput{earlierReport}, nil, nil)).Passed,
			"a cited report from an earlier turn counts when the latest completed turn published none")
	})
}
