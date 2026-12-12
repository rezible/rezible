package db

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incidentdebrief"
	"github.com/rezible/rezible/ent/incidentdebriefmessage"
	"github.com/rezible/rezible/ent/incidentroleassignment"
	"github.com/rezible/rezible/pkg/jobs"
)

type DebriefService struct {
	db   rez.Database
	jobs rez.JobService
}

func NewDebriefService(db rez.Database, jobSvc rez.JobService) (*DebriefService, error) {
	svc := &DebriefService{
		db:   db,
		jobs: jobSvc,
	}

	return svc, nil
}

func (s *DebriefService) CreateDebrief(ctx context.Context, incidentId uuid.UUID, userId uuid.UUID) (*ent.IncidentDebrief, error) {
	isRequired, reqErr := s.isUserDebriefRequired(ctx, userId, incidentId)
	if reqErr != nil {
		return nil, fmt.Errorf("failed to check if debrief is required: %w", reqErr)
	}

	return s.createDebrief(ctx, incidentId, userId, isRequired)
}

func (s *DebriefService) createDebrief(ctx context.Context, incidentId uuid.UUID, userId uuid.UUID, required bool) (*ent.IncidentDebrief, error) {
	return s.db.Client(ctx).IncidentDebrief.Create().
		SetIncidentID(incidentId).
		SetUserID(userId).
		SetRequired(required).
		SetStarted(false).
		Save(ctx)
}

func (s *DebriefService) isUserDebriefRequired(ctx context.Context, userId, incidentId uuid.UUID) (bool, error) {
	hadRole, roleErr := s.db.Client(ctx).IncidentRoleAssignment.Query().
		Where(incidentroleassignment.UserID(userId)).
		Where(incidentroleassignment.IncidentID(incidentId)).
		Exist(ctx)
	if roleErr != nil {
		return false, fmt.Errorf("failed to query incident role: %w", roleErr)
	}
	if hadRole {
		return true, nil
	}

	// TODO: query settings?

	return false, nil
}

func (s *DebriefService) StartDebrief(ctx context.Context, debriefId uuid.UUID) (*ent.IncidentDebrief, error) {
	debrief, getErr := s.GetDebrief(ctx, debriefId)
	if getErr != nil {
		return nil, fmt.Errorf("failed to get debrief: %w", getErr)
	}
	if debrief.Started {
		return debrief, nil
	}

	updateTxFn := func(txCtx context.Context, tx *ent.Client) (*ent.IncidentDebrief, error) {
		updateDebrief := tx.IncidentDebrief.UpdateOneID(debriefId).
			SetStarted(true)
		updated, updateErr := updateDebrief.Save(txCtx)
		if updateErr != nil {
			return nil, fmt.Errorf("failed to start incident debrief: %w", updateErr)
		}

		args := jobs.GenerateIncidentDebriefResponse{DebriefId: debriefId}
		if _, genErr := s.jobs.Insert(txCtx, args, nil); genErr != nil {
			return nil, fmt.Errorf("failed to request response generation: %w", genErr)
		}

		return updated, nil
	}
	debrief, txErr := ent.WithTxReturning(ctx, s.db, updateTxFn)
	if txErr != nil {
		return nil, fmt.Errorf("failed to start debrief: %w", txErr)
	}

	return debrief, nil
}

func (s *DebriefService) CompleteDebrief(ctx context.Context, debriefId uuid.UUID) (*ent.IncidentDebrief, error) {
	debrief, getErr := s.GetDebrief(ctx, debriefId)
	if getErr != nil {
		return nil, fmt.Errorf("failed to get debrief: %w", getErr)
	}
	// TODO: check is already completed
	//if debrief.Completed {
	//	return debrief, nil
	//}

	updateTxFn := func(txCtx context.Context, tx *ent.Client) (*ent.IncidentDebrief, error) {
		updateDebrief := tx.IncidentDebrief.UpdateOneID(debriefId).
			SetStarted(true)
		// SetCompleted(true).
		updated, updateErr := updateDebrief.Save(txCtx)
		if updateErr != nil {
			return nil, fmt.Errorf("failed to save: %w", updateErr)
		}

		args := jobs.GenerateIncidentDebriefSuggestions{DebriefId: debriefId}
		if _, genErr := s.jobs.Insert(txCtx, args, nil); genErr != nil {
			return nil, fmt.Errorf("failed to request suggestions generation: %w", genErr)
		}

		return updated, nil
	}
	debrief, txErr := ent.WithTxReturning(ctx, s.db, updateTxFn)
	if txErr != nil {
		return nil, fmt.Errorf("failed to start debrief: %w", txErr)
	}

	return debrief, nil
}

func (s *DebriefService) GetDebrief(ctx context.Context, id uuid.UUID) (*ent.IncidentDebrief, error) {
	return s.db.Client(ctx).IncidentDebrief.Get(ctx, id)
}

func (s *DebriefService) GetUserDebrief(ctx context.Context, incidentId uuid.UUID, userId uuid.UUID) (*ent.IncidentDebrief, error) {
	return s.db.Client(ctx).IncidentDebrief.Query().
		Where(incidentdebrief.And(incidentdebrief.IncidentID(incidentId), incidentdebrief.UserID(userId))).
		Only(ctx)
}

func (s *DebriefService) AddDebriefMessage(ctx context.Context, debriefId uuid.UUID, content string) (*ent.IncidentDebriefMessage, error) {
	debrief, getErr := s.db.Client(ctx).IncidentDebrief.Get(ctx, debriefId)
	if getErr != nil {
		return nil, getErr
	}

	addMessageTx := func(txCtx context.Context, tx *ent.Client) (*ent.IncidentDebriefMessage, error) {
		createMessage := tx.IncidentDebriefMessage.Create().
			SetDebriefID(debrief.ID).
			SetType(incidentdebriefmessage.TypeUser).
			SetBody(content)
		created, msgErr := createMessage.Save(txCtx)
		if msgErr != nil {
			return nil, fmt.Errorf("failed to save incident debrief message: %w", msgErr)
		}

		args := jobs.GenerateIncidentDebriefResponse{DebriefId: debriefId}
		if _, genJobErr := s.jobs.Insert(txCtx, args, nil); genJobErr != nil {
			return nil, fmt.Errorf("failed to request response generation: %w", genJobErr)
		}

		return created, nil
	}
	msg, txErr := ent.WithTxReturning(ctx, s.db, addMessageTx)
	if txErr != nil {
		return nil, fmt.Errorf("failed to add user debrief message: %w", txErr)
	}
	return msg, nil
}
