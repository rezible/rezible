package db

import (
	"context"
	"fmt"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	osc "github.com/rezible/rezible/ent/observationscope"
	osce "github.com/rezible/rezible/ent/observationscopeentity"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
)

// The methods in this file, with ent.SituationObservation.Ref, are where an observation reference meets the
// schema. A new observation kind adds its field to rez.SituationObservationRef, its edges and single-reference
// checks, and a case to each of them; an unhandled kind is a programming error.

// setObservationRef sets the observed reference on a new observation.
func (s *SituationService) setObservationRef(create *ent.SituationObservationCreate, ref rez.SituationObservationRef) *ent.SituationObservationCreate {
	switch ref.Kind() {
	case schematypes.SituationObservationKindAlertEpisode:
		return create.SetAlertEpisodeID(ref.AlertEpisodeID)
	case schematypes.SituationObservationKindWatchFinding:
		return create.SetWatchFindingID(ref.WatchFindingID)
	case schematypes.SituationObservationKindHumanReport:
		return create.SetHumanReportID(ref.HumanReportID)
	}
	panic(fmt.Sprintf("unhandled situation observation kind %q", ref.Kind()))
}

// setScopeRef sets the observation's reference on a new scope, returning the column that is unique by
// observation.
func (s *SituationService) setScopeRef(create *ent.ObservationScopeCreate, ref rez.SituationObservationRef) (*ent.ObservationScopeCreate, string) {
	switch ref.Kind() {
	case schematypes.SituationObservationKindAlertEpisode:
		return create.SetAlertEpisodeID(ref.AlertEpisodeID), osc.FieldAlertEpisodeID
	case schematypes.SituationObservationKindWatchFinding:
		return create.SetWatchFindingID(ref.WatchFindingID), osc.FieldWatchFindingID
	case schematypes.SituationObservationKindHumanReport:
		return create.SetHumanReportID(ref.HumanReportID), osc.FieldHumanReportID
	}
	panic(fmt.Sprintf("unhandled situation observation kind %q", ref.Kind()))
}

// scopeOf matches the observation's scope.
func (s *SituationService) scopeOf(ref rez.SituationObservationRef) predicate.ObservationScope {
	switch ref.Kind() {
	case schematypes.SituationObservationKindAlertEpisode:
		return osc.AlertEpisodeID(ref.AlertEpisodeID)
	case schematypes.SituationObservationKindWatchFinding:
		return osc.WatchFindingID(ref.WatchFindingID)
	case schematypes.SituationObservationKindHumanReport:
		return osc.HumanReportID(ref.HumanReportID)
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
	return sitobs.Or(
		scopeColumnIn(sitobs.FieldAlertEpisodeID),
		scopeColumnIn(sitobs.FieldWatchFindingID),
		scopeColumnIn(sitobs.FieldHumanReportID),
	)
}

func (s *SituationService) ObservesEntities(entityIDs ...uuid.UUID) predicate.SituationObservation {
	return s.hasScopeWith(osc.HasEntitiesWith(osce.KnowledgeEntityIDIn(entityIDs...)))
}

// scopesOfAny matches the scopes of any of the references.
func (s *SituationService) scopesOfAny(refs ...rez.SituationObservationRef) predicate.ObservationScope {
	ids := s.refIDsByKind(refs)
	return osc.Or(
		osc.AlertEpisodeIDIn(ids[schematypes.SituationObservationKindAlertEpisode]...),
		osc.WatchFindingIDIn(ids[schematypes.SituationObservationKindWatchFinding]...),
		osc.HumanReportIDIn(ids[schematypes.SituationObservationKindHumanReport]...),
	)
}

// observesAny matches the observations of any of the references.
func (s *SituationService) observesAny(refs ...rez.SituationObservationRef) predicate.SituationObservation {
	ids := s.refIDsByKind(refs)
	return sitobs.Or(
		sitobs.AlertEpisodeIDIn(ids[schematypes.SituationObservationKindAlertEpisode]...),
		sitobs.WatchFindingIDIn(ids[schematypes.SituationObservationKindWatchFinding]...),
		sitobs.HumanReportIDIn(ids[schematypes.SituationObservationKindHumanReport]...),
	)
}

// refIDsByKind are the IDs the references name, by kind. A reference that is not valid is a programming error.
func (s *SituationService) refIDsByKind(refs []rez.SituationObservationRef) map[schematypes.SituationObservationKind][]uuid.UUID {
	ids := make(map[schematypes.SituationObservationKind][]uuid.UUID)
	for _, ref := range refs {
		kind := ref.Kind()
		if kind == "" {
			panic(fmt.Sprintf("invalid situation observation reference %+v", ref))
		}
		ids[kind] = append(ids[kind], ref.ID())
	}
	return ids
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
	opts.EnvelopeOnly = false
	return s.loadObservations(ctx, refs, opts)
}

// LoadObservationEnvelopes describes the observations for display by reference, each from the source of its
// kind, without their evidence. An unknown kind or observation is invalid input.
func (s *SituationService) LoadObservationEnvelopes(ctx context.Context, refs []rez.SituationObservationRef) (map[rez.SituationObservationRef]rez.SituationObservationEnvelope, error) {
	observations, loadErr := s.loadObservations(ctx, refs, rez.LoadSituationObservationsOptions{EnvelopeOnly: true})
	if loadErr != nil {
		return nil, loadErr
	}
	envelopes := make(map[rez.SituationObservationRef]rez.SituationObservationEnvelope, len(observations))
	for ref, observation := range observations {
		envelopes[ref] = observation.SituationObservationEnvelope
	}
	return envelopes, nil
}

func (s *SituationService) loadObservations(ctx context.Context, refs []rez.SituationObservationRef, opts rez.LoadSituationObservationsOptions) (map[rez.SituationObservationRef]rez.SituationObservation, error) {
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

// ReadObservationMetric reads the metric of the observation's source through the source of its kind.
func (s *SituationService) ReadObservationMetric(ctx context.Context, ref rez.SituationObservationRef) (*rez.ObservationMetric, error) {
	metrics, hasMetrics := s.sources[ref.Kind()].(rez.SituationObservationMetricSource)
	if !hasMetrics {
		return nil, fmt.Errorf("%w: %q observations have no metric", errs.ErrInvalidInput, ref.Kind())
	}
	return metrics.ReadObservationMetric(ctx, ref)
}

// observationSourceOf returns the observation source adapter for the producer owning source.
func (s *SituationService) observationSourceOf(source *ent.ObservationSource) (rez.SituationObservationSource, error) {
	var kind schematypes.SituationObservationKind
	switch source.Kind() {
	case ent.ObservationSourceKindAlertDefinition:
		kind = schematypes.SituationObservationKindAlertEpisode
	case ent.ObservationSourceKindAutoWatchDefinition:
		kind = schematypes.SituationObservationKindWatchFinding
	default:
		return nil, fmt.Errorf("no situation observation source for observation source kind %q", source.Kind())
	}
	observationSource, found := s.sources[kind]
	if !found {
		return nil, fmt.Errorf("no situation observation source for observation kind %q", kind)
	}
	return observationSource, nil
}

func (s *SituationService) SetObservationSourceAttention(ctx context.Context, id uuid.UUID, level obsrc.AttentionLevel) (*ent.ObservationSource, error) {
	if levelErr := obsrc.AttentionLevelValidator(level); levelErr != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, levelErr)
	}
	userID, hasUser := execution.GetContext(ctx).UserID()
	if !hasUser {
		return nil, fmt.Errorf("%w: setting observation source attention requires a user", errs.ErrForbidden)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.ObservationSource, error) {
		// The producer reference never changes, so reading it takes no lock and leaves the producer's lock first.
		querySource := tx.ObservationSource.Query().
			Where(obsrc.ID(id)).
			Select(obsrc.FieldAlertDefinitionID, obsrc.FieldAutoWatchDefinitionID)
		source, sourceErr := querySource.Only(ctx)
		if sourceErr != nil {
			return nil, fmt.Errorf("query observation source: %w", sourceErr)
		}
		observationSource, kindErr := s.observationSourceOf(source)
		if kindErr != nil {
			return nil, kindErr
		}
		unclosed, lockErr := observationSource.LockSourceObservations(ctx, id)
		if lockErr != nil {
			return nil, lockErr
		}
		updateAttention := tx.ObservationSource.Update().
			Where(obsrc.ID(id), obsrc.AttentionLevelNEQ(level)).
			SetAttentionLevel(level).
			SetAttentionSetAt(s.clock.Now()).
			SetAttentionSetByUserID(userID)
		updated, updateErr := updateAttention.Save(ctx)
		if updateErr != nil {
			return nil, fmt.Errorf("update observation source attention: %w", updateErr)
		}
		if updated > 0 && len(unclosed) > 0 {
			notifications := make([]river.InsertManyParams, len(unclosed))
			for i, ref := range unclosed {
				notifications[i] = river.InsertManyParams{Args: jobs.ProcessSituationObservation{Ref: ref}}
			}
			if _, insertErr := s.jobs.InsertMany(ctx, notifications); insertErr != nil {
				return nil, fmt.Errorf("insert process situation observation jobs: %w", insertErr)
			}
		}
		return tx.ObservationSource.Get(ctx, id)
	})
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
		scopes[scope.Ref()] = scope
	}
	return scopes, nil
}
