package situations

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sitjudg "github.com/rezible/rezible/ent/situationjudgment"
)

// activeAlert is a default-attention seeding alert from its own source, active for the given time, with
// three weeks of observed history and no earlier occurrences.
func activeAlert(ref string, active time.Duration) schematypes.SituationObservationFacts {
	return schematypes.SituationObservationFacts{
		Ref:                     ref,
		SituationObservationRef: schematypes.SituationObservationRef{AlertEpisodeID: uuid.New()},
		Kind:                    schematypes.SituationObservationKindAlertEpisode,
		SourceID:                new(uuid.New()),
		Seeding:                 true,
		Attention:               string(obsrc.AttentionLevelDefault),
		Alert: &schematypes.SituationAlertFacts{
			Active:              true,
			ActiveGroupCount:    1,
			ActiveSeconds:       int64(active / time.Second),
			InstanceCount:       1,
			ActiveInstanceCount: 1,
			Baseline: schematypes.SituationBaselineFacts{
				HasSufficientHistory:   true,
				ObservedHistoryAgeDays: 21,
			},
		},
	}
}

// watchFinding is a default-attention seeding watch finding from its own source.
func watchFinding(ref string) schematypes.SituationObservationFacts {
	return schematypes.SituationObservationFacts{
		Ref:                     ref,
		SituationObservationRef: schematypes.SituationObservationRef{WatchFindingID: uuid.New()},
		Kind:                    schematypes.SituationObservationKindWatchFinding,
		SourceID:                new(uuid.New()),
		Seeding:                 true,
		Attention:               string(obsrc.AttentionLevelDefault),
		WatchFinding:            &schematypes.SituationWatchFindingFacts{Status: schematypes.WatchStatusRegression, NoticesEnabled: true},
	}
}

// withAlert is the observation with a copy of its alert facts changed by edit.
func withAlert(observation schematypes.SituationObservationFacts, edit func(*schematypes.SituationAlertFacts)) schematypes.SituationObservationFacts {
	alert := *observation.Alert
	edit(&alert)
	observation.Alert = &alert
	return observation
}

func withAttention(observation schematypes.SituationObservationFacts, level obsrc.AttentionLevel) schematypes.SituationObservationFacts {
	observation.Attention = string(level)
	return observation
}

func withoutSource(observation schematypes.SituationObservationFacts) schematypes.SituationObservationFacts {
	observation.SourceID = nil
	return observation
}

func withPastIncident(observation schematypes.SituationObservationFacts) schematypes.SituationObservationFacts {
	observation.PriorOutcomes = &schematypes.SituationPriorOutcomeFacts{IncidentLinked: 1}
	return observation
}

func reason(t *testing.T, reasons Reasons, name schematypes.SituationRaiseReason) schematypes.SituationReasonResult {
	t.Helper()
	for _, result := range reasons {
		if result.Reason == name {
			return result
		}
	}
	require.FailNow(t, "missing reason "+string(name))
	return schematypes.SituationReasonResult{}
}

func TestCheckReasons(t *testing.T) {
	type expectation struct {
		met, hard bool
	}
	seenTwice := func(alert *schematypes.SituationAlertFacts) { alert.Baseline.Occurrences = 2 }
	fiveMinuteMedian := func(alert *schematypes.SituationAlertFacts) { alert.Baseline.MedianDurationSeconds = new(int64(300)) }
	insufficientHistory := func(severity schematypes.SignalSeverity) func(*schematypes.SituationAlertFacts) {
		return func(alert *schematypes.SituationAlertFacts) {
			alert.Severity = severity
			alert.Baseline.HasSufficientHistory = false
			alert.Baseline.ObservedHistoryAgeDays = 2
		}
	}
	cases := []struct {
		name         string
		observations []schematypes.SituationObservationFacts
		incidents    int
		expect       map[schematypes.SituationRaiseReason]expectation
	}{
		{
			name:         "a linked incident is hard",
			observations: []schematypes.SituationObservationFacts{activeAlert("o1", time.Minute)},
			incidents:    1,
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonLinkedIncident: {met: true, hard: true}},
		},
		{
			name:         "two sources are breadth",
			observations: []schematypes.SituationObservationFacts{activeAlert("o1", time.Minute), activeAlert("o2", time.Minute)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonBreadth: {met: true}},
		},
		{
			name: "four sources are hard breadth",
			observations: []schematypes.SituationObservationFacts{
				activeAlert("o1", time.Minute),
				activeAlert("o2", time.Minute),
				activeAlert("o3", time.Minute),
				activeAlert("o4", time.Minute),
			},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonBreadth: {met: true, hard: true}},
		},
		{
			name: "three active groups of one alert are breadth",
			observations: []schematypes.SituationObservationFacts{
				withAlert(activeAlert("o1", time.Minute), func(alert *schematypes.SituationAlertFacts) { alert.ActiveGroupCount = 3 }),
			},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonBreadth: {met: true}},
		},
		{
			name: "grouped instances count once",
			observations: []schematypes.SituationObservationFacts{
				withAlert(activeAlert("o1", time.Minute), func(alert *schematypes.SituationAlertFacts) {
					alert.ActiveInstanceCount = 6
					alert.ActiveGroupCount = 2
				}),
			},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonBreadth: {}},
		},
		{
			name:         "a rare alert active long enough is novel",
			observations: []schematypes.SituationObservationFacts{activeAlert("o1", 6*time.Minute)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonNovelty: {met: true}},
		},
		{
			name:         "a rare alert not yet active long enough is not novel",
			observations: []schematypes.SituationObservationFacts{activeAlert("o1", 4*time.Minute)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonNovelty: {}},
		},
		{
			name:         "a frequent alert is not novel",
			observations: []schematypes.SituationObservationFacts{withAlert(activeAlert("o1", time.Hour), seenTwice)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonNovelty: {}},
		},
		{
			name:         "persistence without a baseline at its fixed time",
			observations: []schematypes.SituationObservationFacts{activeAlert("o1", PersistenceNoBaseline)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {met: true}},
		},
		{
			name:         "critical alert persists sooner before sufficient history",
			observations: []schematypes.SituationObservationFacts{withAlert(activeAlert("o1", PersistenceNoBaselineCritical), insufficientHistory(schematypes.SignalSeverityCritical))},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {met: true}},
		},
		{
			name:         "critical alert before sufficient history does not persist below its threshold",
			observations: []schematypes.SituationObservationFacts{withAlert(activeAlert("o1", PersistenceNoBaselineCritical-time.Second), insufficientHistory(schematypes.SignalSeverityCritical))},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {}},
		},
		{
			name:         "warning alert before sufficient history waits for the standard no-baseline time",
			observations: []schematypes.SituationObservationFacts{withAlert(activeAlert("o1", PersistenceNoBaselineCritical), insufficientHistory(schematypes.SignalSeverityWarning))},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {}},
		},
		{
			name: "critical alert with sufficient history and no median waits for the standard no-baseline time",
			observations: []schematypes.SituationObservationFacts{withAlert(activeAlert("o1", PersistenceNoBaselineCritical), func(alert *schematypes.SituationAlertFacts) {
				alert.Severity = schematypes.SignalSeverityCritical
			})},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {}},
		},
		{
			name:         "watch-only critical alert before sufficient history stays unmet",
			observations: []schematypes.SituationObservationFacts{withAttention(withAlert(activeAlert("o1", PersistenceNoBaselineCritical), insufficientHistory(schematypes.SignalSeverityCritical)), obsrc.AttentionLevelWatchOnly)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {}},
		},
		{
			name:         "persistence with a baseline at a multiple of the median",
			observations: []schematypes.SituationObservationFacts{withAlert(activeAlert("o1", 15*time.Minute), fiveMinuteMedian)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {met: true}},
		},
		{
			name:         "no persistence below the baseline threshold",
			observations: []schematypes.SituationObservationFacts{withAlert(activeAlert("o1", 14*time.Minute), fiveMinuteMedian)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPersistence: {}},
		},
		{
			name:         "a source with an earlier incident",
			observations: []schematypes.SituationObservationFacts{withPastIncident(activeAlert("o1", time.Minute))},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPastIncident: {met: true}},
		},
		{
			name:         "the watch-only gate leaves a lone watch-only source unmet",
			observations: []schematypes.SituationObservationFacts{withAttention(withPastIncident(activeAlert("o1", time.Minute)), obsrc.AttentionLevelWatchOnly)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPastIncident: {}},
		},
		{
			name: "two watch-only sources pass the gate",
			observations: []schematypes.SituationObservationFacts{
				withAttention(activeAlert("o1", time.Minute), obsrc.AttentionLevelWatchOnly),
				withAttention(activeAlert("o2", time.Minute), obsrc.AttentionLevelWatchOnly),
			},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonBreadth: {met: true}},
		},
		{
			name: "watch-only observations without a source share none and stay gated",
			observations: []schematypes.SituationObservationFacts{
				withoutSource(withAttention(activeAlert("o1", time.Minute), obsrc.AttentionLevelWatchOnly)),
				withoutSource(withAttention(activeAlert("o2", time.Minute), obsrc.AttentionLevelWatchOnly)),
			},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonBreadth: {}},
		},
		{
			name:         "a watch finding meets hard change watch alone",
			observations: []schematypes.SituationObservationFacts{watchFinding("o1")},
			expect: map[schematypes.SituationRaiseReason]expectation{
				schematypes.SituationRaiseReasonWatchFinding: {met: true, hard: true},
				schematypes.SituationRaiseReasonBreadth:      {},
			},
		},
		{
			name:         "a watch-only finding alone does not meet change watch",
			observations: []schematypes.SituationObservationFacts{withAttention(watchFinding("o1"), obsrc.AttentionLevelWatchOnly)},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonWatchFinding: {}},
		},
		{
			name: "a watch-only finding with another seeding source meets change watch",
			observations: []schematypes.SituationObservationFacts{
				withAttention(watchFinding("o1"), obsrc.AttentionLevelWatchOnly),
				activeAlert("o2", time.Minute),
			},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonWatchFinding: {met: true, hard: true}},
		},
		{
			name: "a join-only finding does not seed, so it meets nothing",
			observations: []schematypes.SituationObservationFacts{func() schematypes.SituationObservationFacts {
				finding := withAttention(watchFinding("o1"), obsrc.AttentionLevelJoinOnly)
				finding.Seeding = false
				return finding
			}()},
			expect: map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonWatchFinding: {}},
		},
		{
			name: "a finding joining a watch-only alert keeps the alert's gate and adds no breadth",
			observations: []schematypes.SituationObservationFacts{
				withAttention(withPastIncident(activeAlert("o1", time.Minute)), obsrc.AttentionLevelWatchOnly),
				watchFinding("o2"),
			},
			expect: map[schematypes.SituationRaiseReason]expectation{
				schematypes.SituationRaiseReasonWatchFinding: {met: true, hard: true},
				schematypes.SituationRaiseReasonBreadth:      {},
				schematypes.SituationRaiseReasonPastIncident: {},
			},
		},
		{
			name:         "a finding's source with an earlier incident is not an alert past incident",
			observations: []schematypes.SituationObservationFacts{withPastIncident(watchFinding("o1"))},
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonPastIncident: {}},
		},
		{
			name:         "the watch-only gate keeps a linked incident",
			observations: []schematypes.SituationObservationFacts{withAttention(activeAlert("o1", time.Minute), obsrc.AttentionLevelWatchOnly)},
			incidents:    1,
			expect:       map[schematypes.SituationRaiseReason]expectation{schematypes.SituationRaiseReasonLinkedIncident: {met: true, hard: true}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := schematypes.SituationFacts{Observations: tc.observations}
			for range tc.incidents {
				facts.LinkedIncidents = append(facts.LinkedIncidents, schematypes.SituationIncidentFacts{ID: uuid.New()})
			}
			reasons := CheckReasons(facts)
			assert.Len(t, reasons, 6)
			for name, want := range tc.expect {
				result := reason(t, reasons, name)
				assert.Equal(t, want.met, result.Met, "%s met", name)
				assert.Equal(t, want.hard, result.Hard, "%s hard", name)
			}
		})
	}
}

func TestOutcomeAndRuleJudge(t *testing.T) {
	met := schematypes.SituationReasonResult{Reason: schematypes.SituationRaiseReasonBreadth, Met: true}
	hard := schematypes.SituationReasonResult{Reason: schematypes.SituationRaiseReasonLinkedIncident, Met: true, Hard: true}
	unmet := schematypes.SituationReasonResult{Reason: schematypes.SituationRaiseReasonNovelty}
	cases := []struct {
		name         string
		reasons      Reasons
		wantOutcome  sitjudg.Outcome
		wantDecision sitjudg.Decision
		wantCited    []schematypes.SituationRaiseReason
	}{
		{
			name:         "nothing met holds",
			reasons:      Reasons{unmet},
			wantOutcome:  sitjudg.OutcomeNoReason,
			wantDecision: sitjudg.DecisionHold,
			wantCited:    []schematypes.SituationRaiseReason{},
		},
		{
			name:         "a met reason needs a decision and the rule judge raises",
			reasons:      Reasons{met, unmet},
			wantOutcome:  sitjudg.OutcomeNeedsDecision,
			wantDecision: sitjudg.DecisionRaise,
			wantCited:    []schematypes.SituationRaiseReason{met.Reason},
		},
		{
			name:         "a hard reason raises citing every met reason",
			reasons:      Reasons{hard, met, unmet},
			wantOutcome:  sitjudg.OutcomeRaise,
			wantDecision: sitjudg.DecisionRaise,
			wantCited:    []schematypes.SituationRaiseReason{hard.Reason, met.Reason},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.wantOutcome, tc.reasons.Outcome())
			judgment := tc.reasons.JudgeByRules()
			assert.Equal(t, tc.wantDecision, judgment.Decision)
			assert.Equal(t, tc.wantCited, judgment.Cited)
		})
	}
}

func TestFingerprint(t *testing.T) {
	incident := schematypes.SituationIncidentFacts{
		ID:    uuid.New(),
		Title: "Checkout outage",
	}
	base := schematypes.SituationFacts{
		AsOf:            evaluationNow,
		Observations:    []schematypes.SituationObservationFacts{activeAlert("o1", time.Minute), activeAlert("o2", time.Minute)},
		LinkedIncidents: []schematypes.SituationIncidentFacts{incident},
		Entities:        []schematypes.SituationEntityFacts{{ID: uuid.New(), DisplayName: "checkout", Matching: true}},
	}
	fingerprint := func(facts schematypes.SituationFacts) string {
		value, fingerprintErr := CheckReasons(facts).Fingerprint(facts)
		require.NoError(t, fingerprintErr)
		return value
	}
	baseline := fingerprint(base)

	cases := []struct {
		name    string
		edit    func(facts *schematypes.SituationFacts)
		changed bool
	}{
		{"a later capture time", func(facts *schematypes.SituationFacts) { facts.AsOf = facts.AsOf.Add(time.Hour) }, false},
		{"growing active time below a threshold", func(facts *schematypes.SituationFacts) {
			facts.Observations[0] = withAlert(facts.Observations[0], func(alert *schematypes.SituationAlertFacts) { alert.ActiveSeconds = 120 })
		}, false},
		{"other display refs", func(facts *schematypes.SituationFacts) { facts.Observations[0].Ref = "o9" }, false},
		{"an observation title", func(facts *schematypes.SituationFacts) { facts.Observations[0].Title = "Checkout errors" }, false},
		{"an alert description and definition", func(facts *schematypes.SituationFacts) {
			facts.Observations[0] = withAlert(facts.Observations[0], func(alert *schematypes.SituationAlertFacts) {
				alert.Description = "Errors are high."
				alert.Definition = "errors > 5"
			})
		}, false},
		{"an incident title", func(facts *schematypes.SituationFacts) { facts.LinkedIncidents[0].Title = "Renamed" }, false},
		{"an incident resolution", func(facts *schematypes.SituationFacts) { facts.LinkedIncidents[0].ResolvedAt = new(evaluationNow) }, true},
		{"a finished observation", func(facts *schematypes.SituationFacts) { facts.Observations[0].FinishedAt = new(evaluationNow) }, true},
		{"a changed attention level", func(facts *schematypes.SituationFacts) {
			facts.Observations[1] = withAttention(facts.Observations[1], obsrc.AttentionLevelWatchOnly)
		}, true},
		{"another linked incident", func(facts *schematypes.SituationFacts) {
			facts.LinkedIncidents = append(facts.LinkedIncidents, schematypes.SituationIncidentFacts{ID: uuid.New()})
		}, true},
		{"a renamed entity", func(facts *schematypes.SituationFacts) { facts.Entities[0].DisplayName = "checkout-v2" }, true},
		{"a new relationship", func(facts *schematypes.SituationFacts) {
			facts.Relationships = []schematypes.SituationRelationshipFacts{{SourceID: facts.Entities[0].ID, Predicate: "calls", TargetID: uuid.New()}}
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := base
			facts.Observations = append([]schematypes.SituationObservationFacts{}, base.Observations...)
			facts.LinkedIncidents = append([]schematypes.SituationIncidentFacts{}, base.LinkedIncidents...)
			facts.Entities = append([]schematypes.SituationEntityFacts{}, base.Entities...)
			tc.edit(&facts)
			assert.Equal(t, tc.changed, fingerprint(facts) != baseline)
		})
	}
}
