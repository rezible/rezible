package db

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	provread "github.com/rezible/rezible/ent/providerread"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
)

// unfinishedProviderReadError is the error of a read interrupted because its attempt ended before it finished.
const unfinishedProviderReadError = "the turn's attempt ended before the read finished"

type ProviderReadService struct {
	db       rez.Database
	clock    rez.Clock
	attempts agentTurnAttempts
}

func NewProviderReadService(db rez.Database, clock rez.Clock) *ProviderReadService {
	return &ProviderReadService{db: db, clock: clock, attempts: agentTurnAttempts{db: db}}
}

func (s *ProviderReadService) StartProviderRead(ctx context.Context, params rez.StartProviderReadParams) (*ent.ProviderRead, int, error) {
	type started struct {
		read *ent.ProviderRead
		used int
	}
	result, txErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*started, error) {
		// Reads started together in one turn would each see the others' count; the turn's row lock makes counting
		// and inserting one step, and keeps the read from being admitted after its attempt ended.
		turn, claimErr := s.attempts.lockClaimedTurn(ctx, params.AgentTurnID, params.AgentTurnAttemptID)
		if claimErr != nil {
			return nil, claimErr
		}

		used, countErr := s.CountTurnProviderReads(ctx, turn.ID)
		if countErr != nil {
			return nil, countErr
		}
		if used >= rezai.MaxProviderReadsPerTurn {
			return nil, rezai.Refusal(fmt.Sprintf("This turn has used its budget of %d provider reads.", rezai.MaxProviderReadsPerTurn))
		}

		createRead := tx.ProviderRead.Create().
			SetAgentSessionID(turn.AgentSessionID).
			SetAgentTurnID(turn.ID).
			SetAgentTurnAttemptID(params.AgentTurnAttemptID).
			SetToolName(params.ToolName).
			SetNillableSubjectEntityID(params.SubjectEntityID).
			SetIntegrationID(params.IntegrationID).
			SetInput(params.Input)
		read, createErr := createRead.Save(ctx)
		if createErr != nil {
			return nil, fmt.Errorf("record provider read: %w", createErr)
		}
		return &started{read: read, used: used + 1}, nil
	})
	if txErr != nil {
		return nil, 0, txErr
	}
	return result.read, result.used, nil
}

// FinishProviderRead records the read's outcome only while it is running and its attempt holds the turn's claim,
// so a response arriving after the attempt was aborted, replaced or finished cannot reverse that ending.
func (s *ProviderReadService) FinishProviderRead(ctx context.Context, params rez.FinishProviderReadParams) error {
	status := provread.StatusSucceeded
	if params.Error != "" {
		status = provread.StatusFailed
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		read, readErr := tx.ProviderRead.Get(ctx, params.ID)
		if readErr != nil {
			return fmt.Errorf("load provider read: %w", readErr)
		}
		if read.AgentTurnID == nil || read.AgentTurnAttemptID == nil {
			return fmt.Errorf("%w: provider read was not made by an agent turn", errs.ErrInvalidInput)
		}
		if _, claimErr := s.attempts.lockClaimedTurn(ctx, *read.AgentTurnID, *read.AgentTurnAttemptID); claimErr != nil {
			return claimErr
		}
		updateRead := tx.ProviderRead.Update().
			Where(provread.ID(read.ID), provread.StatusEQ(provread.StatusRunning)).
			SetStatus(status).
			SetFinishedAt(s.clock.Now())
		if len(params.Read) > 0 {
			updateRead.SetRead(params.Read)
		}
		if params.Error != "" {
			updateRead.SetError(params.Error)
		}
		updated, updateErr := updateRead.Save(ctx)
		if updateErr != nil {
			return fmt.Errorf("finish provider read: %w", updateErr)
		}
		if updated == 0 {
			return fmt.Errorf("%w: provider read is not running", errs.ErrConflict)
		}
		return nil
	})
}

func (s *ProviderReadService) CountTurnProviderReads(ctx context.Context, turnID uuid.UUID) (int, error) {
	queryReads := s.db.Client(ctx).ProviderRead.Query().
		Where(provread.AgentTurnID(turnID))
	count, countErr := queryReads.Count(ctx)
	if countErr != nil {
		return 0, fmt.Errorf("count turn provider reads: %w", countErr)
	}
	return count, nil
}
