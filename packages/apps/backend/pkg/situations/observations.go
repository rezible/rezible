// Package situations holds the pure situation decisions over observations.
package situations

import (
	"bytes"
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
)

// AlertFactsMaxInstances is the most active instances, with labels, described in an alert observation's facts.
const AlertFactsMaxInstances = 5

// ObservationSourceID is the ID of the observation source that produced the observation, nil for a one-off
// observation.
func ObservationSourceID(envelope rez.SituationObservationEnvelope) *uuid.UUID {
	if envelope.Source == nil {
		return nil
	}
	return &envelope.Source.ID
}

// Seeds reports whether the observation may start a candidate: its severity is not info and its source's
// attention is not join-only. A watch finding seeds only while its watch sends notices and still
// confirms its regression; a finding a correction no longer confirms stays on a situation it joined. A person's
// report never seeds: its reporter raised its situation, so it is no input to automatic raise reasons, and it
// cannot be another seeding source for a watch-only observation.
func Seeds(observation rez.SituationObservation) bool {
	if observation.Ref.Kind() == schematypes.SituationObservationKindHumanReport {
		return false
	}
	if watch := observation.WatchFinding; watch != nil && (!watch.NoticesEnabled || !watch.Status.Confirmed()) {
		return false
	}
	return observation.Severity != schematypes.SignalSeverityInfo && observation.Attention != obsrc.AttentionLevelJoinOnly
}

// EligibleAt reports whether the observation may still be placed: it has not finished more than OneHopWindow
// before now. An observation that resolved but has not finished, such as an episode in its flap grace, is
// eligible. A watch finding its watch no longer confirms is not placed.
func EligibleAt(observation rez.SituationObservation, now time.Time) bool {
	if watch := observation.WatchFinding; watch != nil && !watch.Status.Confirmed() {
		return false
	}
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

// NewestBySource returns each source's newest observation: the latest started, then the lowest reference.
// Observations without a source are left out.
func NewestBySource(envelopes map[rez.SituationObservationRef]rez.SituationObservationEnvelope) []rez.SituationObservationEnvelope {
	newest := make(map[uuid.UUID]rez.SituationObservationEnvelope)
	for _, envelope := range envelopes {
		if envelope.Source == nil {
			continue
		}
		current, seen := newest[envelope.Source.ID]
		if !seen || cmp.Or(envelope.StartedAt.Compare(current.StartedAt), strings.Compare(current.Ref.String(), envelope.Ref.String())) > 0 {
			newest[envelope.Source.ID] = envelope
		}
	}
	return slices.Collect(maps.Values(newest))
}

// ObservedSegments are, by knowledge entity, the distinct segments of the observations whose scope holds the
// entity, uuid.Nil for one that stated none, sorted. An observation without an envelope is left out.
func ObservedSegments(
	scopes map[rez.SituationObservationRef]*ent.ObservationScope,
	envelopes map[rez.SituationObservationRef]rez.SituationObservationEnvelope,
) map[uuid.UUID][]uuid.UUID {
	byEntity := make(map[uuid.UUID]mapset.Set[uuid.UUID])
	for ref, scope := range scopes {
		envelope, found := envelopes[ref]
		if !found {
			continue
		}
		segment := uuid.Nil
		if envelope.EnvironmentSegmentID != nil {
			segment = *envelope.EnvironmentSegmentID
		}
		for _, row := range scope.Edges.Entities {
			segments, seen := byEntity[row.KnowledgeEntityID]
			if !seen {
				segments = mapset.NewThreadUnsafeSet[uuid.UUID]()
				byEntity[row.KnowledgeEntityID] = segments
			}
			segments.Add(segment)
		}
	}
	observed := make(map[uuid.UUID][]uuid.UUID, len(byEntity))
	for entityID, segments := range byEntity {
		sorted := segments.ToSlice()
		slices.SortFunc(sorted, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		observed[entityID] = sorted
	}
	return observed
}

// ClosedUnmerged reports whether the situation was closed rather than merged into another.
func ClosedUnmerged(situation *ent.Situation) bool {
	return situation.ClosedAt != nil && (situation.CloseReason == nil || *situation.CloseReason != sit.CloseReasonMerged)
}
