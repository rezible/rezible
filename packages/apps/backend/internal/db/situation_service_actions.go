package db

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	cpi "github.com/rezible/rezible/ent/changepointinvolvement"
	inc "github.com/rezible/rezible/ent/incident"
	"github.com/rezible/rezible/ent/predicate"
	sit "github.com/rezible/rezible/ent/situation"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	sa "github.com/rezible/rezible/ent/systemanalysis"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	wch "github.com/rezible/rezible/ent/watch"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/environments"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/messages"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

// actionSubjectRole is the role of the entities an action affected.
const actionSubjectRole = "affected"

func (s *SituationService) MessageHandlers() []rez.MessageEventHandler {
	return []rez.MessageEventHandler{
		messages.NewEventHandler("db.SituationService.onDeploymentRecorded", func(ctx context.Context, ev *rez.EventOnDeploymentRecorded) error {
			return s.CaptureDeploymentAction(ctx, ev.ChangePointID)
		}),
		// The deployment a rollout reverts may be found only once its attribution compares revisions.
		messages.NewEventHandler("db.SituationService.onDeploymentAttributed", func(ctx context.Context, ev *rez.EventOnDeploymentAttributed) error {
			return s.CaptureDeploymentAction(ctx, ev.ChangePointID)
		}),
	}
}

// situationReach is where a situation's observations are: the entities of their scopes, each with the segments
// of the observations holding it, in the situation's environment.
type situationReach struct {
	environmentID uuid.UUID
	segments      map[uuid.UUID][]uuid.UUID
	tree          *environments.SegmentTree
}

// situationScopeLoader loads the stored scopes and envelopes of observations.
type situationScopeLoader interface {
	LoadObservationScopes(ctx context.Context, refs []rez.SituationObservationRef) (map[rez.SituationObservationRef]*ent.ObservationScope, error)
	LoadObservationEnvelopes(ctx context.Context, refs []rez.SituationObservationRef) (map[rez.SituationObservationRef]rez.SituationObservationEnvelope, error)
}

// situationReaches loads the reach of situations, sharing the segment trees of their environments.
type situationReaches struct {
	db     rez.Database
	loader situationScopeLoader
	trees  *segmentTrees
}

func newSituationReaches(db rez.Database, loader situationScopeLoader) *situationReaches {
	return &situationReaches{db: db, loader: loader, trees: newSegmentTrees(db)}
}

func (r *situationReaches) get(ctx context.Context, situation *ent.Situation) (*situationReach, error) {
	observations, queryErr := r.db.Client(ctx).SituationObservation.Query().
		Where(sitobs.SituationID(situation.ID)).
		All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query situation observations: %w", queryErr)
	}
	refs := make([]rez.SituationObservationRef, len(observations))
	for i, observation := range observations {
		refs[i] = observation.Ref()
	}
	scopes, scopesErr := r.loader.LoadObservationScopes(ctx, refs)
	if scopesErr != nil {
		return nil, fmt.Errorf("load observation scopes: %w", scopesErr)
	}
	envelopes, envelopesErr := r.loader.LoadObservationEnvelopes(ctx, refs)
	if envelopesErr != nil {
		return nil, fmt.Errorf("load observation envelopes: %w", envelopesErr)
	}
	tree, treeErr := r.trees.get(ctx, situation.EnvironmentID)
	if treeErr != nil {
		return nil, treeErr
	}
	return &situationReach{
		environmentID: situation.EnvironmentID,
		segments:      situations.ObservedSegments(scopes, envelopes),
		tree:          tree,
	}, nil
}

// touches reports whether a fact about the entity, in the environment and segment, is where the situation
// observed it: in its environment, in a segment the same as or possibly overlapping the entity's observed ones.
func (r *situationReach) touches(entityID, environmentID uuid.UUID, segmentID *uuid.UUID) bool {
	segments, observed := r.segments[entityID]
	if !observed {
		return false
	}
	relation := r.tree.Relate(rez.EnvironmentScope{EnvironmentID: r.environmentID, SegmentIDs: segments}, environmentID, segmentID)
	return relation == rez.EnvironmentScopeSame || relation == rez.EnvironmentScopeMayOverlap
}

// changedServices are the entities the deployment directly changed.
func (s *SituationService) changedServices(point *ent.ChangePoint) map[uuid.UUID]*ent.KnowledgeEntity {
	services := make(map[uuid.UUID]*ent.KnowledgeEntity)
	for _, involvement := range point.Edges.Involvement {
		alias := involvement.Edges.SubjectAlias
		if involvement.Role != projections.RoleChangedSubject || alias == nil || alias.EntityID == nil {
			continue
		}
		services[*alias.EntityID] = alias.Edges.Entity
	}
	return services
}

func (s *SituationService) CaptureDeploymentAction(ctx context.Context, changePointID uuid.UUID) error {
	affected, captureErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) ([]uuid.UUID, error) {
		// Each recorded phase and attribution of one deployment captures it again, and two captures at once would
		// both create its entry. The change point's row lock serializes them; it is taken before any situation's.
		lockPoint := tx.ChangePoint.Query().
			Where(cp.ID(changePointID)).
			WithDeploymentDetails().
			WithInvolvement(func(query *ent.ChangePointInvolvementQuery) {
				query.Where(cpi.Role(projections.RoleChangedSubject)).
					WithSubjectAlias(func(query *ent.KnowledgeSubjectAliasQuery) {
						query.WithEntity()
					})
			}).
			ForUpdate()
		point, lockErr := lockPoint.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return nil, nil
			}
			return nil, fmt.Errorf("lock change point: %w", lockErr)
		}
		details := point.Edges.DeploymentDetails
		if point.Kind != projections.KindDeployment || details == nil {
			return nil, nil
		}
		occurredAt := details.StartedAt
		if occurredAt == nil {
			occurredAt = details.FinishedAt
		}
		if occurredAt == nil {
			return nil, nil
		}
		services := s.changedServices(point)
		if len(services) == 0 {
			return nil, nil
		}

		// Locks are taken change point, situations, then the entry: a merge and a recorded action lock situations
		// before entries, and a responder marking the entry as a fix locks its row, so a replay never overwrites
		// that intent.
		matching, matchErr := s.deploymentSituations(ctx, point, services, *occurredAt)
		if matchErr != nil {
			return nil, matchErr
		}
		queryExisting := tx.SystemAnalysisEntry.Query().
			Where(sae.ChangePointID(point.ID)).
			ForUpdate()
		existing, existingErr := queryExisting.Only(ctx)
		if existingErr != nil {
			if !ent.IsNotFound(existingErr) {
				return nil, fmt.Errorf("query deployment action: %w", existingErr)
			}
		}
		if existing == nil && len(matching) == 0 {
			return nil, nil
		}

		kind, intent := sae.ActionKindDeploy, sae.RemedialIntentNone
		if details.RevertsChangePointID != nil {
			kind, intent = sae.ActionKindRollback, sae.RemedialIntentRevert
		}
		if existing != nil && *existing.RemedialIntent == sae.RemedialIntentHumanStated {
			intent = sae.RemedialIntentHumanStated
		}
		params := rez.SetSystemAnalysisEntryParams{
			Kind:       sae.KindAction,
			Title:      s.deploymentActionTitle(kind, services, details),
			OccurredAt: occurredAt,
			Action: &rez.SystemAnalysisActionDetails{
				Kind:           kind,
				Origin:         sae.ActionOriginObserved,
				RemedialIntent: intent,
				ChangePointID:  &point.ID,
			},
		}
		entryID := uuid.Nil
		if existing != nil {
			entryID = existing.ID
		} else {
			analysisID, analysisErr := s.situationAnalysis(ctx, matching[0].ID)
			if analysisErr != nil {
				return nil, analysisErr
			}
			params.AnalysisID = analysisID
			for serviceID := range services {
				params.SetSubjects = append(params.SetSubjects, rez.SetSystemAnalysisEntrySubjectParams{
					Role:              actionSubjectRole,
					KnowledgeEntityID: &serviceID,
				})
			}
		}
		saved, saveErr := s.analyses.SetSystemAnalysisEntry(ctx, entryID, params)
		if saveErr != nil {
			return nil, fmt.Errorf("save deployment action: %w", saveErr)
		}
		return s.actionSituations(ctx, saved.ID)
	})
	if captureErr != nil {
		return captureErr
	}
	return s.actionsChanged(ctx, affected...)
}

// deploymentSituations are the situations the deployment, started at occurredAt, is an action of, oldest first,
// locked: it started while the situation was open, however late it was delivered, it changed a service of the
// situation's scope where the situation observed it, and it is not the watched deployment of one of the
// situation's findings. A merged situation's actions are its target's.
func (s *SituationService) deploymentSituations(ctx context.Context, point *ent.ChangePoint, services map[uuid.UUID]*ent.KnowledgeEntity, occurredAt time.Time) ([]*ent.Situation, error) {
	serviceIDs := make([]uuid.UUID, 0, len(services))
	for id := range services {
		serviceIDs = append(serviceIDs, id)
	}
	// A merge locks its situations and moves the source's observations. Candidates read before a merge commits
	// are locked, so the merge either waits for this capture, whose action the target then lists as its
	// source's, or committed first and shows here as a merged candidate; then the candidates are read and locked
	// again, finding the target with its moved observations.
	var locked map[uuid.UUID]*ent.Situation
	var candidateIDs []uuid.UUID
	for {
		queryCandidates := s.db.Client(ctx).Situation.Query().
			Where(
				sit.MergedIntoIDIsNil(),
				sit.EnvironmentID(point.EnvironmentID),
				sit.OpenedAtLTE(occurredAt),
				sit.Or(sit.ClosedAtIsNil(), sit.ClosedAtGT(occurredAt)),
				sit.HasObservationsWith(s.ObservesEntities(serviceIDs...)),
				sit.Not(sit.HasObservationsWith(sitobs.HasWatchFindingWith(wfd.HasWatchWith(wch.ChangePointID(point.ID))))),
			)
		ids, queryErr := queryCandidates.IDs(ctx)
		if queryErr != nil {
			return nil, fmt.Errorf("query situations of the deployment: %w", queryErr)
		}
		if len(ids) == 0 {
			return nil, nil
		}
		next, lockErr := s.lockSituations(ctx, ids...)
		if lockErr != nil {
			return nil, lockErr
		}
		merged := false
		for _, situation := range next {
			if situation.MergedIntoID != nil {
				merged = true
			}
		}
		locked, candidateIDs = next, ids
		if !merged {
			break
		}
	}

	candidates := make([]*ent.Situation, 0, len(candidateIDs))
	for _, id := range candidateIDs {
		situation := locked[id]
		if situation.OpenedAt.After(occurredAt) || (situation.ClosedAt != nil && !situation.ClosedAt.After(occurredAt)) {
			continue
		}
		candidates = append(candidates, situation)
	}
	slices.SortFunc(candidates, func(a, b *ent.Situation) int {
		if byOpened := a.OpenedAt.Compare(b.OpenedAt); byOpened != 0 {
			return byOpened
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	reaches := newSituationReaches(s.db, s)
	var matching []*ent.Situation
	for _, candidate := range candidates {
		reach, reachErr := reaches.get(ctx, candidate)
		if reachErr != nil {
			return nil, reachErr
		}
		for _, serviceID := range serviceIDs {
			if reach.touches(serviceID, point.EnvironmentID, point.EnvironmentSegmentID) {
				matching = append(matching, candidate)
				break
			}
		}
	}
	return matching, nil
}

func (s *SituationService) deploymentActionTitle(kind sae.ActionKind, services map[uuid.UUID]*ent.KnowledgeEntity, details *ent.DeploymentChangeDetails) string {
	names := make([]string, 0, len(services))
	for _, entity := range services {
		if entity != nil && entity.State.DisplayName != "" {
			names = append(names, entity.State.DisplayName)
		}
	}
	slices.Sort(names)
	subject := "the service"
	if len(names) > 0 {
		subject = strings.Join(names, ", ")
	}
	verb := "Deployed"
	if kind == sae.ActionKindRollback {
		verb = "Rolled back"
	}
	title := verb + " " + subject
	if details.VersionLabel != nil && *details.VersionLabel != "" {
		title += " to " + *details.VersionLabel
	} else if details.RevisionSha != nil && len(*details.RevisionSha) >= 7 {
		title += " to " + (*details.RevisionSha)[:7]
	}
	return title
}

// actionSituations are the situations whose analysis owns or links the action entry.
func (s *SituationService) actionSituations(ctx context.Context, entryID uuid.UUID) ([]uuid.UUID, error) {
	querySituations := s.db.Client(ctx).Situation.Query().
		Where(s.hasAction(entryID))
	ids, queryErr := querySituations.IDs(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query situations of action: %w", queryErr)
	}
	return ids, nil
}

// actionsChanged follows a change to the situations' actions: the briefs of the incidents they are linked to,
// which list the actions, are announced as updated.
func (s *SituationService) actionsChanged(ctx context.Context, situationIDs ...uuid.UUID) error {
	if len(situationIDs) == 0 {
		return nil
	}
	queryIncidents := s.db.Client(ctx).Incident.Query().
		Where(inc.HasSituationsWith(sit.IDIn(situationIDs...))).
		Order(inc.ByID())
	incidentIDs, queryErr := queryIncidents.IDs(ctx)
	if queryErr != nil {
		return fmt.Errorf("query incidents of situations: %w", queryErr)
	}
	for _, incidentID := range incidentIDs {
		if publishErr := s.msgs.Publish(ctx, rez.EventOnIncidentUpdated{IncidentId: incidentID}); publishErr != nil {
			return fmt.Errorf("publish incident update: %w", publishErr)
		}
	}
	return nil
}

// recordedAction is an action a responder took, validated, as a situation or an incident records it.
type recordedAction struct {
	params    rez.RecordSituationActionParams
	title     string
	reference *string
	authorID  uuid.UUID
}

// newRecordedAction validates the action, recorded by the current user.
func newRecordedAction(ctx context.Context, params rez.RecordSituationActionParams) (*recordedAction, error) {
	title := strings.TrimSpace(params.Title)
	if title == "" {
		return nil, fmt.Errorf("%w: an action needs a title", errs.ErrInvalidInput)
	}
	if params.OccurredAt.IsZero() {
		return nil, fmt.Errorf("%w: an action needs the time it was taken", errs.ErrInvalidInput)
	}
	if kindErr := sae.ActionKindValidator(params.Kind); kindErr != nil {
		return nil, fmt.Errorf("%w: unknown action kind %q", errs.ErrInvalidInput, params.Kind)
	}
	userID, hasUser := execution.GetContext(ctx).UserID()
	if !hasUser {
		return nil, fmt.Errorf("%w: a responder records an action", errs.ErrForbidden)
	}
	action := &recordedAction{params: params, title: title, authorID: userID}
	if params.Reference != nil && strings.TrimSpace(*params.Reference) != "" {
		trimmed := strings.TrimSpace(*params.Reference)
		action.reference = &trimmed
	}
	return action, nil
}

// retried returns the entry the analysis recorded first for the action's reference, or nil.
func (a *recordedAction) retried(ctx context.Context, client *ent.Client, analysisID uuid.UUID) (*ent.SystemAnalysisEntry, error) {
	if a.reference == nil {
		return nil, nil
	}
	queryRetry := client.SystemAnalysisEntry.Query().
		Where(sae.AnalysisID(analysisID), sae.Reference(*a.reference))
	retried, retryErr := queryRetry.Only(ctx)
	if retryErr != nil {
		if ent.IsNotFound(retryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query recorded action: %w", retryErr)
	}
	return retried, nil
}

// entry is the action's entry in the analysis.
func (a *recordedAction) entry(analysisID uuid.UUID) rez.SetSystemAnalysisEntryParams {
	intent := sae.RemedialIntentNone
	if a.params.Remedial {
		intent = sae.RemedialIntentHumanStated
	}
	occurredAt := a.params.OccurredAt
	entry := rez.SetSystemAnalysisEntryParams{
		AnalysisID: analysisID,
		Reference:  a.reference,
		AuthorID:   &a.authorID,
		Kind:       sae.KindAction,
		Title:      a.title,
		Body:       strings.TrimSpace(a.params.Body),
		OccurredAt: &occurredAt,
		Action: &rez.SystemAnalysisActionDetails{
			Kind:           a.params.Kind,
			Origin:         sae.ActionOriginHuman,
			RemedialIntent: intent,
		},
	}
	for _, entityID := range mapset.NewSet(a.params.SubjectEntityIDs...).ToSlice() {
		entry.SetSubjects = append(entry.SetSubjects, rez.SetSystemAnalysisEntrySubjectParams{
			Role:              actionSubjectRole,
			KnowledgeEntityID: &entityID,
		})
	}
	return entry
}

func (s *SituationService) RecordSituationAction(ctx context.Context, situationID uuid.UUID, params rez.RecordSituationActionParams) (*ent.SystemAnalysisEntry, error) {
	action, actionErr := newRecordedAction(ctx, params)
	if actionErr != nil {
		return nil, actionErr
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.SystemAnalysisEntry, error) {
		situation, situationErr := s.openForActions(ctx, situationID)
		if situationErr != nil {
			return nil, situationErr
		}
		analysisID, analysisErr := s.situationAnalysis(ctx, situation.ID)
		if analysisErr != nil {
			return nil, analysisErr
		}
		retried, retryErr := action.retried(ctx, tx, analysisID)
		if retryErr != nil || retried != nil {
			return retried, retryErr
		}
		saved, saveErr := s.analyses.SetSystemAnalysisEntry(ctx, uuid.Nil, action.entry(analysisID))
		if saveErr != nil {
			return nil, fmt.Errorf("record situation action: %w", saveErr)
		}
		if changedErr := s.actionsChanged(ctx, situation.ID); changedErr != nil {
			return nil, changedErr
		}
		return saved, nil
	})
}

// openForActions is the situation, which takes actions unless it was merged into another.
func (s *SituationService) openForActions(ctx context.Context, situationID uuid.UUID) (*ent.Situation, error) {
	// Locked, so a merge waits for the action, which the target then lists, or committed first and the action is
	// refused.
	locked, lockErr := s.lockSituations(ctx, situationID)
	if lockErr != nil {
		return nil, lockErr
	}
	situation := locked[situationID]
	if situation.MergedIntoID != nil {
		return nil, fmt.Errorf("%w: a merged situation's actions belong to the situation it was merged into", errs.ErrConflict)
	}
	return situation, nil
}

func (s *SituationService) MarkSituationActionRemedial(ctx context.Context, situationID, entryID uuid.UUID) (*ent.SystemAnalysisEntry, error) {
	if _, hasUser := execution.GetContext(ctx).UserID(); !hasUser {
		return nil, fmt.Errorf("%w: a responder states an action was a fix", errs.ErrForbidden)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.SystemAnalysisEntry, error) {
		if _, situationErr := s.openForActions(ctx, situationID); situationErr != nil {
			return nil, situationErr
		}
		// Two people stating the same action was a fix would both find no intent and announce the change twice.
		// The entry's row lock serializes them; it is taken after the situation's (openForActions).
		queryEntry := tx.SystemAnalysisEntry.Query().
			Where(sae.ID(entryID), sae.ActionKindNotNil()).
			ForUpdate()
		entry, entryErr := queryEntry.Only(ctx)
		if entryErr != nil {
			if ent.IsNotFound(entryErr) {
				return nil, fmt.Errorf("%w: action not found", errs.ErrNotFound)
			}
			return nil, fmt.Errorf("query action: %w", entryErr)
		}
		applies, appliesErr := tx.Situation.Query().
			Where(sit.ID(situationID), s.hasAction(entryID)).
			Exist(ctx)
		if appliesErr != nil {
			return nil, fmt.Errorf("query situation of action: %w", appliesErr)
		}
		if !applies {
			return nil, fmt.Errorf("%w: action not found", errs.ErrNotFound)
		}
		if *entry.RemedialIntent == sae.RemedialIntentNone {
			markRemedial := tx.SystemAnalysisEntry.UpdateOne(entry).
				SetRemedialIntent(sae.RemedialIntentHumanStated)
			if markErr := markRemedial.Exec(ctx); markErr != nil {
				return nil, fmt.Errorf("mark action remedial: %w", markErr)
			}
			applying, applyingErr := s.actionSituations(ctx, entryID)
			if applyingErr != nil {
				return nil, applyingErr
			}
			if changedErr := s.actionsChanged(ctx, applying...); changedErr != nil {
				return nil, changedErr
			}
		}
		return s.analyses.LookupSystemAnalysisEntry(ctx, sae.ID(entryID))
	})
}

// hasAction matches the situations whose analysis owns the action entry, and those it was merged into.
func (s *SituationService) hasAction(entryID uuid.UUID) predicate.Situation {
	ownsAction := sit.HasSystemAnalysisWith(sa.HasEntriesWith(sae.ID(entryID)))
	return sit.Or(ownsAction, sit.HasMergedSourcesWith(ownsAction))
}

// ListSituationActions lists the action entries of the situation's analysis and of the analyses of the situations
// merged into it, by occurrence, with their subjects and authors.
func (s *SituationService) ListSituationActions(ctx context.Context, situationID uuid.UUID) ([]*ent.SystemAnalysisEntry, error) {
	if _, getErr := s.db.Client(ctx).Situation.Get(ctx, situationID); getErr != nil {
		return nil, getErr
	}
	querySituations := s.db.Client(ctx).Situation.Query().
		Where(sit.Or(sit.ID(situationID), sit.MergedIntoID(situationID)), sit.SystemAnalysisIDNotNil()).
		Select(sit.FieldSystemAnalysisID)
	situations, situationsErr := querySituations.All(ctx)
	if situationsErr != nil {
		return nil, fmt.Errorf("query situation analyses: %w", situationsErr)
	}
	analysisIDs := make([]uuid.UUID, len(situations))
	for index, situation := range situations {
		analysisIDs[index] = *situation.SystemAnalysisID
	}
	queryActions := s.db.Client(ctx).SystemAnalysisEntry.Query().
		Where(sae.KindEQ(sae.KindAction), sae.AnalysisIDIn(analysisIDs...)).
		WithAuthor().
		WithSubjects(func(query *ent.SystemAnalysisEntrySubjectQuery) {
			query.WithKnowledgeEntity()
		}).
		Order(sae.ByOccurredAt(), sae.ByID())
	actions, actionsErr := queryActions.All(ctx)
	if actionsErr != nil {
		return nil, fmt.Errorf("query situation actions: %w", actionsErr)
	}
	return actions, nil
}
