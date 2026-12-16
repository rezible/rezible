package db

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	agtt "github.com/rezible/rezible/ent/agentturn"
	provread "github.com/rezible/rezible/ent/providerread"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
)

// agentTurnAttempts checks the claim of an agent turn attempt for the services that write the attempt's progress.
type agentTurnAttempts struct {
	db rez.Database
}

// lockClaimedTurn locks the turn's row and returns the turn when it is running under the attempt's claim, and
// errs.ErrAgentTurnAttemptEnded otherwise. Abort, completion, session deletion and a replacement claim write the
// same row, so a progress write made in the caller's transaction commits entirely before or after them. The turn
// row is locked after the session's turn lock wherever both are taken.
func (a agentTurnAttempts) lockClaimedTurn(ctx context.Context, turnID, attemptID uuid.UUID) (*ent.AgentTurn, error) {
	if attemptID == uuid.Nil {
		return nil, fmt.Errorf("%w: no attempt", errs.ErrAgentTurnAttemptEnded)
	}
	queryTurn := a.db.Client(ctx).AgentTurn.Query().
		Where(agtt.ID(turnID)).
		ForUpdate()
	turn, turnErr := queryTurn.Only(ctx)
	if turnErr != nil {
		if ent.IsNotFound(turnErr) {
			return nil, fmt.Errorf("%w: agent turn not found", errs.ErrNotFound)
		}
		return nil, fmt.Errorf("lock agent turn: %w", turnErr)
	}
	if !a.holdsClaim(turn, attemptID) {
		return nil, fmt.Errorf("%w: turn is %s", errs.ErrAgentTurnAttemptEnded, turn.Status)
	}
	return turn, nil
}

// holdsClaim reports whether the turn is running under the attempt's claim.
func (a agentTurnAttempts) holdsClaim(turn *ent.AgentTurn, attemptID uuid.UUID) bool {
	return turn.Status == agtt.StatusRunning && turn.AttemptID != nil && *turn.AttemptID == attemptID
}

// interruptRunningReads marks the turn's reads still running as interrupted: the attempt that made them ended, so
// their outcome is unknown. They are never repeated automatically.
func (a agentTurnAttempts) interruptRunningReads(ctx context.Context, turnID uuid.UUID, at time.Time) error {
	return a.db.Client(ctx).ProviderRead.Update().
		Where(provread.AgentTurnID(turnID), provread.StatusEQ(provread.StatusRunning)).
		SetStatus(provread.StatusInterrupted).
		SetError(unfinishedProviderReadError).
		SetFinishedAt(at).
		Exec(ctx)
}

// claimedAttempt admits and records the model calls of one attempt of a turn, for the agent the attempt invokes.
type claimedAttempt struct {
	attempts  agentTurnAttempts
	turnID    uuid.UUID
	attemptID uuid.UUID
	// overBudget is set once a model call was refused because the turn used its budget.
	overBudget atomic.Bool
}

var _ rezai.TurnAttempt = (*claimedAttempt)(nil)

// AdmitModelCall refuses a model call once the turn is no longer running under the attempt's claim, which catches
// a stop whose signal was lost before anything more is spent, or once the turn's usage leaves no room for it.
// Model calls of one attempt are sequential, so reading the committed usage bounds the turn without reserving.
func (c *claimedAttempt) AdmitModelCall(ctx context.Context) error {
	turn, turnErr := c.attempts.db.Client(ctx).AgentTurn.Get(ctx, c.turnID)
	if turnErr != nil {
		return fmt.Errorf("load agent turn: %w", turnErr)
	}
	if !c.attempts.holdsClaim(turn, c.attemptID) {
		return fmt.Errorf("%w: turn is %s", errs.ErrAgentTurnAttemptEnded, turn.Status)
	}
	if !rezai.TurnModelBudgetAdmits(turn.InputTokens+turn.OutputTokens, turn.PeakInputTokens) {
		c.overBudget.Store(true)
		return errs.ErrAgentTurnBudgetUsed
	}
	return nil
}

// RecordModelCall adds one call's usage to the turn while the turn's claim is still the attempt's, whatever its
// status: a call that returns after an abort still cost what it used. Once a replacement claims the turn, it alone
// records the turn's usage. The call already happened, so the record is written even when ctx was cancelled.
func (c *claimedAttempt) RecordModelCall(ctx context.Context, usage rezai.ModelCallUsage) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	recordErr := c.attempts.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		lockTurn := tx.AgentTurn.Query().
			Where(agtt.ID(c.turnID)).
			ForUpdate()
		turn, turnErr := lockTurn.Only(ctx)
		if turnErr != nil {
			return fmt.Errorf("lock agent turn: %w", turnErr)
		}
		if turn.AttemptID == nil || *turn.AttemptID != c.attemptID {
			slog.WarnContext(ctx, "model call of a replaced agent turn attempt is not recorded",
				"agent_turn_id", c.turnID,
				"input_tokens", usage.InputTokens,
				"output_tokens", usage.OutputTokens)
			return nil
		}
		update := tx.AgentTurn.UpdateOne(turn).
			AddInputTokens(usage.InputTokens).
			AddCachedInputTokens(usage.CachedInputTokens).
			AddOutputTokens(usage.OutputTokens).
			AddModelCalls(1).
			SetPeakInputTokens(max(turn.PeakInputTokens, usage.InputTokens))
		if usage.Model != "" {
			update.SetModel(usage.Model)
		}
		return update.Exec(ctx)
	})
	if recordErr != nil {
		slog.ErrorContext(ctx, "record agent model call", "agent_turn_id", c.turnID, "error", recordErr)
	}
}
