// Package situations holds the pure situation decisions over observations.
package situations

import (
	"bytes"
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

// AlertFactsMaxInstances is the most active instances, with labels, described in an alert observation's facts.
const AlertFactsMaxInstances = 5

// Seeds reports whether the observation may start a candidate: its severity is not info and its signal's
// attention is not join-only.
func Seeds(observation rez.SituationObservation) bool {
	return observation.Severity != schematypes.SignalSeverityInfo && observation.SignalAttention != obsrc.AttentionLevelJoinOnly
}

// EligibleAt reports whether the observation may still be placed: it has not finished more than OneHopWindow
// before now. An observation that resolved but has not finished, such as an episode in its flap grace, is
// eligible.
func EligibleAt(observation rez.SituationObservation, now time.Time) bool {
	return observation.FinishedAt == nil || now.Sub(*observation.FinishedAt) <= OneHopWindow
}

// RuntimeEntity is one of a situation's runtime entities. It is matching when an observation that is not broad
// touches it.
type RuntimeEntity struct {
	Entity   *ent.KnowledgeEntity
	Matching bool
}

// RuntimeEntities are the distinct entities of the observations' scopes, loaded with their entities and the
// entities' knowledge entities, ordered by ID.
func RuntimeEntities(scopes map[rez.SituationObservationRef]*ent.ObservationScope) []RuntimeEntity {
	byID := make(map[uuid.UUID]*RuntimeEntity)
	for _, scope := range scopes {
		for _, row := range scope.Edges.Entities {
			// A merge committed between loading the scope rows and their entities hides the merged entity. The
			// merge moved the row to the survivor, which the next read loads.
			if row.Edges.KnowledgeEntity == nil {
				continue
			}
			entity, seen := byID[row.KnowledgeEntityID]
			if !seen {
				entity = &RuntimeEntity{Entity: row.Edges.KnowledgeEntity}
				byID[row.KnowledgeEntityID] = entity
			}
			entity.Matching = entity.Matching || !scope.Broad
		}
	}
	entities := make([]RuntimeEntity, 0, len(byID))
	for _, id := range slices.SortedFunc(maps.Keys(byID), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }) {
		entities = append(entities, *byID[id])
	}
	return entities
}

// NewestAlertObservations returns each observed alert's newest observed episode: the latest started, then the
// lowest episode ID.
func NewestAlertObservations(envelopes map[rez.SituationObservationRef]rez.SituationObservationEnvelope) []rez.SituationObservationEnvelope {
	newest := make(map[uuid.UUID]rez.SituationObservationEnvelope)
	for ref, envelope := range envelopes {
		if ref.Kind() != schematypes.SituationObservationKindAlertEpisode {
			continue
		}
		// An alert episode's source is its alert definition's.
		alertID := envelope.Source.ID
		current, seen := newest[alertID]
		if !seen || cmp.Or(envelope.StartedAt.Compare(current.StartedAt), bytes.Compare(current.Ref.AlertEpisodeID[:], ref.AlertEpisodeID[:])) > 0 {
			newest[alertID] = envelope
		}
	}
	return slices.Collect(maps.Values(newest))
}
