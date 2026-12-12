package situations

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

func TestAPersonsReportNeverSeeds(t *testing.T) {
	report := rez.SituationObservation{SituationObservationEnvelope: rez.SituationObservationEnvelope{
		Ref:      rez.SituationObservationRef{HumanReportID: uuid.New()},
		Severity: schematypes.SignalSeverityUnknown,
	}}
	assert.False(t, Seeds(report), "a report cannot be another seeding source for a watch-only observation")
}

func TestNewestBySource(t *testing.T) {
	startedAt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	lowID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	highID := uuid.MustParse("00000000-0000-0000-0000-000000000002")
	episode := func(sourceID, episodeID uuid.UUID, started time.Time) rez.SituationObservationEnvelope {
		return rez.SituationObservationEnvelope{
			Ref:       rez.SituationObservationRef{AlertEpisodeID: episodeID},
			Source:    &rez.SituationObservationEnvelopeSource{ID: sourceID},
			StartedAt: started,
		}
	}
	sourceID := uuid.New()
	cases := []struct {
		name     string
		episodes []rez.SituationObservationEnvelope
		newest   uuid.UUID
	}{
		{"the latest started", []rez.SituationObservationEnvelope{episode(sourceID, lowID, startedAt), episode(sourceID, highID, startedAt.Add(time.Minute))}, highID},
		{"the lowest episode ID when started together", []rez.SituationObservationEnvelope{episode(sourceID, highID, startedAt), episode(sourceID, lowID, startedAt)}, lowID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			envelopes := make(map[rez.SituationObservationRef]rez.SituationObservationEnvelope)
			for _, envelope := range tc.episodes {
				envelopes[envelope.Ref] = envelope
			}
			other := episode(uuid.New(), uuid.New(), startedAt)
			envelopes[other.Ref] = other
			sourceless := episode(uuid.Nil, uuid.New(), startedAt.Add(time.Hour))
			sourceless.Source = nil
			envelopes[sourceless.Ref] = sourceless

			newest := NewestBySource(envelopes)

			require.Len(t, newest, 2, "one observation per source, none without a source")
			for _, envelope := range newest {
				if envelope.Source.ID == sourceID {
					require.Equal(t, tc.newest, envelope.Ref.AlertEpisodeID)
				}
			}
		})
	}
}

func TestObservedSegments(t *testing.T) {
	checkout, payments := uuid.New(), uuid.New()
	eu := uuid.New()
	inEU := rez.SituationObservationRef{AlertEpisodeID: uuid.New()}
	unsegmented := rez.SituationObservationRef{AlertEpisodeID: uuid.New()}
	withoutEnvelope := rez.SituationObservationRef{AlertEpisodeID: uuid.New()}
	scope := func(entities ...uuid.UUID) *ent.ObservationScope {
		rows := make([]*ent.ObservationScopeEntity, len(entities))
		for index, entityID := range entities {
			rows[index] = &ent.ObservationScopeEntity{KnowledgeEntityID: entityID}
		}
		return &ent.ObservationScope{Edges: ent.ObservationScopeEdges{Entities: rows}}
	}
	scopes := map[rez.SituationObservationRef]*ent.ObservationScope{
		inEU:            scope(checkout, payments),
		unsegmented:     scope(checkout),
		withoutEnvelope: scope(payments),
	}
	envelopes := map[rez.SituationObservationRef]rez.SituationObservationEnvelope{
		inEU:        {Ref: inEU, EnvironmentSegmentID: &eu},
		unsegmented: {Ref: unsegmented},
	}

	observed := ObservedSegments(scopes, envelopes)

	assert.Equal(t, map[uuid.UUID][]uuid.UUID{checkout: {uuid.Nil, eu}, payments: {eu}}, observed)
}
