package situations

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
)

func TestNewestAlertObservations(t *testing.T) {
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

			newest := NewestAlertObservations(envelopes)

			require.Len(t, newest, 2, "one episode per alert")
			for _, envelope := range newest {
				if envelope.Source.ID == sourceID {
					require.Equal(t, tc.newest, envelope.Ref.AlertEpisodeID)
				}
			}
		})
	}
}
