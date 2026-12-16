package db

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"

	"github.com/firebase/genkit/go/ai"
	aix "github.com/firebase/genkit/go/ai/exp"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	agta "github.com/rezible/rezible/ent/agentartifact"
	agtm "github.com/rezible/rezible/ent/agentmessage"
	agts "github.com/rezible/rezible/ent/agentsession"
	agtsb "github.com/rezible/rezible/ent/agentsessionbinding"
	agtt "github.com/rezible/rezible/ent/agentturn"
	"github.com/rezible/rezible/ent/predicate"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
)

type AiAgentSessionService struct {
	db       rez.Database
	jobs     rez.JobService
	msgs     rez.MessageQueue
	attempts agentTurnAttempts

	budgetRefusals metric.Int64Counter
}

func NewAiAgentSessionService(db rez.Database, jobSvc rez.JobService, msgs rez.MessageQueue) (*AiAgentSessionService, error) {
	budgetRefusals, counterErr := otel.Meter("github.com/rezible/rezible").Int64Counter("rezible.backend.agent.budget.refusals",
		metric.WithDescription("Agent work refused because the organization used its investigation budget"))
	if counterErr != nil {
		return nil, fmt.Errorf("budget refusals counter: %w", counterErr)
	}
	s := &AiAgentSessionService{
		db:             db,
		jobs:           jobSvc,
		msgs:           msgs,
		attempts:       agentTurnAttempts{db: db},
		budgetRefusals: budgetRefusals,
	}
	return s, nil
}

// agentTokenBudget is every organization's model token budget per calendar month (UTC).
const agentTokenBudget = 20_000_000

// nonReactiveAgentTokenBudgets caps the monthly tokens of each agent that does not respond to people or
// situations, within the organization's agentTokenBudget. Reactive agents (investigation, chat) have only the
// organization's budget, of which the caps always leave 17M for them.
var nonReactiveAgentTokenBudgets = map[string]int{
	rezai.LearningExtractorAgentName: 3_000_000,
}

// GetAgentTokenBudget sums the input and output tokens of the organization's turns whose latest attempt
// started this month. A turn's tokens are added when its attempt ends. A turn with no attempt started has used
// tokens only when a person's retry of it waits in the queue; its retry will count this month, so it does now.
func (s *AiAgentSessionService) GetAgentTokenBudget(ctx context.Context) (*rez.AgentTokenBudget, error) {
	now := time.Now().UTC()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	used, sumErr := s.sumAgentTurnTokens(ctx, periodStart)
	if sumErr != nil {
		return nil, sumErr
	}
	budget := &rez.AgentTokenBudget{
		UsedTokens:   used,
		BudgetTokens: agentTokenBudget,
		PeriodStart:  periodStart,
		ResetsAt:     periodStart.AddDate(0, 1, 0),
	}
	return budget, nil
}

// sumAgentTurnTokens sums the tokens of the turns counted in the budget period that match the predicates.
func (s *AiAgentSessionService) sumAgentTurnTokens(ctx context.Context, periodStart time.Time, preds ...predicate.AgentTurn) (int, error) {
	// Ent's sum is NULL over no rows and sums one column, so the expression is written as SQL.
	sumTokens := s.db.Client(ctx).AgentTurn.Query().
		Where(agtt.Or(
			agtt.StartedAtGTE(periodStart),
			agtt.And(agtt.StartedAtIsNil(), agtt.StatusEQ(agtt.StatusQueued)),
		)).
		Where(preds...).
		Aggregate(func(sel *sql.Selector) string {
			return fmt.Sprintf("COALESCE(SUM(%s + %s), 0)", sel.C(agtt.FieldInputTokens), sel.C(agtt.FieldOutputTokens))
		})
	used, sumErr := sumTokens.Int(ctx)
	if sumErr != nil {
		return 0, fmt.Errorf("sum agent turn tokens: %w", sumErr)
	}
	return used, nil
}

// CheckAgentTokenBudget refuses the agent's work once the organization's usage reached its budget, or a
// non-reactive agent's usage reached its own cap. It reads committed usage and takes no lock, so concurrent
// starts can pass a budget by what they use.
func (s *AiAgentSessionService) CheckAgentTokenBudget(ctx context.Context, agentName string) error {
	budget, budgetErr := s.GetAgentTokenBudget(ctx)
	if budgetErr != nil {
		return fmt.Errorf("read agent token budget: %w", budgetErr)
	}
	if rezai.TokenBudgetExhausted(*budget) {
		s.budgetRefusals.Add(ctx, 1)
		slog.InfoContext(ctx, "agent work refused: token budget used",
			"agent", agentName,
			"used_tokens", budget.UsedTokens,
			"budget_tokens", budget.BudgetTokens)
		return errs.ErrAgentTokenBudgetUsed
	}
	agentBudget, capped := nonReactiveAgentTokenBudgets[agentName]
	if !capped {
		return nil
	}
	agentUsed, sumErr := s.sumAgentTurnTokens(ctx, budget.PeriodStart, agtt.HasAgentSessionWith(agts.AgentName(agentName)))
	if sumErr != nil {
		return sumErr
	}
	if agentUsed < agentBudget {
		return nil
	}
	s.budgetRefusals.Add(ctx, 1)
	slog.InfoContext(ctx, "agent work refused: agent token budget used",
		"agent", agentName,
		"used_tokens", agentUsed,
		"budget_tokens", agentBudget)
	return errs.ErrAgentClassTokenBudgetUsed
}

// GetAgentSession returns the session; a deleted session is errs.ErrAgentSessionDeleted.
func (s *AiAgentSessionService) GetAgentSession(ctx context.Context, id uuid.UUID) (*ent.AgentSession, error) {
	sess, queryErr := s.db.Client(ctx).AgentSession.Get(ctx, id)
	if queryErr != nil {
		return nil, queryErr
	}
	if sess.DeletedAt != nil {
		return nil, errs.ErrAgentSessionDeleted
	}
	return sess, nil
}

func (s *AiAgentSessionService) ListAgentSessions(ctx context.Context, params rez.ListAiAgentSessionsParams) (*ent.ListResult[ent.AgentSession], error) {
	query := s.db.Client(ctx).AgentSession.Query().
		Order(agts.ByCreatedAt(sql.OrderDesc()), agts.ByID(sql.OrderDesc())).
		Where(agts.DeletedAtIsNil()).
		Where(params.Predicates...)

	for key, val := range params.Metadata {
		query.Where(func(s *sql.Selector) {
			s.Where(sqljson.ValueEQ(agts.FieldMetadata, val, sqljson.DotPath(key)))
		})
	}

	return ent.DoListQuery[ent.AgentSession, *ent.AgentSessionQuery](ctx, query, params.ListParams)
}

func (s *AiAgentSessionService) ListAgentMessages(ctx context.Context, params rez.ListAiAgentMessagesParams) (*ent.ListResult[ent.AgentMessage], error) {
	query := s.db.Client(ctx).AgentMessage.Query().
		Where(params.Predicates...).
		// Ordered by turn so a retried turn's re-sequenced output stays with its input.
		Order(
			agtm.ByAgentTurnField(agtt.FieldSequence, sql.OrderAsc()),
			agtm.BySequence(sql.OrderAsc()),
			agtm.ByID(sql.OrderAsc()),
		)
	return ent.DoListQuery[ent.AgentMessage, *ent.AgentMessageQuery](ctx, query, params.ListParams)
}

func (s *AiAgentSessionService) ListAgentArtifacts(ctx context.Context, params rez.ListAiAgentArtifactsParams) (*ent.ListResult[ent.AgentArtifact], error) {
	query := s.db.Client(ctx).AgentArtifact.Query().
		Where(params.Predicates...).
		Order(agta.ByName(sql.OrderAsc()), agta.ByID(sql.OrderAsc()))
	return ent.DoListQuery[ent.AgentArtifact, *ent.AgentArtifactQuery](ctx, query, params.ListParams)
}

func (s *AiAgentSessionService) CreateAgentSession(ctx context.Context, params rez.CreateAiAgentSessionParams) (*ent.AgentSession, error) {
	name := strings.TrimSpace(params.AgentName)
	if name == "" {
		return nil, fmt.Errorf("%w: agent name is required", errs.ErrInvalidInput)
	}

	sessionInput, inputErr := json.Marshal(params.Input)
	if inputErr != nil {
		return nil, fmt.Errorf("marshalling session input: %w", inputErr)
	}

	metadata := make(map[string]any, len(params.Metadata))
	maps.Copy(metadata, params.Metadata)
	for i, binding := range params.Bindings {
		if validateErr := integrations.ValidateResourceRef(binding.ProviderResourceRef); validateErr != nil {
			return nil, fmt.Errorf("%w: binding %d: %v", errs.ErrInvalidInput, i, validateErr)
		}
	}
	if params.InitialTurnBinding != nil {
		if validateErr := integrations.ValidateResourceRef(params.InitialTurnBinding.ProviderResourceRef); validateErr != nil {
			return nil, fmt.Errorf("%w: initial turn binding: %v", errs.ErrInvalidInput, validateErr)
		}
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AgentSession, error) {
		for i, binding := range params.Bindings {
			if validateErr := s.validateSessionBindingIntegration(ctx, binding.ProviderResourceRef, binding.IntegrationID); validateErr != nil {
				return nil, fmt.Errorf("binding %d: %w", i, validateErr)
			}
		}
		if params.InitialTurnBinding != nil {
			initialBinding := params.InitialTurnBinding
			if validateErr := s.validateSessionBindingIntegration(ctx, initialBinding.ProviderResourceRef, initialBinding.IntegrationID); validateErr != nil {
				return nil, fmt.Errorf("initial turn binding: %w", validateErr)
			}
		}

		if budgetErr := s.CheckAgentTokenBudget(ctx, name); budgetErr != nil {
			return nil, budgetErr
		}

		createSession := tx.AgentSession.Create().
			SetAgentName(name).
			SetInput(sessionInput).
			SetScopes(params.PermissionScopes).
			SetMetadata(metadata)
		createdSession, createErr := createSession.Save(ctx)
		if createErr != nil {
			return nil, fmt.Errorf("create agent session: %w", createErr)
		}

		if bindingsErr := s.createSessionBindings(ctx, tx, createdSession.ID, nil, params.Bindings); bindingsErr != nil {
			return nil, fmt.Errorf("create agent session bindings: %w", bindingsErr)
		}

		// The first turn has no input of its own: it takes the session's input when it is first claimed.
		turnID := agtt.DefaultID()
		jobID, jobErr := s.insertInvokeAgentTurnJob(ctx, createdSession.ID, turnID)
		if jobErr != nil {
			return nil, fmt.Errorf("enqueue first agent turn job: %w", jobErr)
		}
		createTurn := tx.AgentTurn.Create().
			SetID(turnID).
			SetSequence(1).
			SetAgentSessionID(createdSession.ID).
			SetRiverJobID(jobID).
			SetStatus(agtt.StatusQueued)
		if turnErr := createTurn.Exec(ctx); turnErr != nil {
			return nil, fmt.Errorf("create first agent turn: %w", turnErr)
		}

		if params.InitialTurnBinding != nil {
			initialBindings := []rez.AiAgentSessionBindingParams{*params.InitialTurnBinding}
			if bindingErr := s.createSessionBindings(ctx, tx, createdSession.ID, &turnID, initialBindings); bindingErr != nil {
				return nil, fmt.Errorf("create first turn binding: %w", bindingErr)
			}
		}

		return createdSession, nil
	})
}

// createSessionBindings binds the provider resources to the session, or to its turn when turnID is set. A resource
// already bound is a conflict. Bound resources are skipped rather than failing the insert, so a caller's
// transaction stays usable after the conflict.
func (s *AiAgentSessionService) createSessionBindings(ctx context.Context, tx *ent.Client, sessionID uuid.UUID, turnID *uuid.UUID, bindings []rez.AiAgentSessionBindingParams) error {
	if len(bindings) == 0 {
		return nil
	}
	createBindings := tx.AgentSessionBinding.
		MapCreateBulk(bindings, func(c *ent.AgentSessionBindingCreate, i int) {
			c.SetAgentSessionID(sessionID).
				SetNillableAgentTurnID(turnID)
			s.setSessionBindingParams(c.Mutation(), bindings[i])
		}).
		OnConflictColumns(agtsb.FieldTenantID, agtsb.FieldProvider, agtsb.FieldProviderNamespace, agtsb.FieldProviderResourceRef).
		DoNothing()
	if createErr := createBindings.Exec(ctx); createErr != nil {
		return fmt.Errorf("insert bindings: %w", createErr)
	}

	refPreds := make([]predicate.AgentSessionBinding, len(bindings))
	for i, binding := range bindings {
		refPreds[i] = agtsb.And(
			agtsb.Provider(binding.Provider),
			agtsb.ProviderNamespace(binding.ProviderNamespace),
			agtsb.ProviderResourceRef(binding.ResourceRef),
		)
	}
	turnPred := agtsb.AgentTurnIDIsNil()
	if turnID != nil {
		turnPred = agtsb.AgentTurnID(*turnID)
	}
	queryCreated := tx.AgentSessionBinding.Query().
		Where(agtsb.AgentSessionID(sessionID), turnPred, agtsb.Or(refPreds...))
	created, countErr := queryCreated.Count(ctx)
	if countErr != nil {
		return fmt.Errorf("count created bindings: %w", countErr)
	}
	if created != len(bindings) {
		return fmt.Errorf("%w: provider resource is already bound", errs.ErrConflict)
	}
	return nil
}

func (s *AiAgentSessionService) setSessionBindingParams(m *ent.AgentSessionBindingMutation, params rez.AiAgentSessionBindingParams) {
	if params.IntegrationID == nil {
		m.ClearIntegrationID()
	} else {
		m.SetIntegrationID(*params.IntegrationID)
	}
	m.SetProvider(params.Provider)
	m.SetProviderNamespace(params.ProviderNamespace)
	m.SetProviderResourceRef(params.ResourceRef)

	metadata := make(map[string]any, len(params.Metadata))
	maps.Copy(metadata, params.Metadata)
	m.SetMetadata(metadata)
}

func (s *AiAgentSessionService) validateSessionBindingIntegration(ctx context.Context, ref rez.ProviderResourceRef, integrationID *uuid.UUID) error {
	if integrationID == nil {
		return nil
	}
	intg, queryErr := s.db.Client(ctx).Integration.Get(ctx, *integrationID)
	if queryErr != nil {
		return fmt.Errorf("load integration: %w", queryErr)
	}
	if intg.Provider != ref.Provider {
		return fmt.Errorf("%w: binding provider %q does not match integration provider %q", errs.ErrInvalidInput, ref.Provider, intg.Provider)
	}
	return nil
}

func (s *AiAgentSessionService) ListAgentSessionBindings(ctx context.Context, params rez.ListAiAgentSessionBindingsParams) (ent.AgentSessionBindings, error) {
	return s.db.Client(ctx).AgentSessionBinding.Query().
		Where(params.Predicates...).
		All(ctx)
}

func (s *AiAgentSessionService) LookupAgentSessionBinding(ctx context.Context, preds ...predicate.AgentSessionBinding) (*ent.AgentSessionBinding, error) {
	return s.db.Client(ctx).AgentSessionBinding.Query().
		Where(preds...).
		WithAgentSession().
		WithIntegration().
		Only(ctx)
}

func (s *AiAgentSessionService) queryAgentTurns(ctx context.Context) *ent.AgentTurnQuery {
	return s.db.Client(ctx).AgentTurn.Query()
}

func (s *AiAgentSessionService) GetAgentTurn(ctx context.Context, id uuid.UUID) (*ent.AgentTurn, error) {
	return s.queryAgentTurns(ctx).
		Where(agtt.ID(id)).
		Only(ctx)
}

func (s *AiAgentSessionService) ListAgentTurns(ctx context.Context, params rez.ListAiAgentTurnsParams) (*ent.ListResult[ent.AgentTurn], error) {
	query := s.queryAgentTurns(ctx).
		Where(params.Predicates...).
		Order(agtt.BySequence(sql.OrderDesc()), agtt.ByID(sql.OrderDesc()))
	return ent.DoListQuery[ent.AgentTurn, *ent.AgentTurnQuery](ctx, query, params.ListParams)
}

func (s *AiAgentSessionService) GetLatestTurnForSession(ctx context.Context, sessionId uuid.UUID) (*ent.AgentTurn, error) {
	return s.queryAgentTurns(ctx).
		Where(agtt.AgentSessionID(sessionId)).
		Order(agtt.BySequence(sql.OrderDesc())).
		First(ctx)
}

func (s *AiAgentSessionService) GetLastSuccessfulAgentTurn(ctx context.Context, sessionID uuid.UUID) (*ent.AgentTurn, error) {
	queryTurn := s.queryAgentTurns(ctx).
		Where(agtt.AgentSessionID(sessionID), agtt.StatusEQ(agtt.StatusCompleted)).
		Order(agtt.BySequence(sql.OrderDesc()))
	turn, turnErr := queryTurn.First(ctx)
	if turnErr != nil {
		if !ent.IsNotFound(turnErr) {
			return nil, turnErr
		}
	}
	return turn, nil
}

func (s *AiAgentSessionService) lookupAgentTurnSessionAndAcquireLock(ctx context.Context, tx *ent.Client, turnID uuid.UUID) (*ent.AgentSession, error) {
	querySession := tx.AgentSession.Query().
		Where(agts.HasTurnsWith(agtt.ID(turnID)))
	sess, sessErr := querySession.Only(ctx)
	if sessErr != nil {
		return nil, sessErr
	}
	if lockErr := acquireAgentSessionTurnLock(ctx, s.db, sess.ID); lockErr != nil {
		return nil, fmt.Errorf("lock agent session: %w", lockErr)
	}
	return sess, nil
}

func acquireAgentSessionTurnLock(ctx context.Context, db rez.Database, sessionId uuid.UUID) error {
	return db.AcquireTxLocks(ctx, "agent_session", sessionId.String())
}

func normalizeAgentTurnInput(input *rez.AiAgentTurnInput, allowContinue bool) (*rez.AiAgentTurnInput, error) {
	if input == nil {
		return nil, fmt.Errorf("no input")
	}
	msg := input.Message
	if msg != nil && msg.Role != ai.RoleUser {
		return nil, fmt.Errorf("input message must be user role")
	}
	resume := input.Resume
	if resume != nil && len(resume.Respond)+len(resume.Restart) == 0 {
		resume = nil
	}
	if msg != nil && resume != nil {
		return nil, fmt.Errorf("cannot set message and resume")
	}
	if (msg == nil && resume == nil) && !allowContinue {
		return nil, fmt.Errorf("empty input")
	}
	return &rez.AiAgentTurnInput{Message: msg, Resume: resume}, nil
}

func getNextAgentSessionMessageSequence(ctx context.Context, mc *ent.AgentMessageQuery) (int, error) {
	queryLast := mc.
		Order(agtm.BySequence(sql.OrderDesc())).
		Select(agtm.FieldSequence)
	lastMsg, lastMsgErr := queryLast.First(ctx)
	if lastMsgErr != nil {
		if ent.IsNotFound(lastMsgErr) {
			return 1, nil
		}
		return 0, fmt.Errorf("query last agent message: %w", lastMsgErr)
	}
	return lastMsg.Sequence + 1, nil
}

func (s *AiAgentSessionService) RequestAgentTurn(ctx context.Context, sessionID uuid.UUID, params *rez.RequestAiAgentTurnParams) (*ent.AgentTurn, error) {
	if params == nil {
		return nil, fmt.Errorf("%w: turn input nil", errs.ErrInvalidInput)
	}
	input, inputErr := normalizeAgentTurnInput(params.Input, false)
	if inputErr != nil {
		return nil, fmt.Errorf("%w: turn input: %w", errs.ErrInvalidInput, inputErr)
	}
	resourceRef := params.ProviderResourceRef
	if resourceRef != nil {
		if validateErr := integrations.ValidateResourceRef(*resourceRef); validateErr != nil {
			return nil, fmt.Errorf("%w: turn provider resource: %v", errs.ErrInvalidInput, validateErr)
		}
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AgentTurn, error) {
		if lockErr := acquireAgentSessionTurnLock(ctx, s.db, sessionID); lockErr != nil {
			return nil, fmt.Errorf("acquire agent session lock: %w", lockErr)
		}

		sess, sessErr := tx.AgentSession.Get(ctx, sessionID)
		if sessErr != nil {
			return nil, fmt.Errorf("query agent session: %w", sessErr)
		}
		if sess.DeletedAt != nil {
			return nil, errs.ErrAgentSessionDeleted
		}
		if sess.TranscriptPrunedAt != nil {
			return nil, errs.ErrAgentSessionPruned
		}
		if rezai.IsServiceOwnedAgent(sess.AgentName) {
			return nil, errs.Wrap(errs.ErrForbidden, errs.CodeForbidden, "This session runs one turn for Rezible and cannot be continued.")
		}

		if resourceRef != nil {
			boundTurn, boundErr := s.lookupBoundAgentTurn(ctx, tx, sessionID, *resourceRef)
			if boundErr != nil || boundTurn != nil {
				return boundTurn, boundErr
			}
		}

		countTurns, countTurnsErr := sess.QueryTurns().Count(ctx)
		if countTurnsErr != nil {
			return nil, fmt.Errorf("count agent turns: %w", countTurnsErr)
		}

		if input.Resume != nil && countTurns == 0 {
			return nil, fmt.Errorf("cannot resume with 0 turns")
		}

		queryActiveTurns := sess.QueryTurns().
			Where(agtt.StatusIn(agtt.StatusQueued, agtt.StatusRunning))
		activeExists, activeErr := queryActiveTurns.Exist(ctx)
		if activeErr != nil {
			return nil, fmt.Errorf("query active agent turn: %w", activeErr)
		}
		if activeExists {
			return nil, fmt.Errorf("%w: agent session already has an active turn", errs.ErrAgentSessionBusy)
		}
		if budgetErr := s.CheckAgentTokenBudget(ctx, sess.AgentName); budgetErr != nil {
			return nil, budgetErr
		}

		turnID := agtt.DefaultID()

		jobID, jobErr := s.insertInvokeAgentTurnJob(ctx, sessionID, turnID)
		if jobErr != nil {
			return nil, fmt.Errorf("enqueue agent turn job: %w", jobErr)
		}

		createTurn := tx.AgentTurn.Create().
			SetID(turnID).
			SetSequence(countTurns + 1).
			SetAgentSessionID(sessionID).
			SetRiverJobID(jobID).
			SetStatus(agtt.StatusQueued)
		if input.Resume != nil {
			createTurn.SetInputToolResume(input.Resume)
		}
		turn, saveTurnErr := createTurn.Save(ctx)
		if saveTurnErr != nil {
			return nil, fmt.Errorf("create turn: %w", saveTurnErr)
		}

		if input.Message != nil {
			nextSequence, sequenceErr := getNextAgentSessionMessageSequence(ctx, sess.QueryMessages())
			if sequenceErr != nil {
				return nil, sequenceErr
			}

			role := agtm.Role(input.Message.Role)
			if roleErr := agtm.RoleValidator(role); roleErr != nil {
				return nil, fmt.Errorf("message role validator: %w", roleErr)
			}

			createInputMsg := tx.AgentMessage.Create().
				SetAgentSessionID(sessionID).
				SetAgentTurnID(turnID).
				SetSequence(nextSequence).
				SetRole(agtm.RoleUser).
				SetMetadata(input.Message.Metadata).
				SetContent(input.Message.Content)
			inputMsg, inputMsgErr := createInputMsg.Save(ctx)
			if inputMsgErr != nil {
				return nil, fmt.Errorf("save input message: %w", inputMsgErr)
			}
			turn, saveTurnErr = turn.Update().SetInputMessage(inputMsg).Save(ctx)
			if saveTurnErr != nil {
				return nil, fmt.Errorf("set turn input message id: %w", saveTurnErr)
			}
		}

		if resourceRef != nil {
			// Another session may have bound the resource since the lookup above.
			turnBindings := []rez.AiAgentSessionBindingParams{{ProviderResourceRef: *resourceRef}}
			if bindingErr := s.createSessionBindings(ctx, tx, sessionID, &turnID, turnBindings); bindingErr != nil {
				return nil, fmt.Errorf("bind turn provider resource: %w", bindingErr)
			}
		}

		if eventErr := s.publishTurnUpdated(ctx, turn); eventErr != nil {
			return nil, fmt.Errorf("publish requested turn update: %w", eventErr)
		}
		return turn, nil
	})
}

// lookupBoundAgentTurn returns the session's turn already bound to the provider resource, or nil when the resource
// is unbound. A resource bound to another session or to the session itself is a conflict. The caller holds the
// session's turn lock, so a concurrent request for the same resource in the session has committed or not started.
func (s *AiAgentSessionService) lookupBoundAgentTurn(ctx context.Context, tx *ent.Client, sessionID uuid.UUID, ref rez.ProviderResourceRef) (*ent.AgentTurn, error) {
	queryBinding := tx.AgentSessionBinding.Query().
		Where(
			agtsb.Provider(ref.Provider),
			agtsb.ProviderNamespace(ref.ProviderNamespace),
			agtsb.ProviderResourceRef(ref.ResourceRef),
		)
	binding, queryErr := queryBinding.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query provider resource binding: %w", queryErr)
	}
	if binding.AgentSessionID != sessionID {
		return nil, fmt.Errorf("%w: provider resource is already bound", errs.ErrConflict)
	}
	if binding.AgentTurnID == nil {
		return nil, fmt.Errorf("%w: provider resource is bound to the session", errs.ErrConflict)
	}
	boundTurn, turnErr := tx.AgentTurn.Get(ctx, *binding.AgentTurnID)
	if turnErr != nil {
		return nil, fmt.Errorf("query bound turn: %w", turnErr)
	}
	return boundTurn, nil
}

func (s *AiAgentSessionService) insertInvokeAgentTurnJob(ctx context.Context, sessId uuid.UUID, turnId uuid.UUID) (int64, error) {
	jobArgs := jobs.InvokeAgentTurn{
		AgentSessionID: sessId,
		AgentTurnID:    turnId,
	}
	result, insertErr := s.jobs.Insert(ctx, jobArgs, nil)
	if insertErr != nil {
		return 0, fmt.Errorf("insert turn job: %w", insertErr)
	}
	if result == nil || result.Job == nil {
		return 0, fmt.Errorf("no inserted job returned")
	}
	if result.UniqueSkippedAsDuplicate {
		return 0, fmt.Errorf("%w: river skipped duplicate agent turn job", errs.ErrConflict)
	}
	return result.Job.ID, nil
}

// AbortAgentTurn stops a queued or running turn. Under the session's turn lock and the turn's row lock, it commits
// the aborted status, which ends the running attempt's claim, together with interrupting the turn's outstanding
// reads. Effects the attempt committed before stay. A turn that finished first keeps its result and is a
// conflict. The worker is signalled after the commit; a worker that misses the signal stops at its next claim
// check.
func (s *AiAgentSessionService) AbortAgentTurn(ctx context.Context, turnID uuid.UUID) (*ent.AgentTurn, error) {
	type abortResult struct {
		turn    *ent.AgentTurn
		aborted bool
	}
	result, txErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*abortResult, error) {
		_, sessErr := s.lookupAgentTurnSessionAndAcquireLock(ctx, tx, turnID)
		if sessErr != nil {
			return nil, fmt.Errorf("agent session: %w", sessErr)
		}
		lockTurn := tx.AgentTurn.Query().
			Where(agtt.ID(turnID)).
			ForUpdate()
		turn, turnErr := lockTurn.Only(ctx)
		if turnErr != nil {
			return nil, turnErr
		}
		if turn.Status == agtt.StatusAborted {
			return &abortResult{turn: turn}, nil
		}
		if turn.Status != agtt.StatusQueued && turn.Status != agtt.StatusRunning {
			return nil, fmt.Errorf("%w: only queued or running turns can be aborted", errs.ErrConflict)
		}
		aborted, abortErr := s.abortActiveTurn(ctx, turn)
		if abortErr != nil {
			return nil, abortErr
		}
		return &abortResult{turn: aborted, aborted: true}, nil
	})
	if txErr != nil {
		return nil, txErr
	}
	if result.aborted {
		s.signalAbortedTurn(ctx, result.turn)
	}
	return result.turn, nil
}

// abortActiveTurn aborts a queued or running turn whose row the caller locked, and interrupts its outstanding
// reads in the same transaction. The attempt's claim ends with its running status.
func (s *AiAgentSessionService) abortActiveTurn(ctx context.Context, turn *ent.AgentTurn) (*ent.AgentTurn, error) {
	update := s.db.Client(ctx).AgentTurn.UpdateOne(turn).
		SetStatus(agtt.StatusAborted).
		SetFinishReason(string(aix.AgentFinishReasonAborted)).
		SetFinishedAt(time.Now().UTC())
	if turn.Status == agtt.StatusQueued {
		update.ClearError()
	}
	aborted, saveErr := update.Save(ctx)
	if saveErr != nil {
		return nil, fmt.Errorf("abort agent turn: %w", saveErr)
	}
	if interruptErr := s.attempts.interruptRunningReads(ctx, aborted.ID, *aborted.FinishedAt); interruptErr != nil {
		return nil, fmt.Errorf("interrupt outstanding provider reads: %w", interruptErr)
	}
	if eventErr := s.publishTurnUpdated(ctx, aborted); eventErr != nil {
		return nil, fmt.Errorf("publish aborted turn update: %w", eventErr)
	}
	return aborted, nil
}

// DeleteAgentSession deletes a session for good. Under the session's turn lock it marks the session deleted and
// aborts its queued or running turns, which ends their claims and interrupts their outstanding reads, before it
// removes the transcript as pruning does. Claims, requests, retries and stale jobs are refused from then on, so no
// worker writes to the session again. Turns and provider read records stay, and published outputs keep their own
// retention. The aborted turns' workers are signalled after the commit. Deleting a deleted session does nothing.
func (s *AiAgentSessionService) DeleteAgentSession(ctx context.Context, sessionID uuid.UUID) error {
	aborted, txErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) ([]*ent.AgentTurn, error) {
		if lockErr := acquireAgentSessionTurnLock(ctx, s.db, sessionID); lockErr != nil {
			return nil, fmt.Errorf("acquire agent session lock: %w", lockErr)
		}
		sess, sessErr := tx.AgentSession.Get(ctx, sessionID)
		if sessErr != nil {
			if ent.IsNotFound(sessErr) {
				return nil, fmt.Errorf("%w: agent session not found", errs.ErrNotFound)
			}
			return nil, fmt.Errorf("query agent session: %w", sessErr)
		}
		if sess.DeletedAt != nil {
			return nil, nil
		}
		deletedAt := time.Now().UTC()
		if markErr := tx.AgentSession.UpdateOneID(sessionID).SetDeletedAt(deletedAt).Exec(ctx); markErr != nil {
			return nil, fmt.Errorf("mark agent session deleted: %w", markErr)
		}

		// The turn row locks, taken after the session lock as everywhere else, wait for a running attempt's
		// write in progress, so each active turn is aborted after it, or the attempt sees the abort.
		lockActive := tx.AgentTurn.Query().
			Where(agtt.AgentSessionID(sessionID), agtt.StatusIn(agtt.StatusQueued, agtt.StatusRunning)).
			ForUpdate()
		active, activeErr := lockActive.All(ctx)
		if activeErr != nil {
			return nil, fmt.Errorf("lock active agent turns: %w", activeErr)
		}
		abortedTurns := make([]*ent.AgentTurn, 0, len(active))
		for _, turn := range active {
			abortedTurn, abortErr := s.abortActiveTurn(ctx, turn)
			if abortErr != nil {
				return nil, abortErr
			}
			abortedTurns = append(abortedTurns, abortedTurn)
		}
		if clearErr := s.clearTranscript(ctx, sessionID, deletedAt); clearErr != nil {
			return nil, clearErr
		}
		return abortedTurns, nil
	})
	if txErr != nil {
		return txErr
	}
	for _, turn := range aborted {
		s.signalAbortedTurn(ctx, turn)
	}
	return nil
}

// signalAbortedTurn cancels the aborted turn's job, which stops a queued job from running and cancels a running
// worker's context. The abort is already committed, so a failed signal is logged: the worker's claim check stops
// it within agentTurnClaimCheckInterval.
func (s *AiAgentSessionService) signalAbortedTurn(ctx context.Context, turn *ent.AgentTurn) {
	if cancelErr := s.jobs.Cancel(ctx, turn.RiverJobID); cancelErr != nil {
		slog.WarnContext(ctx, "signal aborted agent turn worker",
			"agent_turn_id", turn.ID,
			"job", turn.RiverJobID,
			"error", cancelErr)
	}
}

func (s *AiAgentSessionService) RetryAgentTurn(ctx context.Context, turnID uuid.UUID) (*ent.AgentTurn, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AgentTurn, error) {
		sess, sessErr := s.lookupAgentTurnSessionAndAcquireLock(ctx, tx, turnID)
		if sessErr != nil {
			return nil, fmt.Errorf("agent session: %w", sessErr)
		}
		if sess.DeletedAt != nil {
			return nil, errs.ErrAgentSessionDeleted
		}
		if sess.TranscriptPrunedAt != nil {
			return nil, errs.ErrAgentSessionPruned
		}
		// A service-owned turn decides for the evidence it was prompted with, within its service's limits.
		// Retrying it could record an outcome after that evidence changed; its service starts a new run instead.
		if sess.AgentName == rezai.LearningExtractorAgentName {
			return nil, errs.Wrap(errs.ErrConflict, errs.CodeConflict, "A learning extraction turn is not retried; a newer outcome starts a new extraction.")
		}

		turn, turnErr := tx.AgentTurn.Get(ctx, turnID)
		if turnErr != nil {
			return nil, turnErr
		}
		if turn.Status != agtt.StatusFailed {
			return nil, fmt.Errorf("%w: only failed turns can be retried", errs.ErrConflict)
		}
		queryActive := sess.QueryTurns().
			Where(agtt.IDNEQ(turn.ID), agtt.StatusIn(agtt.StatusQueued, agtt.StatusRunning))
		activeExists, activeErr := queryActive.Exist(ctx)
		if activeErr != nil {
			return nil, fmt.Errorf("query active agent turn: %w", activeErr)
		}
		if activeExists {
			return nil, fmt.Errorf("%w: agent session already has an active turn", errs.ErrAgentSessionBusy)
		}
		if budgetErr := s.CheckAgentTokenBudget(ctx, sess.AgentName); budgetErr != nil {
			return nil, budgetErr
		}

		jobID, jobErr := s.insertInvokeAgentTurnJob(ctx, sess.ID, turn.ID)
		if jobErr != nil {
			return nil, fmt.Errorf("enqueue agent turn retry: %w", jobErr)
		}

		updateTurn := turn.Update().
			ClearError().
			SetFinishReason("").
			ClearStartedAt().
			ClearFinishedAt().
			SetRiverJobID(jobID).
			SetStatus(agtt.StatusQueued)
		savedTurn, saveTurnErr := updateTurn.Save(ctx)
		if saveTurnErr != nil {
			return nil, fmt.Errorf("retry agent turn: %w", saveTurnErr)
		}
		result := savedTurn

		if eventErr := s.publishTurnUpdated(ctx, result); eventErr != nil {
			return nil, fmt.Errorf("publish retried turn update: %w", eventErr)
		}
		return result, nil
	})
}

func (s *AiAgentSessionService) publishTurnUpdated(ctx context.Context, turn *ent.AgentTurn) error {
	event := rezai.AgentTurnUpdated{
		StartedAt:      turn.StartedAt,
		AgentSessionId: turn.AgentSessionID,
		AgentTurnId:    turn.ID,
		Status:         turn.Status,
		FinishReason:   turn.FinishReason,
	}
	return s.msgs.Publish(ctx, event)
}
