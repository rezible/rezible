package db

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	hr "github.com/rezible/rezible/ent/humanreport"
	inc "github.com/rezible/rezible/ent/incident"
	sit "github.com/rezible/rezible/ent/situation"
	sitact "github.com/rezible/rezible/ent/situationaction"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/situations"
)

const declaredSituationCloseNote = "The incident it was created for was resolved."

const (
	situationIncidentRaiseReason = "linked incident"
	situationReportRaiseReason   = "reported by a person"
)

// situationVerb changes a locked, unclosed situation at the captured processing time.
type situationVerb func(ctx context.Context, situation *ent.Situation, now time.Time) error

// changeSituation runs a lifecycle verb in a transaction on the situation's locked row, then requests its
// evaluation; a closed situation is a conflict. It returns the situation as GetSituation presents it.
func (s *SituationService) changeSituation(ctx context.Context, id uuid.UUID, verb situationVerb) (*ent.Situation, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Situation, error) {
		locked, lockErr := s.lockSituations(ctx, id)
		if lockErr != nil {
			return nil, lockErr
		}
		if locked[id].ClosedAt != nil {
			return nil, fmt.Errorf("%w: situation is closed", errs.ErrConflict)
		}
		if verbErr := verb(ctx, locked[id], s.clock.Now()); verbErr != nil {
			return nil, verbErr
		}
		if evaluateErr := s.requestEvaluation(ctx, id); evaluateErr != nil {
			return nil, evaluateErr
		}
		return s.GetSituation(ctx, sit.ID(id))
	})
}

// RaiseSituation is a person's raise. Over the investigation budget it still raises, without an investigation;
// a request whose only effect would be to start the investigation of a raised situation is refused.
func (s *SituationService) RaiseSituation(ctx context.Context, id uuid.UUID, params rez.RaiseSituationParams) (*ent.Situation, error) {
	return s.changeSituation(ctx, id, func(ctx context.Context, situation *ent.Situation, now time.Time) error {
		onlyInvestigation := situation.RaisedAt != nil && situation.MutedAt == nil && situation.InvestigationID == nil
		if onlyInvestigation && params.StartInvestigation {
			return s.createInvestigation(ctx, situation, nil)
		}
		return s.raiseLocked(ctx, situation, params, now)
	})
}

// ReportSituation records the current user's report in its environment, opens a situation observing it and raises
// that situation as the user, starting its investigation; over the investigation budget it is raised without one.
// The report's scope is stored at once, so observations of its service correlate into the situation.
func (s *SituationService) ReportSituation(ctx context.Context, params rez.ReportSituationParams) (*ent.Situation, error) {
	title := strings.TrimSpace(params.Title)
	if title == "" {
		return nil, errs.New(errs.CodeInvalidInput, "Say what is happening.")
	}
	userID, hasUser := execution.GetContext(ctx).UserID()
	if !hasUser {
		return nil, fmt.Errorf("%w: reporting a situation requires a user", errs.ErrForbidden)
	}
	reference := params.Reference
	if reference != nil && strings.TrimSpace(*reference) == "" {
		reference = nil
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Situation, error) {
		if reference != nil {
			reported, reportedErr := s.reportedSituation(ctx, *reference)
			if reportedErr != nil || reported != nil {
				return reported, reportedErr
			}
		}
		environmentID, environmentErr := s.lockReportEnvironment(ctx, params.EnvironmentID)
		if environmentErr != nil {
			return nil, environmentErr
		}
		serviceID, serviceErr := s.resolveReportService(ctx, params.ServiceEntityID)
		if serviceErr != nil {
			return nil, serviceErr
		}
		description := strings.TrimSpace(params.Description)
		createReport := tx.HumanReport.Create().
			SetEnvironmentID(environmentID).
			SetNillableServiceEntityID(serviceID).
			SetTitle(title).
			SetDescription(description).
			SetReportedByUserID(userID).
			SetReportedAt(s.clock.Now()).
			SetNillableReference(reference).
			OnConflictColumns(hr.FieldTenantID, hr.FieldReference).
			DoNothing()
		reportID, createErr := createReport.ID(ctx)
		if createErr != nil {
			// A retry with the same reference inserted first; the insert waited for its transaction to commit.
			if errors.Is(createErr, stdsql.ErrNoRows) && reference != nil {
				return s.reportedSituation(ctx, *reference)
			}
			return nil, fmt.Errorf("create human report: %w", createErr)
		}
		ref := rez.SituationObservationRef{HumanReportID: reportID}
		observations, loadErr := s.LoadObservations(ctx, []rez.SituationObservationRef{ref}, rez.LoadSituationObservationsOptions{})
		if loadErr != nil {
			return nil, loadErr
		}
		if storeErr := s.storeObservationScope(ctx, observations[ref]); storeErr != nil {
			return nil, storeErr
		}
		createParams := rez.CreateSituationParams{
			Title:              title,
			Summary:            description,
			Observations:       []rez.SituationObservationRef{ref},
			Raise:              &rez.RaiseSituationParams{StartInvestigation: true, Reason: situationReportRaiseReason},
			DeclaredIncidentID: params.DeclaredIncidentID,
		}
		return s.CreateSituation(ctx, createParams)
	})
}

// reportedSituation returns the situation observing the report with the reference, or nil when there is none.
func (s *SituationService) reportedSituation(ctx context.Context, reference string) (*ent.Situation, error) {
	reported, getErr := s.GetSituation(ctx, sit.HasObservationsWith(sitobs.HasHumanReportWith(hr.Reference(reference))))
	if getErr != nil {
		if ent.IsNotFound(getErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("get reported situation: %w", getErr)
	}
	return reported, nil
}

// lockReportEnvironment takes a share lock on the report's active environment, which archiving waits for. Without
// one, it is the organization's only active production environment.
func (s *SituationService) lockReportEnvironment(ctx context.Context, id *uuid.UUID) (uuid.UUID, error) {
	lockEnvironments := s.db.Client(ctx).Environment.Query().
		Where(environment.ArchivedAtIsNil())
	if id != nil {
		lockEnvironments.Where(environment.ID(*id))
	} else {
		lockEnvironments.Where(environment.IsProduction(true))
	}
	ids, lockErr := lockEnvironments.ForShare().IDs(ctx)
	if lockErr != nil {
		return uuid.Nil, fmt.Errorf("lock report environment: %w", lockErr)
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	if id != nil {
		return uuid.Nil, errs.New(errs.CodeInvalidInput, "The environment does not exist or is archived.")
	}
	return uuid.Nil, errs.New(errs.CodeInvalidInput, "Choose the environment where it is happening.")
}

// resolveReportService resolves the picked entity to its surviving entity, which must be a service.
func (s *SituationService) resolveReportService(ctx context.Context, id *uuid.UUID) (*uuid.UUID, error) {
	if id == nil {
		return nil, nil
	}
	client := s.db.Client(ctx)
	serviceID, resolveErr := ent.ResolveKnowledgeEntityID(ctx, client, *id)
	if resolveErr != nil {
		if ent.IsNotFound(resolveErr) {
			return nil, errs.New(errs.CodeInvalidInput, "The service does not exist.")
		}
		return nil, fmt.Errorf("resolve report service: %w", resolveErr)
	}
	entity, getErr := client.KnowledgeEntity.Get(ctx, serviceID)
	if getErr != nil {
		return nil, fmt.Errorf("get report service: %w", getErr)
	}
	if !knowledgegraph.IsService(entity.Category, entity.Kind) {
		return nil, errs.New(errs.CodeInvalidInput, "Only a service can be picked.")
	}
	return &serviceID, nil
}

// StartSituationInvestigation is a person's start of an open situation's investigation; it does not raise a
// candidate. A muted situation is a conflict, one that has an investigation is left as it is, and the budget's
// error passes through.
func (s *SituationService) StartSituationInvestigation(ctx context.Context, id uuid.UUID) (*ent.Situation, error) {
	return s.changeSituation(ctx, id, func(ctx context.Context, situation *ent.Situation, now time.Time) error {
		if situation.MutedAt != nil {
			return errs.Wrap(errs.ErrConflict, errs.CodeConflict, "This situation is muted. Unmute it first.")
		}
		if situation.InvestigationID != nil {
			return nil
		}
		return s.createInvestigation(ctx, situation, nil)
	})
}

// raiseLocked raises a candidate, clears a mute and starts a missing investigation when asked. Over the
// investigation budget it records the budget as the reason none started. Repeating it changes nothing.
func (s *SituationService) raiseLocked(ctx context.Context, situation *ent.Situation, params rez.RaiseSituationParams, now time.Time) error {
	if situation.MutedAt != nil {
		if unmuteErr := s.unmuteLocked(ctx, situation, now); unmuteErr != nil {
			return unmuteErr
		}
	}
	if situation.RaisedAt == nil {
		raiseSituation := s.db.Client(ctx).Situation.UpdateOneID(situation.ID).
			SetRaisedAt(now)
		if raiseErr := raiseSituation.Exec(ctx); raiseErr != nil {
			return fmt.Errorf("raise situation: %w", raiseErr)
		}
		if actionErr := s.recordAction(ctx, situation.ID, sitact.ActionRaised, params.Reason, now); actionErr != nil {
			return actionErr
		}
		situation.RaisedAt = &now
	}
	if !params.StartInvestigation {
		return nil
	}
	if situation.InvestigationID != nil {
		return nil
	}
	investigationErr := s.createInvestigation(ctx, situation, nil)
	if !errors.Is(investigationErr, errs.ErrAgentTokenBudgetUsed) {
		return investigationErr
	}
	return s.recordInvestigationNotStarted(ctx, situation.ID, sit.InvestigationNotStartedReasonBudget)
}

// recordInvestigationNotStarted records why the situation was raised without an investigation.
func (s *SituationService) recordInvestigationNotStarted(ctx context.Context, situationID uuid.UUID, reason sit.InvestigationNotStartedReason) error {
	recordReason := s.db.Client(ctx).Situation.UpdateOneID(situationID).
		SetInvestigationNotStartedReason(reason)
	if recordErr := recordReason.Exec(ctx); recordErr != nil {
		return fmt.Errorf("record why no investigation started: %w", recordErr)
	}
	return nil
}

func (s *SituationService) SetSituationMute(ctx context.Context, id uuid.UUID, mute *rez.SituationMute) (*ent.Situation, error) {
	if mute != nil {
		if reasonErr := sit.MuteReasonValidator(mute.Reason); reasonErr != nil {
			return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, reasonErr)
		}
	}
	return s.changeSituation(ctx, id, func(ctx context.Context, situation *ent.Situation, now time.Time) error {
		if mute == nil {
			if situation.MutedAt == nil {
				return nil
			}
			return s.unmuteLocked(ctx, situation, now)
		}
		if situation.MutedAt != nil && *situation.MuteReason == mute.Reason {
			return nil
		}
		muteSituation := s.db.Client(ctx).Situation.UpdateOneID(situation.ID).
			SetMuteReason(mute.Reason)
		if situation.MutedAt == nil {
			muteSituation.SetMutedAt(now)
		}
		if muteErr := muteSituation.Exec(ctx); muteErr != nil {
			return fmt.Errorf("mute situation: %w", muteErr)
		}
		return s.recordAction(ctx, situation.ID, sitact.ActionMuted, string(mute.Reason), now)
	})
}

func (s *SituationService) unmuteLocked(ctx context.Context, situation *ent.Situation, now time.Time) error {
	unmuteSituation := s.db.Client(ctx).Situation.UpdateOneID(situation.ID).
		ClearMutedAt().
		ClearMuteReason()
	if unmuteErr := unmuteSituation.Exec(ctx); unmuteErr != nil {
		return fmt.Errorf("unmute situation: %w", unmuteErr)
	}
	situation.MutedAt = nil
	situation.MuteReason = nil
	return s.recordAction(ctx, situation.ID, sitact.ActionUnmuted, "", now)
}

func (s *SituationService) SetSituationHold(ctx context.Context, id uuid.UUID, hold *rez.SituationHold) (*ent.Situation, error) {
	return s.changeSituation(ctx, id, func(ctx context.Context, situation *ent.Situation, now time.Time) error {
		client := s.db.Client(ctx)
		if hold == nil {
			if situation.HoldUntil == nil {
				return nil
			}
			clearHold := client.Situation.UpdateOneID(situation.ID).
				ClearHoldUntil()
			if clearErr := clearHold.Exec(ctx); clearErr != nil {
				return fmt.Errorf("clear situation hold: %w", clearErr)
			}
			return s.recordAction(ctx, situation.ID, sitact.ActionHoldCleared, "", now)
		}
		until := now.Add(situations.HoldDefault)
		if hold.Until != nil {
			if !hold.Until.After(now) {
				return fmt.Errorf("%w: a hold must end in the future", errs.ErrInvalidInput)
			}
			until = *hold.Until
		}
		if situation.HoldUntil != nil && situation.HoldUntil.Equal(until) {
			return nil
		}
		setHold := client.Situation.UpdateOneID(situation.ID).
			SetHoldUntil(until)
		if setErr := setHold.Exec(ctx); setErr != nil {
			return fmt.Errorf("hold situation: %w", setErr)
		}
		return s.recordAction(ctx, situation.ID, sitact.ActionHeld, "", now)
	})
}

// CloseSituation records that a person closed the situation, whatever its state. Closing again is a no-op on
// a situation closed this way, keeping its time and note, and a conflict on one closed for any other reason.
func (s *SituationService) CloseSituation(ctx context.Context, id uuid.UUID, params rez.CloseSituationParams) (*ent.Situation, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Situation, error) {
		locked, lockErr := s.lockSituations(ctx, id)
		if lockErr != nil {
			return nil, lockErr
		}
		situation := locked[id]
		if situation.ClosedAt != nil {
			if *situation.CloseReason != sit.CloseReasonClosed {
				public := fmt.Sprintf("This situation is already closed as %s.", *situation.CloseReason)
				return nil, errs.Wrap(errs.ErrConflict, errs.CodeConflict, public)
			}
			return s.GetSituation(ctx, sit.ID(id))
		}
		now := s.clock.Now()
		if closeErr := s.closeLocked(ctx, situation, sit.CloseReasonClosed, nil, params.Note, now, now); closeErr != nil {
			return nil, closeErr
		}
		return s.GetSituation(ctx, sit.ID(id))
	})
}

// CloseDeclaredSituation closes the situation created for the incident through a person's close, when it is open
// and observes only the report written when the incident was declared. Any other observation keeps it open.
func (s *SituationService) CloseDeclaredSituation(ctx context.Context, incidentID uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		queryDeclared := tx.Situation.Query().
			Where(sit.DeclaredIncidentID(incidentID), sit.ClosedAtIsNil())
		declaredID, queryErr := queryDeclared.OnlyID(ctx)
		if queryErr != nil {
			if ent.IsNotFound(queryErr) {
				return nil
			}
			return fmt.Errorf("query declared situation: %w", queryErr)
		}
		// Locked before its observations are read, so one joining now waits and keeps it open after.
		locked, lockErr := s.lockSituations(ctx, declaredID)
		if lockErr != nil {
			return lockErr
		}
		declared := locked[declaredID]
		if declared.ClosedAt != nil {
			return nil
		}
		observations, observationsErr := tx.SituationObservation.Query().
			Where(sitobs.SituationID(declaredID)).
			All(ctx)
		if observationsErr != nil {
			return fmt.Errorf("query declared situation observations: %w", observationsErr)
		}
		if len(observations) != 1 || observations[0].HumanReportID == nil {
			return nil
		}
		now := s.clock.Now()
		return s.closeLocked(ctx, declared, sit.CloseReasonClosed, nil, declaredSituationCloseNote, now, now)
	})
}

// closeLocked closes the situation at closedAt with the reason and records the decision at the processing
// time: merged for a merge, otherwise closed. The merge target is given exactly when the reason is merged.
func (s *SituationService) closeLocked(ctx context.Context, situation *ent.Situation, reason sit.CloseReason, mergedIntoID *uuid.UUID, note string, closedAt, now time.Time) error {
	if (reason == sit.CloseReasonMerged) != (mergedIntoID != nil) {
		return fmt.Errorf("%w: a merge target is given exactly when closing as merged", errs.ErrInvalidInput)
	}
	closeSituation := s.db.Client(ctx).Situation.UpdateOneID(situation.ID).
		SetClosedAt(closedAt).
		SetCloseReason(reason).
		SetNillableMergedIntoID(mergedIntoID)
	if closeErr := closeSituation.Exec(ctx); closeErr != nil {
		return fmt.Errorf("close situation: %w", closeErr)
	}
	action := sitact.ActionClosed
	if reason == sit.CloseReasonMerged {
		action = sitact.ActionMerged
	}
	situation.ClosedAt = &closedAt
	situation.CloseReason = &reason
	situation.MergedIntoID = mergedIntoID
	return s.recordAction(ctx, situation.ID, action, note, now)
}

// SyncIncidentLinks applies an incident write's link changes, in the incident's transaction, and requests
// evaluation of the incident's unclosed situations and those it unlinked: any incident write, such as its
// resolution, can change whether they may close. Linking an open situation raises it and starts its
// investigation; linking a closed situation records the link only. Unlinking changes no stage.
func (s *SituationService) SyncIncidentLinks(ctx context.Context, incidentID uuid.UUID, changes rez.IncidentSituationLinkChanges) error {
	added := mapset.NewSet(changes.Added...)
	removed := mapset.NewSet(changes.Removed...).Difference(added)
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		if linkErr := s.applyIncidentLinks(ctx, incidentID, added, removed); linkErr != nil {
			return linkErr
		}
		// Evaluation alone may publish nothing, for example for a closed situation, so what is shown about
		// each linked or unlinked situation, such as its notices' incident buttons, is refreshed here.
		for situationID := range added.Union(removed).Iter() {
			if publishErr := s.msgs.Publish(ctx, rez.EventOnSituationUpdated{SituationID: situationID}); publishErr != nil {
				return fmt.Errorf("publish situation updated: %w", publishErr)
			}
		}
		queryAffected := tx.Situation.Query().
			Where(
				sit.ClosedAtIsNil(),
				sit.Or(sit.HasIncidentsWith(inc.ID(incidentID)), sit.IDIn(removed.ToSlice()...)),
			)
		affected, queryErr := queryAffected.IDs(ctx)
		if queryErr != nil {
			return fmt.Errorf("query incident situations: %w", queryErr)
		}
		for _, situationID := range affected {
			if evaluateErr := s.requestEvaluation(ctx, situationID); evaluateErr != nil {
				return evaluateErr
			}
		}
		return nil
	})
}

// applyIncidentLinks links and unlinks the situations for the incident.
func (s *SituationService) applyIncidentLinks(ctx context.Context, incidentID uuid.UUID, added, removed mapset.Set[uuid.UUID]) error {
	if added.IsEmpty() && removed.IsEmpty() {
		return nil
	}
	client := s.db.Client(ctx)
	// The incident row lock keeps concurrent writes to one incident's links in order. It is taken before the
	// situation rows, as everywhere else.
	lockIncident := client.Incident.Query().
		Where(inc.ID(incidentID)).
		ForUpdate()
	if _, lockErr := lockIncident.Only(ctx); lockErr != nil {
		return fmt.Errorf("lock incident: %w", lockErr)
	}
	locked, lockErr := s.lockSituations(ctx, added.Union(removed).ToSlice()...)
	if lockErr != nil {
		return lockErr
	}
	now := s.clock.Now()
	for situationID := range removed.Iter() {
		unlinkIncident := client.Situation.UpdateOneID(situationID).
			RemoveIncidentIDs(incidentID)
		if unlinkErr := unlinkIncident.Exec(ctx); unlinkErr != nil {
			return fmt.Errorf("unlink situation incident: %w", unlinkErr)
		}
	}
	for situationID := range added.Iter() {
		if linkErr := s.linkIncidentLocked(ctx, locked[situationID], incidentID, now); linkErr != nil {
			return linkErr
		}
	}
	return nil
}

// linkIncidentLocked links the situation to the incident. Only a newly linked open situation is raised; a
// closed one keeps its stage, close reason, times and investigation.
func (s *SituationService) linkIncidentLocked(ctx context.Context, situation *ent.Situation, incidentID uuid.UUID, now time.Time) error {
	client := s.db.Client(ctx)
	queryLinked := client.Situation.Query().
		Where(sit.ID(situation.ID), sit.HasIncidentsWith(inc.ID(incidentID)))
	linked, linkedErr := queryLinked.Exist(ctx)
	if linkedErr != nil {
		return fmt.Errorf("check situation incident link: %w", linkedErr)
	}
	if linked {
		return nil
	}
	linkIncident := client.Situation.UpdateOneID(situation.ID).
		AddIncidentIDs(incidentID)
	if linkErr := linkIncident.Exec(ctx); linkErr != nil {
		return fmt.Errorf("link situation incident: %w", linkErr)
	}
	if situation.ClosedAt != nil {
		return nil
	}
	raiseParams := rez.RaiseSituationParams{StartInvestigation: true, Reason: situationIncidentRaiseReason}
	return s.raiseLocked(ctx, situation, raiseParams, now)
}
