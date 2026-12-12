package db

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	cpi "github.com/rezible/rezible/ent/changepointinvolvement"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	"github.com/rezible/rezible/ent/environment"
	envsegment "github.com/rezible/rezible/ent/environmentsegment"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	ne "github.com/rezible/rezible/ent/normalizedevent"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
)

const (
	// deploymentRolloutLockNamespace serializes the recording of one rollout's phases.
	deploymentRolloutLockNamespace = "deployment_rollout"
	// deploymentHistoryLockNamespace serializes changes to one service's deployment history in one environment
	// and segment.
	deploymentHistoryLockNamespace = "deployment_history"
)

func (s *ChangePointService) RecordDeployment(ctx context.Context, params rez.RecordDeploymentParams) error {
	event := params.Event
	if event.Kind != projections.KindDeployment {
		return fmt.Errorf("%w: %q is not a deployment", errs.ErrInvalidInput, event.Kind)
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// Two phases of one rollout recorded concurrently would each compute the rollout without the other, and
		// both could create its change point. No row represents the rollout until it is created, so an advisory
		// lock on its identity serializes them: whichever runs second reads and computes the rollout from both.
		// It is taken before the identity locks evidence ingestion takes, and the history locks.
		identity := event.Provider + "\x1f" + event.ProviderNamespace + "\x1f" + event.ProviderResourceRef
		if lockErr := s.db.AcquireTxLocks(ctx, deploymentRolloutLockNamespace, identity); lockErr != nil {
			return fmt.Errorf("lock deployment rollout: %w", lockErr)
		}
		queryPoint := tx.ChangePoint.Query().
			Where(
				cp.Kind(event.Kind),
				cp.Provider(event.Provider),
				cp.ProviderNamespace(event.ProviderNamespace),
				cp.ProviderResourceRef(event.ProviderResourceRef),
			).
			WithDeploymentDetails().
			WithInvolvement(func(q *ent.ChangePointInvolvementQuery) {
				q.WithSubjectAlias()
			})
		point, queryErr := queryPoint.Only(ctx)
		if queryErr != nil {
			if !ent.IsNotFound(queryErr) {
				return fmt.Errorf("load deployment: %w", queryErr)
			}
		}

		received, receivedErr := s.receivedDeploymentPhases(ctx, event)
		if receivedErr != nil {
			return receivedErr
		}
		current := received[event.ID]
		if point == nil && (current == nil || current.Attributes.EnvironmentScope.Resolved.WatchMode != environment.WatchModeWatched) {
			// A phase received while its environment is not watched only merges into a recorded rollout; alone
			// it records nothing, not even graph evidence.
			return nil
		}
		phases, phasesErr := s.deploymentPhases(ctx, received, params.IngestEvidence)
		if phasesErr != nil {
			return phasesErr
		}
		rollout := projections.NewDeploymentRollout(phases.phases)
		if rollout.SubjectEventID == nil {
			// Only phases that report only their status: nothing names what was deployed.
			return nil
		}
		subject := phases.subjects[*rollout.SubjectEventID]
		if subject.Edges.SubjectAlias.EntityID == nil {
			return nil
		}
		next := deploymentState{
			pointID:  uuid.Nil,
			history:  deploymentHistory{serviceID: *subject.Edges.SubjectAlias.EntityID, repositoryID: rollout.RepositoryEntityID},
			position: deploymentPosition{occurredAt: rollout.OccurredAt},
			sha:      rollout.RevisionSha,
		}
		var previous *deploymentState
		if point == nil {
			// The watched phase creating the rollout pins its place.
			pinned := current.Attributes.EnvironmentScope.Resolved
			next.history.environmentID, next.history.segmentID = pinned.EnvironmentID, pinned.EnvironmentSegmentID
		} else {
			next.pointID, next.position.id = point.ID, point.ID
			next.history.environmentID, next.history.segmentID = point.EnvironmentID, point.EnvironmentSegmentID
			previous = s.recordedDeploymentState(point)
		}

		// Recording the rollout can change which deployments of its histories revert another, and the
		// reconciliation writes their details. Locking each history it touches, before writing, serializes it
		// with the recording of every other rollout of that history.
		lockKeys := []string{next.history.lockKey()}
		if previous != nil {
			lockKeys = append(lockKeys, previous.history.lockKey())
		}
		if lockErr := s.db.AcquireTxLocks(ctx, deploymentHistoryLockNamespace, lockKeys...); lockErr != nil {
			return fmt.Errorf("lock deployment history: %w", lockErr)
		}

		if point == nil {
			created, createErr := s.createDeployment(ctx, event, next.history, rollout)
			if createErr != nil {
				return createErr
			}
			point = created
			next.pointID, next.position.id = point.ID, point.ID
		} else if updateErr := s.updateDeployment(ctx, point, rollout); updateErr != nil {
			return updateErr
		}
		if involvementErr := s.saveChangedSubject(ctx, point, phases.evidence[*rollout.SubjectEventID]); involvementErr != nil {
			return involvementErr
		}
		details := point.Edges.DeploymentDetails
		if detailsErr := s.saveDeploymentDetails(ctx, point.ID, details, rollout); detailsErr != nil {
			return detailsErr
		}
		if publishErr := s.msgs.Publish(ctx, rez.EventOnDeploymentRecorded{ChangePointID: point.ID}); publishErr != nil {
			return fmt.Errorf("publish deployment recorded: %w", publishErr)
		}
		revertsChanged, reconcileErr := s.reconcileReverts(ctx, previous, next)
		if reconcileErr != nil {
			return reconcileErr
		}
		return s.scheduleAttribution(ctx, previous, next, revertsChanged)
	})
}

// scheduleAttribution attributes again the proposals of every deployment whose attribution the deployment's
// change from previous, nil when it was just created, to next can change: the deployment itself; in its histories
// before and after, the deployments following each of its positions up to and including the next succeeded one,
// whose previous succeeded deployment it was or is; and the deployments whose reverted deployment changed.
func (s *ChangePointService) scheduleAttribution(ctx context.Context, previous *deploymentState, next deploymentState, revertsChanged []uuid.UUID) error {
	scheduled := mapset.NewSet(next.pointID)
	scheduled.Append(revertsChanged...)
	states := []deploymentState{next}
	if previous != nil {
		states = append(states, *previous)
	}
	client := s.db.Client(ctx)
	for _, state := range states {
		later := []predicate.ChangePoint{state.position.later(), cp.IDNEQ(next.pointID)}
		queryNextSucceeded := client.ChangePoint.Query().
			Where(state.history.where()...).
			Where(later...).
			Where(cp.HasDeploymentDetailsWith(dcd.RolloutStatusEQ(dcd.RolloutStatusSucceeded))).
			Order(cp.ByOccurredAt(), cp.ByID())
		nextSucceeded, succeededErr := queryNextSucceeded.First(ctx)
		if succeededErr != nil {
			if !ent.IsNotFound(succeededErr) {
				return fmt.Errorf("query next succeeded deployment: %w", succeededErr)
			}
		}
		queryFollowing := client.ChangePoint.Query().
			Where(state.history.where()...).
			Where(later...)
		if nextSucceeded != nil {
			queryFollowing.Where(cp.Not(deploymentPosition{occurredAt: nextSucceeded.OccurredAt, id: nextSucceeded.ID}.later()))
		}
		following, followingErr := queryFollowing.IDs(ctx)
		if followingErr != nil {
			return fmt.Errorf("query following deployments: %w", followingErr)
		}
		scheduled.Append(following...)
	}
	ids := scheduled.ToSlice()
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		return bytes.Compare(a[:], b[:])
	})
	params := make([]river.InsertManyParams, len(ids))
	for index, id := range ids {
		params[index] = river.InsertManyParams{Args: jobs.AttributeDeploymentChanges{ChangePointID: id}}
	}
	if _, insertErr := s.jobs.InsertMany(ctx, params); insertErr != nil {
		return fmt.Errorf("schedule deployment attribution: %w", insertErr)
	}
	return nil
}

// receivedDeploymentPhases reads every received phase of the event's rollout that resolved to an environment, by
// event ID. It is the one read of the rollout's phases a recording ingests evidence for and computes from: a
// phase received after it is recorded by its own projection, which reads them all again.
func (s *ChangePointService) receivedDeploymentPhases(ctx context.Context, event *ent.NormalizedEvent) (map[uuid.UUID]*projections.DeploymentEvent, error) {
	queryEvents := s.db.Client(ctx).NormalizedEvent.Query().
		Where(
			ne.Provider(event.Provider),
			ne.ProviderNamespace(event.ProviderNamespace),
			ne.ProviderResourceRef(event.ProviderResourceRef),
			ne.Kind(event.Kind),
		)
	events, eventsErr := queryEvents.All(ctx)
	if eventsErr != nil {
		return nil, fmt.Errorf("query deployment phases: %w", eventsErr)
	}
	received := map[uuid.UUID]*projections.DeploymentEvent{}
	for _, phase := range projections.DeploymentPhaseEvents(events) {
		received[phase.Event.ID] = phase
	}
	return received, nil
}

// deploymentPhases are a rollout's recorded phases, and the involvement evidence of each, by event ID.
type deploymentPhases struct {
	phases []projections.DeploymentPhase
	// subjects is each phase's evidence of the deployed service.
	subjects map[uuid.UUID]*ent.KnowledgeEvidence
	// evidence is each phase's involvement evidence.
	evidence map[uuid.UUID][]*ent.KnowledgeEvidence
}

// deploymentPhases ingests the involvement evidence of each received phase, and loads what it resolved to. The
// ingestion key-share locks each phase's service and repository until the recording commits, so no entity merge
// moves them meanwhile.
func (s *ChangePointService) deploymentPhases(ctx context.Context, received map[uuid.UUID]*projections.DeploymentEvent, ingest func(context.Context, *ent.NormalizedEvent) error) (*deploymentPhases, error) {
	ids := slices.SortedFunc(maps.Keys(received), func(a, b uuid.UUID) int {
		return bytes.Compare(a[:], b[:])
	})
	for _, id := range ids {
		if ingestErr := ingest(ctx, received[id].Event); ingestErr != nil {
			return nil, fmt.Errorf("ingest deployment phase evidence: %w", ingestErr)
		}
	}
	queryEvidence := s.db.Client(ctx).KnowledgeEvidence.Query().
		Where(
			ke.EventIDIn(ids...),
			ke.AssertionIn(projections.AssertionDeploymentService, projections.AssertionDeploymentRepository),
		).
		WithSubjectAlias().
		Order(ke.ByID())
	evidence, evidenceErr := queryEvidence.All(ctx)
	if evidenceErr != nil {
		return nil, fmt.Errorf("query deployment phase evidence: %w", evidenceErr)
	}
	result := &deploymentPhases{
		subjects: map[uuid.UUID]*ent.KnowledgeEvidence{},
		evidence: map[uuid.UUID][]*ent.KnowledgeEvidence{},
	}
	repositories := map[uuid.UUID]*uuid.UUID{}
	for _, item := range evidence {
		switch item.Assertion {
		case projections.AssertionDeploymentService:
			if _, found := result.subjects[item.EventID]; !found {
				result.subjects[item.EventID] = item
			}
			result.evidence[item.EventID] = append(result.evidence[item.EventID], item)
		case projections.AssertionDeploymentRepository:
			if _, found := repositories[item.EventID]; !found {
				repositories[item.EventID] = item.Edges.SubjectAlias.EntityID
			}
		}
	}
	for _, id := range ids {
		_, hasSubject := result.subjects[id]
		result.phases = append(result.phases, projections.DeploymentPhase{
			Event:              received[id],
			HasSubject:         hasSubject,
			RepositoryEntityID: repositories[id],
		})
	}
	return result, nil
}

// createDeployment creates the rollout's change point, pinned to the history's environment and segment.
func (s *ChangePointService) createDeployment(ctx context.Context, event *ent.NormalizedEvent, history deploymentHistory, rollout projections.DeploymentRollout) (*ent.ChangePoint, error) {
	client := s.db.Client(ctx)
	if history.segmentID != nil {
		// A fact's segment is in the fact's environment, checked as the change point is inserted. Segments
		// never move, so the check holds once made.
		querySegment := client.EnvironmentSegment.Query().
			Where(envsegment.ID(*history.segmentID), envsegment.EnvironmentID(history.environmentID))
		inEnvironment, segmentErr := querySegment.Exist(ctx)
		if segmentErr != nil {
			return nil, fmt.Errorf("query deployment segment: %w", segmentErr)
		}
		if !inEnvironment {
			return nil, fmt.Errorf("%w: the deployment's segment is not in its environment", errs.ErrInvalidInput)
		}
	}
	createPoint := client.ChangePoint.Create().
		SetKind(event.Kind).
		SetProvider(event.Provider).
		SetProviderNamespace(event.ProviderNamespace).
		SetProviderResourceRef(event.ProviderResourceRef).
		SetOccurredAt(rollout.OccurredAt).
		SetLatestEventID(rollout.LatestEventID).
		SetFirstObservedAt(rollout.FirstObservedAt).
		SetNillableEffectiveAt(rollout.EffectiveAt).
		SetNillableExternalURL(s.optionalString(rollout.URL)).
		SetEnvironmentID(history.environmentID).
		SetNillableEnvironmentSegmentID(history.segmentID)
	created, createErr := createPoint.Save(ctx)
	if createErr != nil {
		return nil, fmt.Errorf("create deployment: %w", createErr)
	}
	return created, nil
}

// updateDeployment updates the change point to the rollout, when it changed.
func (s *ChangePointService) updateDeployment(ctx context.Context, point *ent.ChangePoint, rollout projections.DeploymentRollout) error {
	unchanged := point.LatestEventID == rollout.LatestEventID &&
		point.OccurredAt.Equal(rollout.OccurredAt) &&
		point.FirstObservedAt.Equal(rollout.FirstObservedAt) &&
		s.equalTimes(point.EffectiveAt, rollout.EffectiveAt) &&
		s.equalStrings(point.ExternalURL, s.optionalString(rollout.URL))
	if unchanged {
		return nil
	}
	updatePoint := s.db.Client(ctx).ChangePoint.UpdateOneID(point.ID).
		SetOccurredAt(rollout.OccurredAt).
		SetLatestEventID(rollout.LatestEventID).
		SetFirstObservedAt(rollout.FirstObservedAt)
	if rollout.EffectiveAt != nil {
		updatePoint.SetEffectiveAt(*rollout.EffectiveAt)
	} else {
		updatePoint.ClearEffectiveAt()
	}
	if rollout.URL != "" {
		updatePoint.SetExternalURL(rollout.URL)
	} else {
		updatePoint.ClearExternalURL()
	}
	if updateErr := updatePoint.Exec(ctx); updateErr != nil {
		return fmt.Errorf("update deployment: %w", updateErr)
	}
	point.OccurredAt = rollout.OccurredAt
	return nil
}

// saveChangedSubject replaces the change point's involvement with the evidence, in the changed subject role,
// unless it already copies that evidence.
func (s *ChangePointService) saveChangedSubject(ctx context.Context, point *ent.ChangePoint, evidence []*ent.KnowledgeEvidence) error {
	current := mapset.NewSet[uuid.UUID]()
	for _, involvement := range point.Edges.Involvement {
		current.Add(involvement.EvidenceID)
	}
	desired := mapset.NewSet[uuid.UUID]()
	for _, item := range evidence {
		desired.Add(item.ID)
	}
	if current.Equal(desired) {
		return nil
	}
	client := s.db.Client(ctx)
	deleteInvolvement := client.ChangePointInvolvement.Delete().Where(cpi.ChangePointID(point.ID))
	if _, deleteErr := deleteInvolvement.Exec(ctx); deleteErr != nil {
		return fmt.Errorf("delete deployment involvement: %w", deleteErr)
	}
	return client.ChangePointInvolvement.MapCreateBulk(evidence, func(create *ent.ChangePointInvolvementCreate, index int) {
		create.SetChangePointID(point.ID).
			SetRole(projections.RoleChangedSubject).
			SetSubjectAliasID(evidence[index].SubjectAliasID).
			SetEvidenceID(evidence[index].ID)
	}).Exec(ctx)
}

// saveDeploymentDetails creates or updates the deployment's details to the rollout, when they changed. The
// reverted deployment is reconciled separately.
func (s *ChangePointService) saveDeploymentDetails(ctx context.Context, pointID uuid.UUID, details *ent.DeploymentChangeDetails, rollout projections.DeploymentRollout) error {
	client := s.db.Client(ctx)
	revisionSha, versionLabel := s.optionalString(rollout.RevisionSha), s.optionalString(rollout.VersionLabel)
	if details == nil {
		createDetails := client.DeploymentChangeDetails.Create().
			SetChangePointID(pointID).
			SetNillableStartedAt(rollout.StartedAt).
			SetStartedAtFromReceipt(rollout.StartedAtFromReceipt).
			SetNillableFinishedAt(rollout.FinishedAt).
			SetRolloutStatus(dcd.RolloutStatus(rollout.Status)).
			SetNillableRevisionSha(revisionSha).
			SetNillableVersionLabel(versionLabel).
			SetNillableRepoEntityID(rollout.RepositoryEntityID)
		if createErr := createDetails.Exec(ctx); createErr != nil {
			return fmt.Errorf("create deployment details: %w", createErr)
		}
		return nil
	}
	unchanged := s.equalTimes(details.StartedAt, rollout.StartedAt) &&
		details.StartedAtFromReceipt == rollout.StartedAtFromReceipt &&
		s.equalTimes(details.FinishedAt, rollout.FinishedAt) &&
		string(details.RolloutStatus) == rollout.Status &&
		s.equalStrings(details.RevisionSha, revisionSha) &&
		s.equalStrings(details.VersionLabel, versionLabel) &&
		s.equalIDs(details.RepoEntityID, rollout.RepositoryEntityID)
	if unchanged {
		return nil
	}
	updateDetails := client.DeploymentChangeDetails.UpdateOne(details).
		SetStartedAtFromReceipt(rollout.StartedAtFromReceipt).
		SetRolloutStatus(dcd.RolloutStatus(rollout.Status))
	if rollout.StartedAt != nil {
		updateDetails.SetStartedAt(*rollout.StartedAt)
	} else {
		updateDetails.ClearStartedAt()
	}
	if rollout.FinishedAt != nil {
		updateDetails.SetFinishedAt(*rollout.FinishedAt)
	} else {
		updateDetails.ClearFinishedAt()
	}
	if revisionSha != nil {
		updateDetails.SetRevisionSha(*revisionSha)
	} else {
		updateDetails.ClearRevisionSha()
	}
	if versionLabel != nil {
		updateDetails.SetVersionLabel(*versionLabel)
	} else {
		updateDetails.ClearVersionLabel()
	}
	if rollout.RepositoryEntityID != nil {
		updateDetails.SetRepoEntityID(*rollout.RepositoryEntityID)
	} else {
		updateDetails.ClearRepoEntityID()
	}
	if updateErr := updateDetails.Exec(ctx); updateErr != nil {
		return fmt.Errorf("update deployment details: %w", updateErr)
	}
	return nil
}

// deploymentHistory is the deployments of one service to one environment and segment, or no segment, from one
// repository, or none: what a deployment's predecessor and rollback are found in.
type deploymentHistory struct {
	environmentID uuid.UUID
	segmentID     *uuid.UUID
	serviceID     uuid.UUID
	repositoryID  *uuid.UUID
}

// lockKey is the key of the history's lock, which covers every repository of the service in its place.
func (h deploymentHistory) lockKey() string {
	segment := "none"
	if h.segmentID != nil {
		segment = h.segmentID.String()
	}
	return h.environmentID.String() + "\x1f" + segment + "\x1f" + h.serviceID.String()
}

// where selects the history's deployments.
func (h deploymentHistory) where() []predicate.ChangePoint {
	where := []predicate.ChangePoint{
		cp.Kind(projections.KindDeployment),
		cp.EnvironmentID(h.environmentID),
		cp.HasInvolvementWith(
			cpi.Role(projections.RoleChangedSubject),
			cpi.HasSubjectAliasWith(ksa.EntityID(h.serviceID)),
		),
	}
	if h.segmentID != nil {
		where = append(where, cp.EnvironmentSegmentID(*h.segmentID))
	} else {
		where = append(where, cp.EnvironmentSegmentIDIsNil())
	}
	if h.repositoryID != nil {
		where = append(where, cp.HasDeploymentDetailsWith(dcd.RepoEntityID(*h.repositoryID)))
	} else {
		where = append(where, cp.HasDeploymentDetailsWith(dcd.RepoEntityIDIsNil()))
	}
	return where
}

// deploymentPosition orders a history's deployments: by change point time, then change point ID.
type deploymentPosition struct {
	occurredAt time.Time
	id         uuid.UUID
}

// earlier selects deployments before the position.
func (p deploymentPosition) earlier() predicate.ChangePoint {
	return cp.Or(cp.OccurredAtLT(p.occurredAt), cp.And(cp.OccurredAt(p.occurredAt), cp.IDLT(p.id)))
}

// later selects deployments after the position.
func (p deploymentPosition) later() predicate.ChangePoint {
	return cp.Or(cp.OccurredAtGT(p.occurredAt), cp.And(cp.OccurredAt(p.occurredAt), cp.IDGT(p.id)))
}

// deploymentState is what of a deployment decides the rollbacks of its history: where it is, and its revision.
type deploymentState struct {
	pointID  uuid.UUID
	history  deploymentHistory
	position deploymentPosition
	sha      string
}

// recordedDeploymentState is the deployment's state as recorded, before the phase.
func (s *ChangePointService) recordedDeploymentState(point *ent.ChangePoint) *deploymentState {
	details := point.Edges.DeploymentDetails
	if details == nil {
		return nil
	}
	state := &deploymentState{
		pointID:  point.ID,
		position: deploymentPosition{occurredAt: point.OccurredAt, id: point.ID},
		history: deploymentHistory{
			environmentID: point.EnvironmentID,
			segmentID:     point.EnvironmentSegmentID,
			repositoryID:  details.RepoEntityID,
		},
	}
	if details.RevisionSha != nil {
		state.sha = *details.RevisionSha
	}
	for _, involvement := range point.Edges.Involvement {
		if involvement.Role == projections.RoleChangedSubject && involvement.Edges.SubjectAlias.EntityID != nil {
			state.history.serviceID = *involvement.Edges.SubjectAlias.EntityID
			return state
		}
	}
	return nil
}

// precedingDeploymentQuery queries the history's deployments before the position, latest first, only
// succeeded ones when succeeded is set.
func (s *ChangePointService) precedingDeploymentQuery(ctx context.Context, history deploymentHistory, position deploymentPosition, succeeded bool) *ent.ChangePointQuery {
	query := s.db.Client(ctx).ChangePoint.Query().
		Where(history.where()...).
		Where(position.earlier()).
		Order(cp.ByOccurredAt(sql.OrderDesc()), cp.ByID(sql.OrderDesc()))
	if succeeded {
		query.Where(cp.HasDeploymentDetailsWith(dcd.RolloutStatusEQ(dcd.RolloutStatusSucceeded)))
	}
	return query
}

// precedingDeployment returns the history's last deployment before the position, with its details, only
// succeeded ones when succeeded is set; nil when there is none.
func (s *ChangePointService) precedingDeployment(ctx context.Context, history deploymentHistory, position deploymentPosition, succeeded bool) (*ent.ChangePoint, error) {
	query := s.precedingDeploymentQuery(ctx, history, position, succeeded).
		WithDeploymentDetails()
	preceding, queryErr := query.First(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query preceding deployment: %w", queryErr)
	}
	return preceding, nil
}

func (s *ChangePointService) ListEntityDeploymentIDs(ctx context.Context, entityID uuid.UUID) ([]uuid.UUID, error) {
	query := s.db.Client(ctx).ChangePoint.Query().
		Where(
			cp.Kind(projections.KindDeployment),
			cp.Or(
				cp.HasInvolvementWith(
					cpi.Role(projections.RoleChangedSubject),
					cpi.HasSubjectAliasWith(ksa.EntityID(entityID)),
				),
				cp.HasDeploymentDetailsWith(dcd.RepoEntityID(entityID)),
			),
		).
		Order(cp.ByID())
	ids, queryErr := query.IDs(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query entity deployments: %w", queryErr)
	}
	return ids, nil
}

func (s *ChangePointService) ReconcileMovedDeployments(ctx context.Context, pointIDs []uuid.UUID) error {
	if len(pointIDs) == 0 {
		return nil
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		queryPoints := tx.ChangePoint.Query().
			Where(cp.IDIn(pointIDs...)).
			WithDeploymentDetails().
			WithInvolvement(func(q *ent.ChangePointInvolvementQuery) {
				q.WithSubjectAlias()
			})
		points, pointsErr := queryPoints.All(ctx)
		if pointsErr != nil {
			return fmt.Errorf("load moved deployments: %w", pointsErr)
		}
		states := make([]deploymentState, 0, len(points))
		lockKeys := make([]string, 0, len(points))
		for _, point := range points {
			if state := s.recordedDeploymentState(point); state != nil {
				states = append(states, *state)
				lockKeys = append(lockKeys, state.history.lockKey())
			}
		}
		// The reconciliation writes the details of deployments in the histories the deployments are now in.
		// Locking those histories serializes it with the recording of every rollout entering or leaving them.
		if lockErr := s.db.AcquireTxLocks(ctx, deploymentHistoryLockNamespace, lockKeys...); lockErr != nil {
			return fmt.Errorf("lock deployment history: %w", lockErr)
		}
		// The histories the deployments moved out of are left with none of them, so only the histories they are
		// in now can change: each deployment is reconciled, and attributed again, as if just recorded there.
		for _, state := range states {
			revertsChanged, reconcileErr := s.reconcileReverts(ctx, nil, state)
			if reconcileErr != nil {
				return reconcileErr
			}
			if scheduleErr := s.scheduleAttribution(ctx, nil, state, revertsChanged); scheduleErr != nil {
				return scheduleErr
			}
		}
		return nil
	})
}

// reconcileReverts recomputes the reverted deployment of every deployment whose rollback the deployment's change
// from previous, nil when it was just created, to next can change: the deployment itself; in its histories
// before and after, the deployment following each of its positions, whose predecessor it was or is; and the later
// deployments of either of its revisions, for which it was or is an earlier success. It returns the deployments
// whose reverted deployment changed.
func (s *ChangePointService) reconcileReverts(ctx context.Context, previous *deploymentState, next deploymentState) ([]uuid.UUID, error) {
	affected := map[uuid.UUID]deploymentHistory{next.pointID: next.history}
	states := []deploymentState{next}
	if previous != nil {
		states = append(states, *previous)
	}
	shas := []string{}
	for _, state := range states {
		if state.sha != "" && !slices.Contains(shas, state.sha) {
			shas = append(shas, state.sha)
		}
	}
	client := s.db.Client(ctx)
	for _, state := range states {
		querySuccessor := client.ChangePoint.Query().
			Where(state.history.where()...).
			Where(state.position.later(), cp.IDNEQ(next.pointID)).
			Order(cp.ByOccurredAt(), cp.ByID())
		successor, successorErr := querySuccessor.FirstID(ctx)
		if successorErr != nil {
			if !ent.IsNotFound(successorErr) {
				return nil, fmt.Errorf("query following deployment: %w", successorErr)
			}
		}
		if successorErr == nil {
			affected[successor] = state.history
		}
		if len(shas) == 0 {
			continue
		}
		queryLater := client.ChangePoint.Query().
			Where(state.history.where()...).
			Where(
				state.position.later(),
				cp.IDNEQ(next.pointID),
				cp.HasDeploymentDetailsWith(dcd.RevisionShaIn(shas...)),
			)
		later, laterErr := queryLater.IDs(ctx)
		if laterErr != nil {
			return nil, fmt.Errorf("query later deployments of the revision: %w", laterErr)
		}
		for _, id := range later {
			affected[id] = state.history
		}
	}
	var changed []uuid.UUID
	for id, history := range affected {
		revertChanged, reconcileErr := s.reconcileRevert(ctx, id, history)
		if reconcileErr != nil {
			return nil, reconcileErr
		}
		if revertChanged {
			changed = append(changed, id)
		}
	}
	return changed, nil
}

// reconcileRevert sets the deployment's reverted deployment to the one its history shows it reverts
// (historyRevert), and reports whether that changed it. A reverted deployment attribution found by comparing
// revisions is cleared when the history shows none, and set again by the attribution scheduled for the change.
func (s *ChangePointService) reconcileRevert(ctx context.Context, pointID uuid.UUID, history deploymentHistory) (bool, error) {
	client := s.db.Client(ctx)
	point, queryErr := client.ChangePoint.Query().
		Where(cp.ID(pointID)).
		WithDeploymentDetails().
		Only(ctx)
	if queryErr != nil {
		return false, fmt.Errorf("load deployment: %w", queryErr)
	}
	details := point.Edges.DeploymentDetails
	if details == nil {
		return false, nil
	}
	reverts, revertErr := s.historyRevert(ctx, point, history)
	if revertErr != nil {
		return false, revertErr
	}
	if s.equalIDs(details.RevertsChangePointID, reverts) {
		return false, nil
	}
	updateReverts := client.DeploymentChangeDetails.UpdateOne(details)
	if reverts != nil {
		updateReverts.SetRevertsChangePointID(*reverts)
	} else {
		updateReverts.ClearRevertsChangePointID()
	}
	if updateErr := updateReverts.Exec(ctx); updateErr != nil {
		return false, fmt.Errorf("update reverted deployment: %w", updateErr)
	}
	return true, nil
}

// historyRevert is the deployment of its history the deployment, loaded with its details, superseded when it
// redeploys a revision that succeeded before that one; else nil.
func (s *ChangePointService) historyRevert(ctx context.Context, point *ent.ChangePoint, history deploymentHistory) (*uuid.UUID, error) {
	details := point.Edges.DeploymentDetails
	if details == nil || details.RevisionSha == nil {
		return nil, nil
	}
	position := deploymentPosition{occurredAt: point.OccurredAt, id: point.ID}
	preceding, precedingErr := s.precedingDeployment(ctx, history, position, false)
	if precedingErr != nil {
		return nil, precedingErr
	}
	// Redeploying the revision already running reverts nothing.
	if preceding == nil || s.equalStrings(preceding.Edges.DeploymentDetails.RevisionSha, details.RevisionSha) {
		return nil, nil
	}
	queryEarlier := s.db.Client(ctx).ChangePoint.Query().
		Where(history.where()...).
		Where(
			deploymentPosition{occurredAt: preceding.OccurredAt, id: preceding.ID}.earlier(),
			cp.HasDeploymentDetailsWith(
				dcd.RevisionSha(*details.RevisionSha),
				dcd.RolloutStatusEQ(dcd.RolloutStatusSucceeded),
			),
		)
	redeploys, earlierErr := queryEarlier.Exist(ctx)
	if earlierErr != nil {
		return nil, fmt.Errorf("query earlier deployment of the revision: %w", earlierErr)
	}
	if !redeploys {
		return nil, nil
	}
	return &preceding.ID, nil
}

func (s *ChangePointService) optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (s *ChangePointService) equalStrings(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func (s *ChangePointService) equalTimes(a, b *time.Time) bool {
	return (a == nil) == (b == nil) && (a == nil || a.Equal(*b))
}

func (s *ChangePointService) equalIDs(a, b *uuid.UUID) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}
