package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/changepoint"
	"github.com/rezible/rezible/ent/changeproposal"
	"github.com/rezible/rezible/ent/incident"
	"github.com/rezible/rezible/ent/incidentchange"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	"github.com/rezible/rezible/ent/incidentrole"
	ira "github.com/rezible/rezible/ent/incidentroleassignment"
	"github.com/rezible/rezible/ent/incidentseverity"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/retrospective"
	"github.com/rezible/rezible/ent/sequencecounter"
	"github.com/rezible/rezible/ent/situation"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/pkg/errs"
)

// IncidentDetailsService reads incidents and makes the writes that do not depend on incident management being
// on: details, situation links, archiving, the response channel and provider observations.
type IncidentDetailsService struct {
	db         rez.Database
	msgs       rez.MessageQueue
	situations rez.SituationService
	milestones *incidentMilestoneLifecycle
}

func NewIncidentDetailsService(db rez.Database, msgs rez.MessageQueue, situations rez.SituationService, retrospectives rez.RetrospectiveService) (*IncidentDetailsService, error) {
	svc := &IncidentDetailsService{
		db:         db,
		msgs:       msgs,
		situations: situations,
		milestones: &incidentMilestoneLifecycle{
			db:             db,
			msgs:           msgs,
			situations:     situations,
			retrospectives: retrospectives,
		},
	}
	return svc, nil
}

var (
	errIncidentNeedsSituation = errs.New(errs.CodeConflict, "An incident keeps at least one situation. Link another situation before unlinking this one.")
	// errExternalIncident rejects incident management writes to an incident observed from an external tool, whose
	// response changes only through its observations.
	errExternalIncident = errs.New(errs.CodeConflict, "This incident is managed by an external tool and can't be edited in Rezible.")
)

func (s *IncidentDetailsService) allQueryEdges(q *ent.IncidentQuery) {
	q.WithRetrospective(func(rq *ent.RetrospectiveQuery) {
		rq.Select(retrospective.FieldID)
	})
	q.WithSeverity()
	q.WithType()
	q.WithDeclaredBy()
	q.WithFieldSelections(func(foq *ent.IncidentFieldOptionQuery) {
		foq.WithIncidentField()
	})
	q.WithTagAssignments()
	q.WithRoleAssignments(func(raq *ent.IncidentRoleAssignmentQuery) {
		raq.WithRole().
			WithUser()
	})
	q.WithMilestones(func(mq *ent.IncidentMilestoneQuery) {
		mq.Order(im.ByTimestamp(sql.OrderAsc()), im.ByID(sql.OrderAsc()))
		mq.WithUser()
	})
	q.WithVideoConferences()
	q.WithSituations()
}

func (s *IncidentDetailsService) ListIncidents(ctx context.Context, params rez.ListIncidentsParams) (*ent.ListResult[ent.Incident], error) {
	query := s.db.Client(ctx).Incident.Query()
	if search := strings.TrimSpace(params.Search); search != "" {
		matches := []predicate.Incident{incident.TitleContainsFold(search), incident.SummaryContainsFold(search)}
		if number, isReference := ent.ParseIncidentReference(search); isReference {
			matches = append(matches, incident.Number(number))
		}
		query.Where(incident.Or(matches...))
	}
	if params.SeverityId != uuid.Nil {
		query.Where(incident.SeverityID(params.SeverityId))
	}
	if params.Resolved != nil {
		if *params.Resolved {
			query.Where(incident.ResponseStateEQ(incident.ResponseStateResolved))
		} else {
			query.Where(incident.ResponseStateNEQ(incident.ResponseStateResolved))
		}
	}
	if !params.OpenedAfter.IsZero() {
		query.Where(incident.OpenedAtGT(params.OpenedAfter))
	}
	if !params.OpenedBefore.IsZero() {
		query.Where(incident.OpenedAtLT(params.OpenedBefore))
	}

	if params.UserId != uuid.Nil {
		query.Where(incident.HasRoleAssignmentsWith(
			ira.HasRoleWith(incidentrole.ArchiveTimeIsNil()),
			ira.UserID(params.UserId),
		))
	}
	s.allQueryEdges(query)

	query.Order(
		incident.BySeverityField(incidentseverity.FieldRank, sql.OrderAsc()),
		incident.ByUpdatedAt(sql.OrderDesc()),
		incident.ByID(sql.OrderAsc()),
	)

	return ent.DoListQuery[ent.Incident, *ent.IncidentQuery](ctx, query, params.ListParams)
}

func (s *IncidentDetailsService) GetIncident(ctx context.Context, p predicate.Incident) (*ent.Incident, error) {
	query := s.db.Client(ctx).Incident.Query().Where(p)
	s.allQueryEdges(query)
	return query.Only(ctx)
}

func (s *IncidentDetailsService) UpdateIncident(ctx context.Context, id uuid.UUID, params rez.UpdateIncidentParams) (*ent.Incident, error) {
	var title *string
	if params.Title != nil {
		trimmed := strings.TrimSpace(*params.Title)
		if trimmed == "" {
			return nil, errIncidentNeedsTitle
		}
		title = &trimmed
	}
	txErr := s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// The incident row lock keeps the origin checked here for the update.
		lockIncident := tx.Incident.Query().
			Where(incident.ID(id)).
			ForUpdate()
		inc, lockErr := lockIncident.Only(ctx)
		if lockErr != nil {
			return fmt.Errorf("lock incident: %w", lockErr)
		}
		if inc.IsExternalResource() {
			return errExternalIncident
		}
		update := tx.Incident.UpdateOneID(id).
			SetNillableTitle(title).
			SetNillableSummary(params.Summary)
		if params.ClearSeverity {
			update.ClearSeverityID()
		} else if params.SeverityID != nil {
			update.SetSeverityID(*params.SeverityID)
		}
		if params.ClearType {
			update.ClearTypeID()
		} else if params.TypeID != nil {
			update.SetTypeID(*params.TypeID)
		}
		if params.FieldOptionIDs != nil {
			update.ClearFieldSelections().
				AddFieldSelectionIDs(*params.FieldOptionIDs...)
		}
		if params.TagIDs != nil {
			update.ClearTagAssignments().
				AddTagAssignmentIDs(*params.TagIDs...)
		}
		if updateErr := update.Exec(ctx); updateErr != nil {
			return fmt.Errorf("update incident: %w", updateErr)
		}
		return s.publishUpdated(ctx, id)
	})
	if txErr != nil {
		return nil, txErr
	}
	return s.GetIncident(ctx, incident.ID(id))
}

func (s *IncidentDetailsService) LinkSituation(ctx context.Context, incidentID uuid.UUID, situationID uuid.UUID) error {
	return s.syncLinks(ctx, incidentID, rez.IncidentSituationLinkChanges{Added: []uuid.UUID{situationID}})
}

func (s *IncidentDetailsService) UnlinkSituation(ctx context.Context, incidentID uuid.UUID, situationID uuid.UUID) error {
	return s.syncLinks(ctx, incidentID, rez.IncidentSituationLinkChanges{Removed: []uuid.UUID{situationID}})
}

// syncLinks applies the link changes. An incident managed in Rezible, without a provider reference, must keep a
// situation: the links are counted after the change, under the incident row lock that linking takes, and a merge
// moving a link removes and adds it in one transaction.
func (s *IncidentDetailsService) syncLinks(ctx context.Context, incidentID uuid.UUID, changes rez.IncidentSituationLinkChanges) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		if syncErr := s.situations.SyncIncidentLinks(ctx, incidentID, changes); syncErr != nil {
			return fmt.Errorf("sync incident situations: %w", syncErr)
		}
		if len(changes.Removed) > 0 {
			queryUnlinked := tx.Incident.Query().
				Where(incident.ID(incidentID), incident.ProviderIsNil(), incident.Not(incident.HasSituations()))
			unlinked, unlinkedErr := queryUnlinked.Exist(ctx)
			if unlinkedErr != nil {
				return fmt.Errorf("check incident situations: %w", unlinkedErr)
			}
			if unlinked {
				return errIncidentNeedsSituation
			}
		}
		return s.publishUpdated(ctx, incidentID)
	})
}

// Archive unlinks the incident's situations, so they re-evaluate, then soft-deletes it. An external incident
// can't be archived in Rezible. Edge predicates still
// match archived incidents, so the links cannot be left in place.
func (s *IncidentDetailsService) ArchiveIncident(ctx context.Context, id uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// The incident row lock, which linking also takes, keeps a concurrent link from being left in place.
		lockIncident := tx.Incident.Query().
			Where(incident.ID(id)).
			ForUpdate()
		inc, lockErr := lockIncident.Only(ctx)
		if lockErr != nil {
			return fmt.Errorf("lock incident: %w", lockErr)
		}
		if inc.IsExternalResource() {
			return errExternalIncident
		}
		queryLinked := tx.Situation.Query().
			Where(situation.HasIncidentsWith(incident.ID(id)))
		linkedIDs, queryErr := queryLinked.IDs(ctx)
		if queryErr != nil {
			return fmt.Errorf("query incident situations: %w", queryErr)
		}
		if syncErr := s.situations.SyncIncidentLinks(ctx, id, rez.IncidentSituationLinkChanges{Removed: linkedIDs}); syncErr != nil {
			return fmt.Errorf("unlink incident situations: %w", syncErr)
		}
		if archiveErr := tx.Incident.DeleteOneID(id).Exec(ctx); archiveErr != nil {
			return fmt.Errorf("archive incident: %w", archiveErr)
		}
		return nil
	})
}

// SetChatChannel records the incident's response channel and clears its details message, which can only belong
// to an earlier channel. It publishes nothing: the channel is recorded as soon as it exists, before its details
// message, and recording the details message publishes the update.
func (s *IncidentDetailsService) SetChatChannel(ctx context.Context, id uuid.UUID, channelID string) error {
	return s.db.Client(ctx).Incident.UpdateOneID(id).
		SetChatChannelID(channelID).
		ClearChatDetailsMessageID().
		Exec(ctx)
}

// SetChatDetailsMessage records the response channel's details message and publishes an incident update, whose
// channel sync edits the message with anything that changed since it was posted. The update is written to the
// outbox in the same transaction, so it cannot fail separately from recording the message.
func (s *IncidentDetailsService) SetChatDetailsMessage(ctx context.Context, id uuid.UUID, messageID string) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		update := tx.Incident.UpdateOneID(id).
			SetChatDetailsMessageID(messageID)
		if updateErr := update.Exec(ctx); updateErr != nil {
			return fmt.Errorf("set incident details message: %w", updateErr)
		}
		return s.publishUpdated(ctx, id)
	})
}

var (
	errObservedIncidentUntimed      = errs.New(errs.CodeInvalidInput, "The incident observation has no provider time.")
	errObservedResolutionBeforeOpen = errs.New(errs.CodeInvalidInput, "The incident can't be resolved before it opened.")
)

// observedIncidentLockNamespace serializes the observations of one provider incident, including its first
// import, when no incident row exists to lock.
const observedIncidentLockNamespace = "observed_incident"

// IsObservationFresh reports whether the observation would change its incident. An observation of an archived
// incident, one at or before the latest recorded observation, and a stale resolution or reopening change nothing.
// It serializes the incident's observations until the caller's transaction ends, so the answer holds for a
// RecordObservedIncident in the same transaction.
func (s *IncidentDetailsService) IsObservationFresh(ctx context.Context, params rez.RecordObservedIncidentParams) (bool, error) {
	observation, validErr := s.validObservation(params)
	if validErr != nil {
		return false, validErr
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (bool, error) {
		inc, before, lockErr := s.lockObservedIncident(ctx, tx, observation.ProviderResourceRef)
		if lockErr != nil || inc == nil {
			return inc == nil, lockErr
		}
		fresh, _ := s.observationChange(inc, before, observation)
		return fresh, nil
	})
}

// RecordObservedIncident creates or updates the incident observed through a provider, and returns its ID. An
// archived incident is left as it is. Observations apply in the provider's order: one that IsObservationFresh
// rejects changes nothing.
func (s *IncidentDetailsService) RecordObservedIncident(ctx context.Context, params rez.RecordObservedIncidentParams) (uuid.UUID, error) {
	observation, validErr := s.validObservation(params)
	if validErr != nil {
		return uuid.Nil, validErr
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (uuid.UUID, error) {
		inc, before, lockErr := s.lockObservedIncident(ctx, tx, observation.ProviderResourceRef)
		if lockErr != nil {
			return uuid.Nil, lockErr
		}
		if inc == nil {
			return s.importObservedIncident(ctx, tx, *observation)
		}
		fresh, change := s.observationChange(inc, before, observation)
		if !fresh {
			return inc.ID, nil
		}

		update := tx.Incident.UpdateOneID(inc.ID).
			SetTitle(observation.Title).
			SetSummary(observation.Summary).
			SetSeverityID(observation.SeverityID).
			SetTypeID(observation.TypeID).
			SetOpenedAt(observation.OpenedAt).
			SetProviderObservedAt(observation.ObservedAt)
		if updateErr := update.Exec(ctx); updateErr != nil {
			return uuid.Nil, fmt.Errorf("update observed incident: %w", updateErr)
		}
		if change == nil {
			return inc.ID, nil
		}
		change.IncidentID = inc.ID
		change.Source = *inc.Provider
		if _, addErr := s.milestones.addMilestone(ctx, tx, before, *change); addErr != nil {
			return uuid.Nil, fmt.Errorf("record observed incident milestone: %w", addErr)
		}
		return inc.ID, nil
	})
}

// validObservation returns the observation with its times at the database's microsecond precision, so they
// compare with the stored times as they will be stored.
func (s *IncidentDetailsService) validObservation(params rez.RecordObservedIncidentParams) (*rez.RecordObservedIncidentParams, error) {
	if params.ObservedAt.IsZero() {
		return nil, errObservedIncidentUntimed
	}
	params.OpenedAt = params.OpenedAt.Truncate(time.Microsecond)
	params.ObservedAt = params.ObservedAt.Truncate(time.Microsecond)
	if params.ResolvedAt != nil {
		params.ResolvedAt = new(params.ResolvedAt.Truncate(time.Microsecond))
		if params.ResolvedAt.Before(params.OpenedAt) {
			return nil, errObservedResolutionBeforeOpen
		}
	}
	return &params, nil
}

// lockObservedIncident returns the observed incident with its milestones, or nil before its first import. The
// advisory lock serializes the incident's observations, including concurrent first imports, which have no row to
// lock. The incident row lock, taken after it, also holds off milestone writes from incident management.
func (s *IncidentDetailsService) lockObservedIncident(ctx context.Context, tx *ent.Client, ref rez.ProviderResourceRef) (*ent.Incident, ent.IncidentMilestones, error) {
	refKey := strings.Join([]string{ref.Provider, ref.ProviderNamespace, ref.ResourceRef}, "\x1f")
	if lockErr := s.db.AcquireTxLocks(ctx, observedIncidentLockNamespace, refKey); lockErr != nil {
		return nil, nil, fmt.Errorf("lock incident observations: %w", lockErr)
	}
	queryExisting := tx.Incident.Query().
		Where(
			incident.Provider(ref.Provider),
			incident.ProviderNamespace(ref.ProviderNamespace),
			incident.ProviderResourceRef(ref.ResourceRef),
		).
		ForUpdate()
	inc, queryErr := queryExisting.Only(ent.IncludeArchived(ctx))
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("query observed incident: %w", queryErr)
	}
	if inc.ArchiveTime != nil {
		return inc, nil, nil
	}
	_, milestones, milestonesErr := s.milestones.lockIncidentMilestones(ctx, tx, inc.ID)
	if milestonesErr != nil {
		return nil, nil, milestonesErr
	}
	return inc, milestones, nil
}

// observationChange reports whether the observation changes the locked incident, and the milestone it adds. An
// archived incident and an observation at or before the latest recorded one are stale. A reported resolution
// adds one at the provider's resolution time, unless it is before the latest impact or mitigation, such as a
// reopening; one at that time keeps the incident resolved. A reported reopening of a resolved incident adds an
// impact at the observation's time, unless that is at or before the recorded resolution.
func (s *IncidentDetailsService) observationChange(inc *ent.Incident, before ent.IncidentMilestones, params *rez.RecordObservedIncidentParams) (bool, *rez.AddIncidentMilestoneParams) {
	if inc.ArchiveTime != nil {
		return false, nil
	}
	if inc.ProviderObservedAt != nil && !params.ObservedAt.After(*inc.ProviderObservedAt) {
		return false, nil
	}
	state, resolvedAt := s.milestones.responseState(before)
	recordedResolved := state == incident.ResponseStateResolved
	if params.ResolvedAt != nil && !recordedResolved {
		resolution := &ent.IncidentMilestone{Kind: im.KindResolution, Timestamp: *params.ResolvedAt}
		if resolvedState, _ := s.milestones.responseState(append(ent.IncidentMilestones{resolution}, before...)); resolvedState != incident.ResponseStateResolved {
			return false, nil
		}
		return true, &rez.AddIncidentMilestoneParams{Kind: im.KindResolution, Timestamp: *params.ResolvedAt}
	}
	if params.ResolvedAt == nil && recordedResolved {
		if !params.ObservedAt.After(*resolvedAt) {
			return false, nil
		}
		return true, &rez.AddIncidentMilestoneParams{Kind: im.KindImpact, Timestamp: params.ObservedAt}
	}
	return true, nil
}

// importObservedIncident creates an incident on its first observation. One already resolved is created resolved,
// with its resolution milestone. A new incident has no situations, and its resolution starts no retrospective.
func (s *IncidentDetailsService) importObservedIncident(ctx context.Context, tx *ent.Client, params rez.RecordObservedIncidentParams) (uuid.UUID, error) {
	ref := params.ProviderResourceRef
	number, numberErr := tx.SequenceCounter.Next(ctx, sequencecounter.KindIncident)
	if numberErr != nil {
		return uuid.Nil, fmt.Errorf("allocate incident number: %w", numberErr)
	}
	analysis, analysisErr := tx.SystemAnalysis.Create().Save(ctx)
	if analysisErr != nil {
		return uuid.Nil, fmt.Errorf("create incident analysis: %w", analysisErr)
	}
	create := tx.Incident.Create().
		SetNumber(number).
		SetSystemAnalysisID(analysis.ID).
		SetProvider(ref.Provider).
		SetProviderNamespace(ref.ProviderNamespace).
		SetProviderResourceRef(ref.ResourceRef).
		SetTitle(params.Title).
		SetSummary(params.Summary).
		SetSeverityID(params.SeverityID).
		SetTypeID(params.TypeID).
		SetOpenedAt(params.OpenedAt).
		SetProviderObservedAt(params.ObservedAt)
	if params.ResolvedAt != nil {
		create.SetResponseState(incident.ResponseStateResolved).
			SetResolvedAt(*params.ResolvedAt)
	}
	created, createErr := create.Save(ctx)
	if createErr != nil {
		return uuid.Nil, fmt.Errorf("create observed incident: %w", createErr)
	}
	if params.ResolvedAt != nil {
		createResolution := tx.IncidentMilestone.Create().
			SetIncidentID(created.ID).
			SetKind(im.KindResolution).
			SetTimestamp(*params.ResolvedAt).
			SetSource(ref.Provider)
		if resolutionErr := createResolution.Exec(ctx); resolutionErr != nil {
			return uuid.Nil, fmt.Errorf("create observed incident resolution: %w", resolutionErr)
		}
	}
	return created.ID, nil
}

func (s *IncidentDetailsService) ListIncidentActions(ctx context.Context, incidentID uuid.UUID) ([]*ent.SystemAnalysisEntry, error) {
	client := s.db.Client(ctx)
	inc, incidentErr := client.Incident.Get(ctx, incidentID)
	if incidentErr != nil {
		return nil, fmt.Errorf("get incident: %w", incidentErr)
	}
	// A linked situation lists the actions of the situations merged into it.
	linked := situation.HasIncidentsWith(incident.ID(incidentID))
	querySituations := client.Situation.Query().
		Where(situation.SystemAnalysisIDNotNil(), situation.Or(linked, situation.HasMergedIntoWith(linked))).
		Select(situation.FieldSystemAnalysisID)
	situations, situationsErr := querySituations.All(ctx)
	if situationsErr != nil {
		return nil, fmt.Errorf("query incident situations: %w", situationsErr)
	}
	analysisIDs := []uuid.UUID{inc.SystemAnalysisID}
	for _, listed := range situations {
		analysisIDs = append(analysisIDs, *listed.SystemAnalysisID)
	}
	queryActions := client.SystemAnalysisEntry.Query().
		Where(sae.KindEQ(sae.KindAction), sae.AnalysisIDIn(analysisIDs...)).
		WithAuthor().
		WithSubjects(func(query *ent.SystemAnalysisEntrySubjectQuery) {
			query.WithKnowledgeEntity()
		}).
		Order(sae.ByOccurredAt(), sae.ByID())
	actions, actionsErr := queryActions.All(ctx)
	if actionsErr != nil {
		return nil, fmt.Errorf("query incident actions: %w", actionsErr)
	}
	return actions, nil
}

func (s *IncidentDetailsService) ListIncidentChanges(ctx context.Context, incidentID uuid.UUID) ([]*ent.IncidentChange, error) {
	queryChanges := s.db.Client(ctx).IncidentChange.Query().
		Where(incidentchange.IncidentID(incidentID)).
		WithChangePoint(func(query *ent.ChangePointQuery) {
			withRuntimeChange(query)
		}).
		WithChangeProposal(func(query *ent.ChangeProposalQuery) {
			query.WithRepoEntity()
		}).
		Order(incidentchange.ByCreatedAt(), incidentchange.ByID())
	changes, queryErr := queryChanges.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query incident changes: %w", queryErr)
	}
	return changes, nil
}

func (s *IncidentDetailsService) SetIncidentChange(ctx context.Context, incidentID uuid.UUID, params rez.SetIncidentChangeParams) (*ent.IncidentChange, error) {
	if (params.ChangePointID == nil) == (params.ChangeProposalID == nil) {
		return nil, errs.New(errs.CodeInvalidInput, "Link either a runtime change or a proposed change.")
	}
	if roleErr := incidentchange.RoleValidator(params.Role); roleErr != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, roleErr)
	}
	note := strings.TrimSpace(params.Note)
	linkID, txErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (uuid.UUID, error) {
		// The incident row lock keeps one link per change when two people link it at once.
		lockIncident := tx.Incident.Query().
			Where(incident.ID(incidentID)).
			ForUpdate()
		if _, lockErr := lockIncident.Only(ctx); lockErr != nil {
			return uuid.Nil, fmt.Errorf("lock incident: %w", lockErr)
		}
		queryExisting := tx.IncidentChange.Query().
			Where(incidentchange.IncidentID(incidentID))
		if params.ChangePointID != nil {
			exists, existsErr := tx.ChangePoint.Query().Where(changepoint.ID(*params.ChangePointID)).Exist(ctx)
			if existsErr != nil {
				return uuid.Nil, fmt.Errorf("check runtime change: %w", existsErr)
			}
			if !exists {
				return uuid.Nil, errs.New(errs.CodeNotFound, "The runtime change does not exist.")
			}
			queryExisting.Where(incidentchange.ChangePointID(*params.ChangePointID))
		} else {
			exists, existsErr := tx.ChangeProposal.Query().Where(changeproposal.ID(*params.ChangeProposalID)).Exist(ctx)
			if existsErr != nil {
				return uuid.Nil, fmt.Errorf("check proposed change: %w", existsErr)
			}
			if !exists {
				return uuid.Nil, errs.New(errs.CodeNotFound, "The proposed change does not exist.")
			}
			queryExisting.Where(incidentchange.ChangeProposalID(*params.ChangeProposalID))
		}
		existing, existingErr := queryExisting.Only(ctx)
		if existingErr != nil {
			if !ent.IsNotFound(existingErr) {
				return uuid.Nil, fmt.Errorf("query incident change: %w", existingErr)
			}
		}
		linkID := uuid.Nil
		if existing != nil {
			linkID = existing.ID
			update := tx.IncidentChange.UpdateOne(existing).
				SetRole(params.Role).
				SetNote(note)
			if updateErr := update.Exec(ctx); updateErr != nil {
				return uuid.Nil, fmt.Errorf("update incident change: %w", updateErr)
			}
		} else {
			create := tx.IncidentChange.Create().
				SetIncidentID(incidentID).
				SetRole(params.Role).
				SetNillableChangePointID(params.ChangePointID).
				SetNillableChangeProposalID(params.ChangeProposalID).
				SetNote(note)
			created, createErr := create.Save(ctx)
			if createErr != nil {
				return uuid.Nil, fmt.Errorf("create incident change: %w", createErr)
			}
			linkID = created.ID
		}
		return linkID, s.publishUpdated(ctx, incidentID)
	})
	if txErr != nil {
		return nil, txErr
	}
	return s.db.Client(ctx).IncidentChange.Query().
		Where(incidentchange.ID(linkID)).
		WithChangePoint(func(query *ent.ChangePointQuery) {
			withRuntimeChange(query)
		}).
		WithChangeProposal(func(query *ent.ChangeProposalQuery) {
			query.WithRepoEntity()
		}).
		Only(ctx)
}

func (s *IncidentDetailsService) RemoveIncidentChange(ctx context.Context, incidentID, linkID uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		removeLink := tx.IncidentChange.Delete().
			Where(incidentchange.ID(linkID), incidentchange.IncidentID(incidentID))
		removed, removeErr := removeLink.Exec(ctx)
		if removeErr != nil {
			return fmt.Errorf("remove incident change: %w", removeErr)
		}
		if removed == 0 {
			return errs.New(errs.CodeNotFound, "The change is not linked to this incident.")
		}
		return s.publishUpdated(ctx, incidentID)
	})
}

func (s *IncidentDetailsService) publishUpdated(ctx context.Context, id uuid.UUID) error {
	if publishErr := s.msgs.Publish(ctx, rez.EventOnIncidentUpdated{IncidentId: id}); publishErr != nil {
		return fmt.Errorf("publish incident update: %w", publishErr)
	}
	return nil
}

func (s *IncidentDetailsService) ListIncidentRoles(ctx context.Context) (ent.IncidentRoles, error) {
	return s.db.Client(ctx).IncidentRole.Query().Where(incidentrole.ArchiveTimeIsNil()).All(ctx)
}

func (s *IncidentDetailsService) ListIncidentSeverities(ctx context.Context) (ent.IncidentSeverities, error) {
	return s.db.Client(ctx).IncidentSeverity.Query().All(ctx)
}

func (s *IncidentDetailsService) GetMilestone(ctx context.Context, id uuid.UUID) (*ent.IncidentMilestone, error) {
	return s.db.Client(ctx).IncidentMilestone.Query().
		Where(im.ID(id)).
		WithUser().
		Only(ctx)
}

// SetMilestoneMetadata replaces the milestone's metadata. It publishes nothing.
func (s *IncidentDetailsService) SetMilestoneMetadata(ctx context.Context, id uuid.UUID, metadata map[string]string) error {
	return s.db.Client(ctx).IncidentMilestone.UpdateOneID(id).
		SetMetadata(metadata).
		Exec(ctx)
}

func (s *IncidentDetailsService) ListMilestones(ctx context.Context, incidentID uuid.UUID) (ent.IncidentMilestones, error) {
	return s.db.Client(ctx).IncidentMilestone.Query().
		Where(im.IncidentID(incidentID)).
		Order(im.ByTimestamp(), im.ByID()).
		WithUser().
		All(ctx)
}

func (s *IncidentDetailsService) ListIncidentTypes(ctx context.Context) (ent.IncidentTypes, error) {
	return s.db.Client(ctx).IncidentType.Query().All(ctx)
}

func (s *IncidentDetailsService) ListIncidentFields(ctx context.Context) (ent.IncidentFields, error) {
	return s.db.Client(ctx).IncidentField.Query().
		WithOptions().
		All(ctx)
}

func (s *IncidentDetailsService) ListIncidentTags(ctx context.Context) (ent.IncidentTags, error) {
	return s.db.Client(ctx).IncidentTag.Query().
		All(ctx)
}

func (s *IncidentDetailsService) GetIncidentMetadata(ctx context.Context) (*rez.IncidentMetadata, error) {
	md := rez.IncidentMetadata{}

	// TODO: use a view or get in parallel

	var rolesErr, typesErr, severitiesErr, fieldsErr, tagsErr error
	if md.Roles, rolesErr = s.ListIncidentRoles(ctx); rolesErr != nil {
		return nil, fmt.Errorf("roles: %w", rolesErr)
	}
	if md.Types, typesErr = s.ListIncidentTypes(ctx); typesErr != nil {
		return nil, fmt.Errorf("types: %w", typesErr)
	}
	if md.Severities, severitiesErr = s.ListIncidentSeverities(ctx); severitiesErr != nil {
		return nil, fmt.Errorf("severities: %w", severitiesErr)
	}
	if md.Fields, fieldsErr = s.ListIncidentFields(ctx); fieldsErr != nil {
		return nil, fmt.Errorf("fields: %w", fieldsErr)
	}
	if md.Tags, tagsErr = s.ListIncidentTags(ctx); tagsErr != nil {
		return nil, fmt.Errorf("tags: %w", tagsErr)
	}

	return &md, nil
}
