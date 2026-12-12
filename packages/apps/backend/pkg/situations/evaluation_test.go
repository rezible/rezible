package situations

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
)

var evaluationNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// at is a time `minutes` after evaluationNow.
func at(minutes int) time.Time {
	return evaluationNow.Add(time.Duration(minutes) * time.Minute)
}

// member is a seeding, default-attention alert observation attached at `attached`, finished at `finished` when
// given, and otherwise active for `activeMinutes`.
func member(attached int, finished *int, activeMinutes int) Member {
	observation := rez.SituationObservation{
		SituationObservationEnvelope: rez.SituationObservationEnvelope{
			Ref:       rez.SituationObservationRef{AlertEpisodeID: uuid.New()},
			Source:    &rez.SituationObservationEnvelopeSource{ID: uuid.New()},
			Severity:  schematypes.SignalSeverityCritical,
			Attention: obsrc.AttentionLevelDefault,
		},
		Alert: &schematypes.SituationAlertFacts{},
	}
	if finished != nil {
		observation.FinishedAt = new(at(*finished))
	} else {
		observation.Active = true
		observation.Alert.Active = true
		observation.Alert.ActiveSeconds = int64(activeMinutes * 60)
	}
	return Member{Observation: observation, AttachedAt: at(attached)}
}

// findingMember is a watch finding attached at the minute, finished at its minute with the recovery status.
func findingMember(attached, finished int, status schematypes.WatchStatus) Member {
	observation := rez.SituationObservation{
		SituationObservationEnvelope: rez.SituationObservationEnvelope{
			Ref:        rez.SituationObservationRef{WatchFindingID: uuid.New()},
			Source:     &rez.SituationObservationEnvelopeSource{ID: uuid.New()},
			Severity:   schematypes.SignalSeverityWarning,
			Attention:  obsrc.AttentionLevelDefault,
			FinishedAt: new(at(finished)),
		},
		WatchFinding: &schematypes.SituationWatchFindingFacts{Status: status, NoticesEnabled: true},
	}
	return Member{Observation: observation, AttachedAt: at(attached)}
}

func TestFactsPriorOutcomes(t *testing.T) {
	observed := member(-10, nil, 10)
	unobserved := member(-9, nil, 10)
	sourceless := member(-8, nil, 10)
	sourceless.Observation.Source = nil
	outcomes := schematypes.SituationPriorOutcomeFacts{Raised: 2}
	input := EvaluationInput{
		Now:     evaluationNow,
		Members: []Member{observed, unobserved, sourceless},
		PriorOutcomes: map[uuid.UUID]schematypes.SituationPriorOutcomeFacts{
			*ObservationSourceID(observed.Observation.SituationObservationEnvelope): outcomes,
		},
	}

	facts := input.Facts()

	require.Len(t, facts.Observations, 3)
	assert.Equal(t, &outcomes, facts.Observations[0].PriorOutcomes)
	assert.Nil(t, facts.Observations[1].PriorOutcomes, "a source without counted outcomes has none")
	assert.Nil(t, facts.Observations[2].PriorOutcomes, "an observation without a source has none")
	assert.Nil(t, facts.Observations[2].SourceID)
}

func TestCloseableAt(t *testing.T) {
	resolved := LinkedIncident{ResolvedAt: new(at(-5))}
	open := LinkedIncident{}

	cases := []struct {
		name       string
		input      EvaluationInput
		want       *time.Time
		wantReason sit.CloseReason
	}{
		{
			name:  "an unresolved incident holds it open",
			input: EvaluationInput{Members: []Member{member(-60, new(-50), 0)}, Incidents: []LinkedIncident{open}},
		},
		{
			name:  "a raised situation with unfinished evidence stays open",
			input: EvaluationInput{Raised: true, Members: []Member{member(-60, nil, 60)}},
		},
		{
			name:  "a raised, muted situation with unfinished evidence stays open",
			input: EvaluationInput{Raised: true, Muted: true, Members: []Member{member(-60, nil, 60)}},
		},
		{
			name:       "a candidate with unfinished evidence expires after its maximum age from creation",
			input:      EvaluationInput{CreatedAt: at(-60), Members: []Member{member(-60, nil, 600)}},
			want:       new(at(-60).Add(CandidateMaxAge)),
			wantReason: sit.CloseReasonExpired,
		},
		{
			name:       "a muted candidate is dismissed",
			input:      EvaluationInput{CreatedAt: at(-60), Muted: true, Members: []Member{member(-60, nil, 60)}},
			want:       new(at(-60).Add(CandidateMaxAge)),
			wantReason: sit.CloseReasonDismissed,
		},
		{
			name:       "finished evidence closes after the quiet period from the latest finish",
			input:      EvaluationInput{Raised: true, Members: []Member{member(-60, new(-50), 0), member(-55, new(-20), 0)}},
			want:       new(at(-20).Add(SituationQuietPeriod)),
			wantReason: sit.CloseReasonStabilized,
		},
		{
			name:       "a later attachment defers closure",
			input:      EvaluationInput{Raised: true, Members: []Member{member(-60, new(-50), 0), member(-10, new(-40), 0)}},
			want:       new(at(-10).Add(SituationQuietPeriod)),
			wantReason: sit.CloseReasonStabilized,
		},
		{
			name: "a later incident resolution defers closure",
			input: EvaluationInput{
				Raised:    true,
				Members:   []Member{member(-60, new(-50), 0)},
				Incidents: []LinkedIncident{resolved},
			},
			want:       new(at(-5).Add(SituationQuietPeriod)),
			wantReason: sit.CloseReasonStabilized,
		},
		{
			name:       "a recovered finding stabilizes after the quiet period",
			input:      EvaluationInput{Raised: true, Members: []Member{findingMember(-60, -20, schematypes.WatchStatusRecovered)}},
			want:       new(at(-20).Add(SituationQuietPeriod)),
			wantReason: sit.CloseReasonStabilized,
		},
		{
			name:       "a finding finished only by its recovery cap expires",
			input:      EvaluationInput{Raised: true, Members: []Member{findingMember(-60, -20, schematypes.WatchStatusRecoveryUnverified)}},
			want:       new(at(-20).Add(SituationQuietPeriod)),
			wantReason: sit.CloseReasonExpired,
		},
		{
			name: "an unverified finding with a resolved alert stabilizes",
			input: EvaluationInput{Raised: true, Members: []Member{
				findingMember(-60, -20, schematypes.WatchStatusRecoveryUnverified),
				member(-60, new(-30), 0),
			}},
			want:       new(at(-20).Add(SituationQuietPeriod)),
			wantReason: sit.CloseReasonStabilized,
		},
		{
			name:       "a hold defers closure",
			input:      EvaluationInput{HoldUntil: new(at(120)), Members: []Member{member(-60, new(-50), 0)}},
			want:       new(at(120)),
			wantReason: sit.CloseReasonExpired,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.Now = evaluationNow
			closeableAt := tc.input.CloseableAt()
			if tc.want == nil {
				assert.Nil(t, closeableAt)
				return
			}
			if assert.NotNil(t, closeableAt) {
				assert.Equal(t, *tc.want, *closeableAt)
			}
			assert.Equal(t, tc.wantReason, tc.input.CloseReason())
		})
	}
}

func TestNextDeadline(t *testing.T) {
	cases := []struct {
		name  string
		input EvaluationInput
		want  *time.Time
	}{
		{
			name:  "closure of a raised situation",
			input: EvaluationInput{Raised: true, CreatedAt: at(-60), Members: []Member{member(-60, new(-10), 0)}},
			want:  new(at(-10).Add(SituationQuietPeriod)),
		},
		{
			name:  "the end of a raised situation's hold",
			input: EvaluationInput{Raised: true, CreatedAt: at(-60), HoldUntil: new(at(30)), Members: []Member{member(-60, nil, 20)}},
			want:  new(at(30)),
		},
		{
			name:  "the end of a candidate's collection window",
			input: EvaluationInput{CreatedAt: at(0), Members: []Member{member(0, nil, 0)}},
			want:  new(at(0).Add(CollectionWindow)),
		},
		{
			name:  "an alert reaching the novelty active time",
			input: EvaluationInput{CreatedAt: at(-10), Members: []Member{member(-10, nil, 2)}},
			want:  new(at(3)),
		},
		{
			name:  "an alert reaching persistence without a baseline",
			input: EvaluationInput{CreatedAt: at(-10), Members: []Member{member(-10, nil, 20)}},
			want:  new(at(10)),
		},
		{
			name: "a critical alert reaching persistence before sufficient history",
			input: func() EvaluationInput {
				critical := member(-10, nil, 2)
				critical.Observation.Alert.Severity = schematypes.SignalSeverityCritical
				return EvaluationInput{CreatedAt: at(-10), Members: []Member{critical}}
			}(),
			want: new(at(1)),
		},
		{
			name:  "a muted candidate waits only for closure",
			input: EvaluationInput{CreatedAt: at(-10), Muted: true, Members: []Member{member(-10, nil, 20)}},
			want:  new(at(-10).Add(CandidateMaxAge)),
		},
		{
			name: "the retry of an unavailable judge",
			input: EvaluationInput{
				CreatedAt: at(-60),
				Members:   []Member{member(-60, new(-10), 0)},
				Latest:    &LatestJudgment{JudgedAt: at(-1), Judge: JudgeUnavailable},
			},
			want: new(at(-1).Add(JudgeRetryAfter)),
		},
		{
			name:  "nothing for a raised situation with unfinished evidence",
			input: EvaluationInput{Raised: true, CreatedAt: at(-10), Members: []Member{member(-10, nil, 20)}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.Now = evaluationNow
			assert.Equal(t, tc.want, tc.input.NextDeadline())
		})
	}
}

func TestStartsEarly(t *testing.T) {
	withObservation := func(change func(*rez.SituationObservation)) []Member {
		critical := member(-10, nil, 10)
		change(&critical.Observation)
		return []Member{critical}
	}
	unchanged := func(*rez.SituationObservation) {}
	collected := at(-10)

	cases := []struct {
		name  string
		input EvaluationInput
		want  bool
	}{
		{
			name:  "a critical, default-attention, active alert after collection",
			input: EvaluationInput{CreatedAt: collected, Members: withObservation(unchanged)},
			want:  true,
		},
		{
			name:  "not while collecting",
			input: EvaluationInput{CreatedAt: at(-1), Members: withObservation(unchanged)},
		},
		{
			name: "not for a warning alert",
			input: EvaluationInput{CreatedAt: collected, Members: withObservation(func(observation *rez.SituationObservation) {
				observation.Severity = schematypes.SignalSeverityWarning
			})},
		},
		{
			name: "not for an unknown severity",
			input: EvaluationInput{CreatedAt: collected, Members: withObservation(func(observation *rez.SituationObservation) {
				observation.Severity = schematypes.SignalSeverityUnknown
			})},
		},
		{
			name: "not for a watch-only source",
			input: EvaluationInput{CreatedAt: collected, Members: withObservation(func(observation *rez.SituationObservation) {
				observation.Attention = obsrc.AttentionLevelWatchOnly
			})},
		},
		{
			name: "not for a join-only source",
			input: EvaluationInput{CreatedAt: collected, Members: withObservation(func(observation *rez.SituationObservation) {
				observation.Attention = obsrc.AttentionLevelJoinOnly
			})},
		},
		{
			name: "not for an alert that stopped firing",
			input: EvaluationInput{CreatedAt: collected, Members: withObservation(func(observation *rez.SituationObservation) {
				observation.Active = false
			})},
		},
		{
			name:  "not for a muted candidate",
			input: EvaluationInput{CreatedAt: collected, Muted: true, Members: withObservation(unchanged)},
		},
		{
			name:  "not for a raised situation",
			input: EvaluationInput{CreatedAt: collected, Raised: true, Members: withObservation(unchanged)},
		},
		{
			name: "not for a non-alert observation",
			input: EvaluationInput{CreatedAt: collected, Members: withObservation(func(observation *rez.SituationObservation) {
				observation.Alert = nil
			})},
		},
		{
			name: "a critical alert beside a warning one",
			input: EvaluationInput{CreatedAt: collected, Members: append(withObservation(func(observation *rez.SituationObservation) {
				observation.Severity = schematypes.SignalSeverityWarning
			}), member(-5, nil, 5))},
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.Now = evaluationNow
			assert.Equal(t, tc.want, tc.input.StartsEarly())
		})
	}
}
