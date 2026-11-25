package db

import (
	"context"
	"fmt"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	osc "github.com/rezible/rezible/ent/observationscope"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	"github.com/rezible/rezible/pkg/errs"
)

// The methods in this file, with ent.SituationObservation.Ref, are where an observation reference meets the
// schema. A new observation kind adds its field to rez.SituationObservationRef, its edges and single-reference
// checks, and a case to each of them; an unhandled kind is a programming error.

// setObservationRef sets the observed reference on a new observation.
func (s *SituationService) setObservationRef(create *ent.SituationObservationCreate, ref rez.SituationObservationRef) *ent.SituationObservationCreate {
	switch ref.Kind() {
	case schematypes.SituationObservationKindAlertEpisode:
		return create.SetAlertEpisodeID(ref.AlertEpisodeID)
	}
	panic(fmt.Sprintf("unhandled situation observation kind %q", ref.Kind()))
}

// setScopeRef sets the observation's reference on a new scope, returning the column that is unique by
// observation.
func (s *SituationService) setScopeRef(create *ent.ObservationScopeCreate, ref rez.SituationObservationRef) (*ent.ObservationScopeCreate, string) {
	switch ref.Kind() {
	case schematypes.SituationObservationKindAlertEpisode:
		return create.SetAlertEpisodeID(ref.AlertEpisodeID), osc.FieldAlertEpisodeID
	}
	panic(fmt.Sprintf("unhandled situation observation kind %q", ref.Kind()))
}

// scopeOf matches the observation's scope.
func (s *SituationService) scopeOf(ref rez.SituationObservationRef) predicate.ObservationScope {
	switch ref.Kind() {
	case schematypes.SituationObservationKindAlertEpisode:
		return osc.AlertEpisodeID(ref.AlertEpisodeID)
	}
	panic(fmt.Sprintf("unhandled situation observation kind %q", ref.Kind()))
}

// hasScopeWith matches the observations whose scope matches. Observations have no edge to their scopes, so
// each kind matches its reference column against the same column of the matching scopes.
func (s *SituationService) hasScopeWith(preds ...predicate.ObservationScope) predicate.SituationObservation {
	scopeColumnIn := func(column string) predicate.SituationObservation {
		return func(sel *sql.Selector) {
			scopes := sql.Table(osc.Table)
			matching := sql.Select(scopes.C(column)).From(scopes)
			for _, pred := range preds {
				pred(matching)
			}
			sel.Where(sql.In(sel.C(column), matching))
		}
	}
	return sitobs.Or(scopeColumnIn(sitobs.FieldAlertEpisodeID))
}

// scopeRef is the reference of the observation the scope belongs to.
func (s *SituationService) scopeRef(scope *ent.ObservationScope) rez.SituationObservationRef {
	var ref rez.SituationObservationRef
	if scope.AlertEpisodeID != nil {
		ref.AlertEpisodeID = *scope.AlertEpisodeID
	}
	return ref
}

// scopesOfAny matches the scopes of any of the references.
func (s *SituationService) scopesOfAny(refs ...rez.SituationObservationRef) predicate.ObservationScope {
	var alertEpisodeIDs []uuid.UUID
	for _, ref := range refs {
		switch ref.Kind() {
		case schematypes.SituationObservationKindAlertEpisode:
			alertEpisodeIDs = append(alertEpisodeIDs, ref.AlertEpisodeID)
		default:
			panic(fmt.Sprintf("unhandled situation observation kind %q", ref.Kind()))
		}
	}
	return osc.Or(osc.AlertEpisodeIDIn(alertEpisodeIDs...))
}

// observesAny matches the observations of any of the references.
func (s *SituationService) observesAny(refs ...rez.SituationObservationRef) predicate.SituationObservation {
	var alertEpisodeIDs []uuid.UUID
	for _, ref := range refs {
		switch ref.Kind() {
		case schematypes.SituationObservationKindAlertEpisode:
			alertEpisodeIDs = append(alertEpisodeIDs, ref.AlertEpisodeID)
		default:
			panic(fmt.Sprintf("unhandled situation observation kind %q", ref.Kind()))
		}
	}
	return sitobs.Or(sitobs.AlertEpisodeIDIn(alertEpisodeIDs...))
}

// observedRefs lists the references the situation observes.
func (s *SituationService) observedRefs(ctx context.Context, situationID uuid.UUID) ([]rez.SituationObservationRef, error) {
	observations, queryErr := s.db.Client(ctx).SituationObservation.Query().
		Where(sitobs.SituationID(situationID)).
		All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query situation observations: %w", queryErr)
	}
	refs := make([]rez.SituationObservationRef, len(observations))
	for i, observation := range observations {
		refs[i] = observation.Ref()
	}
	return refs, nil
}

// refsByKind groups the distinct references by kind. A kind without a source is invalid input.
func (s *SituationService) refsByKind(refs []rez.SituationObservationRef) (map[schematypes.SituationObservationKind][]rez.SituationObservationRef, error) {
	byKind := make(map[schematypes.SituationObservationKind][]rez.SituationObservationRef)
	for _, ref := range mapset.NewSet(refs...).ToSlice() {
		if _, ok := s.sources[ref.Kind()]; !ok {
			return nil, fmt.Errorf("%w: unknown observation kind %q", errs.ErrInvalidInput, ref.Kind())
		}
		byKind[ref.Kind()] = append(byKind[ref.Kind()], ref)
	}
	return byKind, nil
}

// LoadObservations describes the observations by reference, each from the source of its kind. An unknown
// kind or observation is invalid input.
func (s *SituationService) LoadObservations(ctx context.Context, refs []rez.SituationObservationRef, opts rez.LoadSituationObservationsOptions) (map[rez.SituationObservationRef]rez.SituationObservation, error) {
	byKind, kindsErr := s.refsByKind(refs)
	if kindsErr != nil {
		return nil, kindsErr
	}
	observations := make(map[rez.SituationObservationRef]rez.SituationObservation, len(refs))
	for kind, kindRefs := range byKind {
		loaded, loadErr := s.sources[kind].LoadObservations(ctx, kindRefs, opts)
		if loadErr != nil {
			return nil, fmt.Errorf("load %s observations: %w", kind, loadErr)
		}
		for _, observation := range loaded {
			observations[observation.Ref] = observation
		}
	}
	if len(observations) != mapset.NewSet(refs...).Cardinality() {
		return nil, fmt.Errorf("%w: observation not found", errs.ErrInvalidInput)
	}
	return observations, nil
}

// LoadObservationEnvelopes describes the observations for display by reference, each from the source of its
// kind. An unknown kind or observation is invalid input.
func (s *SituationService) LoadObservationEnvelopes(ctx context.Context, refs []rez.SituationObservationRef) (map[rez.SituationObservationRef]rez.SituationObservationEnvelope, error) {
	byKind, kindsErr := s.refsByKind(refs)
	if kindsErr != nil {
		return nil, kindsErr
	}
	envelopes := make(map[rez.SituationObservationRef]rez.SituationObservationEnvelope, len(refs))
	for kind, kindRefs := range byKind {
		loaded, loadErr := s.sources[kind].LoadObservationEnvelopes(ctx, kindRefs)
		if loadErr != nil {
			return nil, fmt.Errorf("load %s observation envelopes: %w", kind, loadErr)
		}
		for _, envelope := range loaded {
			envelopes[envelope.Ref] = envelope
		}
	}
	if len(envelopes) != mapset.NewSet(refs...).Cardinality() {
		return nil, fmt.Errorf("%w: observation not found", errs.ErrInvalidInput)
	}
	return envelopes, nil
}

// LoadObservationScopes returns the stored scopes of the observations by reference, with their entities and
// the entities' knowledge entities. An observation with no stored scope is absent.
func (s *SituationService) LoadObservationScopes(ctx context.Context, refs []rez.SituationObservationRef) (map[rez.SituationObservationRef]*ent.ObservationScope, error) {
	scopes := make(map[rez.SituationObservationRef]*ent.ObservationScope, len(refs))
	if len(refs) == 0 {
		return scopes, nil
	}
	queryScopes := s.db.Client(ctx).ObservationScope.Query().
		Where(s.scopesOfAny(refs...)).
		WithEntities(func(q *ent.ObservationScopeEntityQuery) {
			q.WithKnowledgeEntity()
		})
	loaded, queryErr := queryScopes.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query observation scopes: %w", queryErr)
	}
	for _, scope := range loaded {
		scopes[s.scopeRef(scope)] = scope
	}
	return scopes, nil
}
