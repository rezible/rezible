package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/firebase/genkit/go/ai"
	aix "github.com/firebase/genkit/go/ai/exp"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	agta "github.com/rezible/rezible/ent/agentartifact"
	agtm "github.com/rezible/rezible/ent/agentmessage"
	agts "github.com/rezible/rezible/ent/agentsession"
	agtt "github.com/rezible/rezible/ent/agentturn"
	"github.com/rezible/rezible/ent/predicate"
	provread "github.com/rezible/rezible/ent/providerread"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
)

type InvokeAgentTurnWorker struct {
	river.WorkerDefaults[jobs.InvokeAgentTurn]

	db       rez.Database
	msgs     rez.MessageQueue
	agents   rez.AiAgentCatalogue
	sessions rez.AiAgentSessionService
	attempts agentTurnAttempts
	timeout  time.Duration
	metrics  *agentTurnMetrics

	claimCheckInterval time.Duration
	claimLease         time.Duration
	stopGrace          time.Duration
}

const (
	// agentTurnClaimCheckInterval is how often a running attempt rechecks its claim in the database and renews it.
	// It is the longest an attempt runs after its claim ended (abort, session deletion, replacement) when the
	// signal to its worker was lost.
	agentTurnClaimCheckInterval = 5 * time.Second
	// agentTurnClaimLease is how long a claim lasts without renewal. A delivery that finds the turn running under
	// an older claim is River recovering the job of a worker that stopped, and replaces the claim; any other
	// delivery of a running turn waits for the claim to end.
	agentTurnClaimLease = time.Minute
	// agentTurnStopGrace is how long a stopped attempt waits for the agent to return before it abandons the
	// invocation. Whatever the invocation does afterwards is refused by the claim checks on every write.
	agentTurnStopGrace = 5 * time.Second
)

func NewInvokeAgentTurnWorker(cfg rez.AiConfig, db rez.Database, msgs rez.MessageQueue, aiSvc rez.AiAgentCatalogue, aiSess rez.AiAgentSessionService) (*InvokeAgentTurnWorker, error) {
	metrics, metricsErr := newAgentTurnMetrics()
	if metricsErr != nil {
		return nil, fmt.Errorf("agent turn metrics: %w", metricsErr)
	}
	w := &InvokeAgentTurnWorker{
		db:       db,
		msgs:     msgs,
		agents:   aiSvc,
		sessions: aiSess,
		attempts: agentTurnAttempts{db: db},
		timeout:  cfg.Agents.WorkerTimeout,
		metrics:  metrics,

		claimCheckInterval: agentTurnClaimCheckInterval,
		claimLease:         agentTurnClaimLease,
		stopGrace:          agentTurnStopGrace,
	}
	return w, nil
}

// agentTurnMetrics measure each attempt of an agent turn. Tenant, session and turn are on the span, not here.
type agentTurnMetrics struct {
	duration metric.Float64Histogram
	tokens   metric.Int64Counter
	reads    metric.Int64Counter
}

func newAgentTurnMetrics() (*agentTurnMetrics, error) {
	meter := otel.Meter("github.com/rezible/rezible")
	duration, durationErr := meter.Float64Histogram("rezible.backend.agent.turn.duration",
		metric.WithDescription("Agent turn attempt duration"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(1, 2, 5, 10, 20, 30, 60, 120, 300))
	tokens, tokensErr := meter.Int64Counter("rezible.backend.agent.turn.tokens",
		metric.WithDescription("Model tokens used by agent turn attempts"),
		metric.WithUnit("{token}"))
	reads, readsErr := meter.Int64Counter("rezible.backend.agent.turn.reads",
		metric.WithDescription("Provider reads made by agent turn attempts"),
		metric.WithUnit("{read}"))
	if instrumentsErr := errors.Join(durationErr, tokensErr, readsErr); instrumentsErr != nil {
		return nil, instrumentsErr
	}
	return &agentTurnMetrics{duration: duration, tokens: tokens, reads: reads}, nil
}

// record measures one attempt that invoked the agent. model is "none" when the attempt made no model call.
func (m *agentTurnMetrics) record(ctx context.Context, agent, model, outcome string, usage rezai.TurnUsage, duration time.Duration) {
	agentAttr := attribute.String("agent", agent)
	modelAttr := attribute.String("model", model)
	m.duration.Record(ctx, duration.Seconds(), metric.WithAttributes(agentAttr, modelAttr, attribute.String("outcome", outcome)))
	m.tokens.Add(ctx, int64(usage.InputTokens), metric.WithAttributes(agentAttr, modelAttr, attribute.String("token_type", "input")))
	m.tokens.Add(ctx, int64(usage.CachedInputTokens), metric.WithAttributes(agentAttr, modelAttr, attribute.String("token_type", "cached_input")))
	m.tokens.Add(ctx, int64(usage.OutputTokens), metric.WithAttributes(agentAttr, modelAttr, attribute.String("token_type", "output")))
	m.reads.Add(ctx, int64(usage.Reads), metric.WithAttributes(agentAttr))
}

func (w *InvokeAgentTurnWorker) Timeout(*river.Job[jobs.InvokeAgentTurn]) time.Duration {
	return w.timeout
}

func (w *InvokeAgentTurnWorker) Work(ctx context.Context, job *river.Job[jobs.InvokeAgentTurn]) error {
	claim, claimErr := w.claimAgentTurn(ctx, job)
	if claimErr != nil {
		if ent.IsNotFound(claimErr) {
			return river.JobCancel(fmt.Errorf("agent turn no longer exists"))
		}
		if errors.Is(claimErr, &river.JobCancelError{}) || errors.Is(claimErr, &river.JobSnoozeError{}) {
			return claimErr
		}
		if job.Attempt >= job.MaxAttempts || errors.Is(claimErr, errAgentTurnInputUnavailable) || w.refusedOverBudget(claimErr) {
			_, saveErr := w.saveInvocationResult(ctx, job, nil, nil, rezai.TurnUsage{}, claimErr)
			return saveErr
		}
		return claimErr
	}
	if claim == nil {
		return nil
	}

	return execution.Do(ctx, "agent.turn", func(ctx context.Context) error {
		return w.runClaimedTurn(ctx, job, claim)
	}, claim.spanAttributes()...)
}

// refusedOverBudget reports whether a turn was refused because the organization's or its agent's token budget
// is used. Another attempt this month is refused the same way, so the turn fails at once.
func (w *InvokeAgentTurnWorker) refusedOverBudget(claimErr error) bool {
	return errors.Is(claimErr, errs.ErrAgentTokenBudgetUsed) || errors.Is(claimErr, errs.ErrAgentClassTokenBudgetUsed)
}

// runClaimedTurn invokes the agent while watching the attempt's claim, recording each model call on the turn as it
// returns, and saves the result. It then records how the attempt ended and what it used on the turn's span and
// metrics. An attempt queued again for a retry failed.
func (w *InvokeAgentTurnWorker) runClaimedTurn(ctx context.Context, job *river.Job[jobs.InvokeAgentTurn], claim *agentTurnClaim) error {
	attemptCtx, stopAttempt := context.WithCancelCause(ctx)
	defer stopAttempt(nil)
	go w.watchClaim(attemptCtx, claim, stopAttempt)

	usageCtx, attemptUsage := rezai.WithTurnAttempt(attemptCtx, claim.attempt)
	started := time.Now()
	result, invokeErr := w.invokeUntilStopped(usageCtx, *claim)
	duration := time.Since(started)
	stopAttempt(nil)
	usage := attemptUsage()
	saved, saveResultErr := w.saveInvocationResult(ctx, job, claim, result, usage, invokeErr)
	if errors.Is(saveResultErr, errAgentTurnAttemptReplaced) {
		slog.InfoContext(ctx, "agent turn attempt was replaced; its result is discarded")
		return nil
	}

	outcome := "failed"
	if saved != nil {
		switch saved.Status {
		case agtt.StatusCompleted:
			outcome = "completed"
		case agtt.StatusAborted:
			outcome = "aborted"
		}
		if saved.FinishReason != "" {
			trace.SpanFromContext(ctx).SetAttributes(attribute.String("finish_reason", saved.FinishReason))
		}
	}
	model := usage.Model
	if model == "" {
		model = "none"
	}
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.String("outcome", outcome),
		attribute.String("model", model),
		attribute.Int("input_tokens", usage.InputTokens),
		attribute.Int("cached_input_tokens", usage.CachedInputTokens),
		attribute.Int("output_tokens", usage.OutputTokens),
		attribute.Int("model_calls", usage.ModelCalls),
		attribute.Int("peak_input_tokens", usage.PeakInputTokens),
		attribute.Int("read_count", usage.Reads),
	)
	w.metrics.record(ctx, claim.session.AgentName, model, outcome, usage, duration)

	if saveResultErr != nil {
		return fmt.Errorf("save result: %w", saveResultErr)
	}
	if invokeErr != nil {
		return fmt.Errorf("invoke: %w", invokeErr)
	}
	if result == nil {
		return fmt.Errorf("agent returned no result")
	}
	if result.Error != nil {
		if errors.Is(result.Error, ai.ErrMaxTurnsExceeded) {
			return river.JobCancel(fmt.Errorf("result: %w", result.Error))
		}
		return fmt.Errorf("result: %w", result.Error)
	}
	return nil
}

type agentTurnClaim struct {
	session *ent.AgentSession
	turn    *ent.AgentTurn
	// attemptID is the claim this attempt holds on the turn.
	attemptID uuid.UUID
	// attempt admits and records the attempt's model calls.
	attempt   *claimedAttempt
	currState rez.AiAgentTurnState
	// resumeMessages are the turn's input message and the messages an earlier attempt committed, when it
	// committed any. The attempt then continues from them instead of starting from its input.
	resumeMessages []*ai.Message
	input          *rez.AiAgentTurnInput
}

// spanAttributes identify the turn on its span and logs, with the situation when the session is a situation's
// investigation.
func (c *agentTurnClaim) spanAttributes() []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String("agent", c.session.AgentName),
		attribute.String("agent_session_id", c.session.ID.String()),
		attribute.String("agent_turn_id", c.turn.ID.String()),
	}
	if investigation := c.session.Edges.Investigation; investigation != nil {
		for _, situation := range investigation.Edges.Situations {
			attrs = append(attrs, attribute.String("situation_id", situation.ID.String()))
		}
	}
	return attrs
}

func (c *agentTurnClaim) invocationState() rez.AiAgentTurnState {
	return rez.AiAgentTurnState{
		Messages:  slices.Concat(c.currState.Messages, c.resumeMessages),
		Artifacts: c.currState.Artifacts,
	}
}

func (c *agentTurnClaim) newOutputMessagesFromState(stateMessages []*ai.Message) []*ai.Message {
	if c == nil {
		return nil
	}
	if len(stateMessages) <= len(c.currState.Messages) {
		return nil
	}
	newMessages := stateMessages[len(c.currState.Messages):]
	if c.input != nil && c.input.Message != nil && len(newMessages) > 0 &&
		newMessages[0].Role == ai.RoleUser {
		newMessages = newMessages[1:]
	}
	return newMessages
}

// errAgentTurnAttemptReplaced is an attempt whose claim a replacement attempt took after the attempt's lease
// lapsed. The replacement owns the turn, so the attempt's result is discarded.
var errAgentTurnAttemptReplaced = fmt.Errorf("agent turn attempt was replaced")

// maxRunningAgentTurns is how many agent turns of one organization run at once, and
// maxRunningNonReactiveAgentTurns how many of them may be turns of non-reactive agents, so at least one is
// always left for investigations and chat. A turn claimed beyond either goes back to the queue. Raising the
// non-reactive limit needs the total raised with it.
const (
	maxRunningAgentTurns            = 2
	maxRunningNonReactiveAgentTurns = 1
)

// errAgentTurnInputUnavailable is a turn whose input cannot be made. Another attempt makes the same input, so the
// turn fails at once instead of waiting out its attempts; a person's retry tries again.
var errAgentTurnInputUnavailable = fmt.Errorf("agent turn input unavailable")

func (w *InvokeAgentTurnWorker) claimAgentTurn(ctx context.Context, job *river.Job[jobs.InvokeAgentTurn]) (*agentTurnClaim, error) {
	return ent.WithTxReturning(ctx, w.db, func(ctx context.Context, tx *ent.Client) (*agentTurnClaim, error) {
		if lockErr := acquireAgentSessionTurnLock(ctx, w.db, job.Args.AgentSessionID); lockErr != nil {
			return nil, fmt.Errorf("acquire agent session lock: %w", lockErr)
		}

		querySession := tx.AgentSession.Query().
			Where(agts.ID(job.Args.AgentSessionID)).
			WithArtifacts().
			WithInvestigation(func(q *ent.InvestigationQuery) { q.WithSituations() })
		sess, sessErr := querySession.Only(ctx)
		if sessErr != nil {
			if ent.IsNotFound(sessErr) {
				return nil, river.JobCancel(fmt.Errorf("no agent session exists"))
			}
			return nil, fmt.Errorf("lookup agent session: %w", sessErr)
		}
		if sess.DeletedAt != nil {
			return nil, river.JobCancel(errs.ErrAgentSessionDeleted)
		}

		queryTurn := sess.QueryTurns().
			Where(agtt.ID(job.Args.AgentTurnID), agtt.RiverJobID(job.ID)).
			ForUpdate()
		turn, turnErr := queryTurn.Only(ctx)
		if turnErr != nil {
			if ent.IsNotFound(turnErr) {
				return nil, river.JobCancel(fmt.Errorf("agent turn no longer exists"))
			}
			return nil, fmt.Errorf("reload agent turn: %w", turnErr)
		}

		now := time.Now().UTC()
		switch turn.Status {
		case agtt.StatusQueued:
		case agtt.StatusRunning:
			// Only River recovering the job of a worker that stopped renewing its claim replaces the claim. A
			// duplicate delivery while the claim is renewed waits for it to end instead of displacing the worker.
			if wait := w.claimLeaseRemaining(turn, now); wait > 0 {
				return nil, river.JobSnooze(wait)
			}
			slog.InfoContext(ctx, "replacing the claim of a stopped agent turn attempt", "job", job.ID)
		case agtt.StatusCompleted:
			return nil, nil
		case agtt.StatusFailed, agtt.StatusAborted:
			return nil, river.JobCancel(fmt.Errorf("agent turn is already %s", turn.Status))
		default:
			return nil, fmt.Errorf("invalid agent turn status %q", turn.Status)
		}

		// query for any other turns of the same session that are currently running or have been queued for longer
		pIsQueuedAndOlder := agtt.And(agtt.StatusEQ(agtt.StatusQueued), agtt.SequenceLT(turn.Sequence))
		queryOthers := sess.QueryTurns().
			Where(agtt.IDNEQ(turn.ID), agtt.Or(agtt.StatusEQ(agtt.StatusRunning), pIsQueuedAndOlder))
		othersExist, queryOthersErr := queryOthers.Exist(ctx)
		if queryOthersErr != nil {
			return nil, fmt.Errorf("query running agent turn: %w", queryOthersErr)
		} else if othersExist {
			return nil, river.JobSnooze(time.Second * 5)
		}

		// Without this lock, turns of distinct sessions claimed at the same moment would each count the same
		// running turns and together pass the limits below. It serializes the count and the claim of the
		// organization's turns until this transaction ends, and is always taken after the session's lock.
		tenantID, hasTenant := execution.GetContext(ctx).TenantID()
		if !hasTenant {
			return nil, fmt.Errorf("agent turn claimed without a tenant")
		}
		if lockErr := w.db.AcquireTxLocks(ctx, "agent_turn_slots", strconv.Itoa(tenantID)); lockErr != nil {
			return nil, fmt.Errorf("acquire agent turn slots lock: %w", lockErr)
		}
		queryRunning := tx.AgentTurn.Query().
			Where(agtt.IDNEQ(turn.ID), agtt.StatusEQ(agtt.StatusRunning))
		running, countRunningErr := queryRunning.Count(ctx)
		if countRunningErr != nil {
			return nil, fmt.Errorf("count running agent turns: %w", countRunningErr)
		} else if running >= maxRunningAgentTurns {
			return nil, river.JobSnooze(time.Second * 5)
		}
		_, nonReactive := nonReactiveAgentTokenBudgets[sess.AgentName]
		if nonReactive {
			queryRunningNonReactive := tx.AgentTurn.Query().
				Where(
					agtt.IDNEQ(turn.ID),
					agtt.StatusEQ(agtt.StatusRunning),
					agtt.HasAgentSessionWith(agts.AgentNameIn(slices.Collect(maps.Keys(nonReactiveAgentTokenBudgets))...)),
				)
			runningNonReactive, countNonReactiveErr := queryRunningNonReactive.Count(ctx)
			if countNonReactiveErr != nil {
				return nil, fmt.Errorf("count running non-reactive agent turns: %w", countNonReactiveErr)
			} else if runningNonReactive >= maxRunningNonReactiveAgentTurns {
				return nil, river.JobSnooze(time.Second * 5)
			}
		}
		// A non-reactive turn queued under budget may find it used by the time it runs; it is refused before it
		// uses more. A reactive turn requested under budget always runs.
		if nonReactive {
			if budgetErr := w.sessions.CheckAgentTokenBudget(ctx, sess.AgentName); budgetErr != nil {
				return nil, budgetErr
			}
		}

		attemptID := uuid.New()
		updateTurn := turn.Update().
			SetFinishReason("").
			ClearFinishedAt().
			ClearError().
			SetStatus(agtt.StatusRunning).
			SetAttemptID(attemptID).
			SetAttemptRenewedAt(now).
			// Match PostgreSQL precision so live chunks and reloaded status events share an identity.
			SetStartedAt(now.Truncate(time.Microsecond))

		var updateTurnErr error
		turn, updateTurnErr = updateTurn.Save(ctx)
		if updateTurnErr != nil {
			return nil, fmt.Errorf("claim agent turn: %w", updateTurnErr)
		}
		// Reads an earlier attempt left running have no recorded outcome. They are interrupted, never repeated.
		if interruptErr := w.attempts.interruptRunningReads(ctx, turn.ID, now); interruptErr != nil {
			return nil, fmt.Errorf("interrupt earlier attempts' provider reads: %w", interruptErr)
		}

		sessArtifacts, sessArtifactsErr := sess.Edges.ArtifactsOrErr()
		if sessArtifactsErr != nil {
			return nil, fmt.Errorf("query session artifacts: %w", sessArtifactsErr)
		}

		queryCompletedMessages := tx.AgentMessage.Query().
			Where(
				agtm.AgentSessionID(sess.ID),
				agtm.HasAgentTurnWith(
					agtt.AgentSessionID(sess.ID),
					agtt.SequenceLT(turn.Sequence),
					agtt.StatusEQ(agtt.StatusCompleted),
				),
			).
			// A retried turn's output is re-sequenced after newer turns' messages; ordering by turn keeps each turn's messages together.
			Order(agtm.ByAgentTurnField(agtt.FieldSequence, sql.OrderAsc()), agtm.BySequence(sql.OrderAsc()))
		msgs, msgsErr := queryCompletedMessages.All(ctx)
		if msgsErr != nil {
			return nil, fmt.Errorf("query session messages: %w", msgsErr)
		}

		lastCompletedState := rez.AiAgentTurnState{
			Messages:  make([]*ai.Message, len(msgs)),
			Artifacts: make([]*aix.Artifact, len(sessArtifacts)),
		}
		for i, m := range msgs {
			lastCompletedState.Messages[i] = rezai.GenkitMessage(m)
		}
		// Earlier turns' large tool results reach the model as notes. Only messages after these are saved, so
		// the stored messages keep every result in full.
		lastCompletedState.Messages = rezai.CompactPriorTurnMessages(lastCompletedState.Messages)
		for i, a := range sessArtifacts {
			lastCompletedState.Artifacts[i] = &aix.Artifact{
				Name:     a.Name,
				Metadata: a.Metadata,
				Parts:    a.Parts,
			}
		}

		if turn.InputMessageID == nil && turn.InputToolResume == nil {
			if turn.Sequence != 1 {
				return nil, fmt.Errorf("%w: turn %d has no input", errAgentTurnInputUnavailable, turn.Sequence)
			}
			turn, turnErr = w.saveSessionTurnInput(ctx, tx, sess, turn)
			if turnErr != nil {
				return nil, turnErr
			}
		}

		queryTurnMessages := turn.QueryMessages().
			Order(agtm.BySequence(sql.OrderAsc()))
		turnMsgs, turnMsgsErr := queryTurnMessages.All(ctx)
		if turnMsgsErr != nil {
			return nil, fmt.Errorf("query turn messages: %w", turnMsgsErr)
		}

		var input *rez.AiAgentTurnInput
		hasPreviousMessages := len(turnMsgs) > 0
		if turn.InputMessageID != nil {
			inputMsg, inputMsgErr := turn.QueryInputMessage().Only(ctx)
			if inputMsgErr != nil {
				return nil, fmt.Errorf("query input message: %w", inputMsgErr)
			}
			input = &rez.AiAgentTurnInput{Message: rezai.GenkitMessage(inputMsg)}
			hasPreviousMessages = slices.ContainsFunc(turnMsgs, func(m *ent.AgentMessage) bool {
				return m.ID != inputMsg.ID
			})
		} else {
			input = &rez.AiAgentTurnInput{Resume: turn.InputToolResume}
		}

		var turnInputErr error
		input, turnInputErr = normalizeAgentTurnInput(input, hasPreviousMessages)
		if turnInputErr != nil {
			return nil, fmt.Errorf("invalid agent turn input: %w", turnInputErr)
		}

		// The committed messages are the only resumable state. Calls an earlier attempt requested without a recorded
		// response are answered as interrupted, so resuming repeats no provider read or publication on its own.
		var resumeMessages []*ai.Message
		if hasPreviousMessages {
			resumeMessages = make([]*ai.Message, len(turnMsgs))
			for i, m := range turnMsgs {
				resumeMessages[i] = rezai.GenkitMessage(m)
			}
			resumeMessages = rezai.InterruptUnmatchedToolRequests(resumeMessages)
		}

		if publishErr := w.publishTurnUpdated(ctx, turn); publishErr != nil {
			return nil, fmt.Errorf("publish claimed agent turn update: %w", publishErr)
		}

		return &agentTurnClaim{
			session:        sess,
			currState:      lastCompletedState,
			turn:           turn,
			attemptID:      attemptID,
			attempt:        &claimedAttempt{attempts: w.attempts, turnID: turn.ID, attemptID: attemptID},
			input:          input,
			resumeMessages: resumeMessages,
		}, nil
	})
}

// saveSessionTurnInput saves the input the session's first turn takes from the session, so later attempts and
// readers of the turn see it as the turn's input message.
func (w *InvokeAgentTurnWorker) saveSessionTurnInput(ctx context.Context, tx *ent.Client, sess *ent.AgentSession, turn *ent.AgentTurn) (*ent.AgentTurn, error) {
	input, inputErr := w.agents.MakeInitialTurnInput(ctx, sess)
	if inputErr != nil {
		return nil, fmt.Errorf("%w: make session turn input: %w", errAgentTurnInputUnavailable, inputErr)
	}
	if input == nil || input.Message == nil {
		return nil, fmt.Errorf("%w: session turn input has no message", errAgentTurnInputUnavailable)
	}

	nextSequence, sequenceErr := getNextAgentSessionMessageSequence(ctx, sess.QueryMessages())
	if sequenceErr != nil {
		return nil, sequenceErr
	}
	createInputMsg := tx.AgentMessage.Create().
		SetAgentSessionID(sess.ID).
		SetAgentTurnID(turn.ID).
		SetSequence(nextSequence).
		SetRole(agtm.RoleUser).
		SetMetadata(input.Message.Metadata).
		SetContent(input.Message.Content)
	inputMsg, inputMsgErr := createInputMsg.Save(ctx)
	if inputMsgErr != nil {
		return nil, fmt.Errorf("save session turn input message: %w", inputMsgErr)
	}
	updated, updateErr := turn.Update().SetInputMessage(inputMsg).Save(ctx)
	if updateErr != nil {
		return nil, fmt.Errorf("set session turn input message: %w", updateErr)
	}
	return updated, nil
}

func (w *InvokeAgentTurnWorker) publishTurnUpdated(ctx context.Context, turn *ent.AgentTurn) error {
	event := rezai.AgentTurnUpdated{
		StartedAt:      turn.StartedAt,
		AgentSessionId: turn.AgentSessionID,
		AgentTurnId:    turn.ID,
		Status:         turn.Status,
		FinishReason:   turn.FinishReason,
	}
	return w.msgs.Publish(ctx, event)
}

func (w *InvokeAgentTurnWorker) invokeTurn(ctx context.Context, claim agentTurnClaim) (*rez.AiAgentInvocationResult, error) {
	return w.agents.InvokeAgentTurn(ctx, rez.InvokeAiAgentTurnParams{
		Session:           claim.session,
		Turn:              claim.turn,
		State:             claim.invocationState(),
		Input:             claim.input,
		ContinueFromState: len(claim.resumeMessages) > 0,
		OnChunk: func(chunk rez.AiAgentTurnChunk) {
			// A stopped attempt streams nothing more, even when the agent keeps producing output.
			if ctx.Err() != nil {
				return
			}
			chunkEvent := rezai.EventOnAgentTurnChunk{
				StartedAt:      claim.turn.StartedAt,
				AgentSessionId: claim.session.ID,
				AgentTurnId:    claim.turn.ID,
				Chunk:          chunk,
			}
			if msgErr := w.msgs.PublishEphemeral(ctx, chunkEvent); msgErr != nil {
				slog.WarnContext(ctx, "failed to publish agent turn chunk", "error", msgErr)
			}
		},
	})
}

// claimLeaseRemaining is how long the running turn's claim lasts unless its attempt renews it.
func (w *InvokeAgentTurnWorker) claimLeaseRemaining(turn *ent.AgentTurn, now time.Time) time.Duration {
	if turn.AttemptRenewedAt == nil {
		return 0
	}
	return turn.AttemptRenewedAt.Add(w.claimLease).Sub(now)
}

// watchClaim renews the attempt's claim every claimCheckInterval until ctx ends, and stops the attempt with
// errs.ErrAgentTurnAttemptEnded once the turn is no longer running under its claim. It catches an abort, a
// session deletion or a replacement whose signal to this worker was lost. A failed check keeps the attempt
// running; its lease outlasts several checks.
func (w *InvokeAgentTurnWorker) watchClaim(ctx context.Context, claim *agentTurnClaim, stop context.CancelCauseFunc) {
	ticker := time.NewTicker(w.claimCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		renewClaim := w.db.Client(ctx).AgentTurn.Update().
			Where(agtt.ID(claim.turn.ID), agtt.StatusEQ(agtt.StatusRunning), agtt.AttemptID(claim.attemptID)).
			SetAttemptRenewedAt(time.Now().UTC())
		renewed, renewErr := renewClaim.Save(ctx)
		if renewErr != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "renew agent turn claim", "error", renewErr)
			}
			continue
		}
		if renewed == 0 {
			stop(errs.ErrAgentTurnAttemptEnded)
			return
		}
	}
}

// invokeUntilStopped invokes the agent and returns its result, or, once ctx ends, waits stopGrace for the
// invocation to return and then abandons it with the reason ctx ended. A tool that ignores cancellation cannot
// hold the attempt open, and anything the abandoned invocation writes later is refused by the claim checks.
func (w *InvokeAgentTurnWorker) invokeUntilStopped(ctx context.Context, claim agentTurnClaim) (*rez.AiAgentInvocationResult, error) {
	type invocation struct {
		result *rez.AiAgentInvocationResult
		err    error
	}
	done := make(chan invocation, 1)
	go func() {
		result, invokeErr := w.invokeTurn(ctx, claim)
		done <- invocation{result: result, err: invokeErr}
	}()
	select {
	case returned := <-done:
		return returned.result, returned.err
	case <-ctx.Done():
	}
	grace := time.NewTimer(w.stopGrace)
	defer grace.Stop()
	select {
	case returned := <-done:
		return returned.result, returned.err
	case <-grace.C:
		return nil, fmt.Errorf("agent did not stop: %w", context.Cause(ctx))
	}
}

// saveInvocationResult records the attempt's result and offered tools on the turn and returns the turn as saved, or
// as found when the result no longer applies to it. A turn aborted during the attempt still gets the attempt's
// offered tools; its model calls were recorded as they returned. The result of an attempt whose claim was replaced
// is errAgentTurnAttemptReplaced.
func (w *InvokeAgentTurnWorker) saveInvocationResult(ctx context.Context, job *river.Job[jobs.InvokeAgentTurn], claim *agentTurnClaim, result *rez.AiAgentInvocationResult, usage rezai.TurnUsage, invokeErr error) (*ent.AgentTurn, error) {
	cleanupCancel := func() {}
	if ctx.Err() != nil {
		ctx, cleanupCancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	}
	defer cleanupCancel()

	saved, saveErr := ent.WithTxReturning(ctx, w.db, func(ctx context.Context, tx *ent.Client) (*ent.AgentTurn, error) {
		if lockErr := acquireAgentSessionTurnLock(ctx, w.db, job.Args.AgentSessionID); lockErr != nil {
			return nil, fmt.Errorf("acquire agent session lock: %w", lockErr)
		}

		// The session's lock serializes the result with abort and session deletion, and the turn's row lock with
		// the attempt's own progress writes.
		lockTurn := tx.AgentTurn.Query().
			Where(agtt.ID(job.Args.AgentTurnID)).
			ForUpdate()
		turn, lookupTurnErr := lockTurn.Only(ctx)
		if lookupTurnErr != nil {
			return nil, fmt.Errorf("reload agent turn: %w", lookupTurnErr)
		}

		if turn.AgentSessionID != job.Args.AgentSessionID {
			return nil, river.JobCancel(fmt.Errorf("invalid job turn session"))
		}
		if turn.RiverJobID != job.ID {
			return nil, river.JobCancel(fmt.Errorf("stale agent turn job"))
		}
		if claim != nil && (turn.AttemptID == nil || *turn.AttemptID != claim.attemptID) {
			return nil, errAgentTurnAttemptReplaced
		}

		inputUnavailable := errors.Is(invokeErr, errAgentTurnInputUnavailable)
		overBudget := w.refusedOverBudget(invokeErr)
		if invokeErr == nil && result != nil && result.Error == nil && result.FinishReason == aix.AgentFinishReasonAborted {
			// An invocation cut short is not a conclusion, whatever partial response it returned.
			invokeErr = fmt.Errorf("agent invocation was aborted")
		}
		isQueued := turn.Status == agtt.StatusQueued && claim == nil && invokeErr != nil && (job.Attempt >= job.MaxAttempts || inputUnavailable || overBudget)
		if turn.Status != agtt.StatusRunning && !isQueued {
			switch turn.Status {
			case agtt.StatusAborted:
				if claim == nil {
					return turn, nil
				}
				return w.addOfferedTools(tx, turn, usage).Save(ctx)
			case agtt.StatusCompleted, agtt.StatusFailed:
				return turn, nil
			}
			return nil, fmt.Errorf("agent turn is %s, expected running", turn.Status)
		}

		u := w.addOfferedTools(tx, turn, usage).
			SetFinishedAt(time.Now().UTC())

		setErrorFn := func(msg string, retryable bool) {
			var finishReason string
			if retryable && job.Attempt < job.MaxAttempts {
				u.SetStatus(agtt.StatusQueued)
				u.ClearFinishedAt()
			} else {
				finishReason = string(aix.AgentFinishReasonFailed)
				u.SetStatus(agtt.StatusFailed)
			}
			u.SetFinishReason(finishReason)
			u.SetError(msg)
		}

		if overBudget {
			setErrorFn(invokeErr.Error(), false)
			u.SetFinishReason(rezai.AgentTurnFinishReasonBudget)
		} else if claim != nil && claim.attempt.overBudget.Load() {
			// The turn used its own budget, which every later attempt would find used too.
			setErrorFn(errs.ErrAgentTurnBudgetUsed.Error(), false)
			u.SetFinishReason(rezai.AgentTurnFinishReasonTurnBudget)
		} else if invokeErr != nil {
			setErrorFn(invokeErr.Error(), !inputUnavailable)
		} else if result == nil {
			setErrorFn("agent returned no result", true)
		} else if result.Error != nil {
			// Running out of tool iterations is final; only a person's retry grants another allowance.
			setErrorFn(result.Error.Error(), !errors.Is(result.Error, ai.ErrMaxTurnsExceeded))
		} else {
			u.SetStatus(agtt.StatusCompleted)
			u.SetFinishReason(string(result.FinishReason))
			u.ClearError()
		}

		updated, updateErr := u.Save(ctx)
		if updateErr != nil {
			return nil, fmt.Errorf("save agent turn result: %w", updateErr)
		}
		// The attempt ended, whether the turn finished or waits for another attempt, so its reads still running
		// have no outcome to record.
		if interruptErr := w.attempts.interruptRunningReads(ctx, turn.ID, time.Now().UTC()); interruptErr != nil {
			return nil, fmt.Errorf("interrupt unfinished provider reads: %w", interruptErr)
		}

		if publishErr := w.publishTurnUpdated(ctx, updated); publishErr != nil {
			return nil, fmt.Errorf("publish agent turn update: %w", publishErr)
		}

		if result == nil || claim == nil {
			return updated, nil
		}

		// A failed attempt's state is the resume point Genkit committed; keep it for the turn's next attempt.
		// A failed output without state keeps what an earlier attempt saved.
		if updated.Status == agtt.StatusCompleted || len(result.State.Messages) > 0 {
			newMessages := claim.newOutputMessagesFromState(result.State.Messages)
			if replaceOutputErr := w.replaceTurnOutputMessages(ctx, turn, newMessages); replaceOutputErr != nil {
				return nil, replaceOutputErr
			}
		}

		if updated.Status != agtt.StatusCompleted {
			return updated, nil
		}

		if artifacts := result.State.Artifacts; len(artifacts) > 0 {
			upsertArtifacts := tx.AgentArtifact.
				MapCreateBulk(artifacts, func(ca *ent.AgentArtifactCreate, i int) {
					art := artifacts[i]
					ca.SetAgentSessionID(turn.AgentSessionID)
					ca.SetAgentTurnID(turn.ID)
					ca.SetLastAgentTurnID(turn.ID)
					ca.SetName(art.Name)
					ca.SetMetadata(art.Metadata)
					ca.SetParts(art.Parts)
				}).
				OnConflictColumns(agta.FieldTenantID, agta.FieldAgentSessionID, agta.FieldName).
				Update(func(u *ent.AgentArtifactUpsert) {
					u.UpdateLastAgentTurnID()
					u.UpdateMetadata()
					u.UpdateParts()
					u.UpdateUpdatedAt()
				})
			if artifactsErr := upsertArtifacts.Exec(ctx); artifactsErr != nil {
				return nil, fmt.Errorf("update agent artifacts: %w", artifactsErr)
			}
		}

		if updated.Status == agtt.StatusCompleted {
			ev := &rezai.EventOnAgentTurnFinished{
				AgentSessionId:       updated.AgentSessionID,
				AgentSessionMetadata: claim.session.Metadata,
				AgentTurnId:          updated.ID,
				FinishReason:         result.FinishReason,
				Response:             result.Response,
			}
			if publishErr := w.msgs.Publish(ctx, ev); publishErr != nil {
				return nil, fmt.Errorf("publish agent turn finished event: %w", publishErr)
			}
		}

		return updated, nil
	})
	if saveErr != nil {
		return nil, saveErr
	}
	if saved.Status == agtt.StatusAborted {
		return saved, river.JobCancel(fmt.Errorf("agent turn was aborted"))
	}
	return saved, nil
}

// addOfferedTools adds the tools the attempt offered to the turn's. The attempt's tokens and model calls are
// already on the turn: each call was recorded as it returned.
func (w *InvokeAgentTurnWorker) addOfferedTools(tx *ent.Client, turn *ent.AgentTurn, usage rezai.TurnUsage) *ent.AgentTurnUpdateOne {
	u := tx.AgentTurn.UpdateOne(turn)
	if len(usage.OfferedTools) > 0 {
		// A retried attempt resumes from the turn's kept messages, so the tools of earlier attempts stay with them.
		offered := slices.Concat(turn.OfferedTools, usage.OfferedTools)
		slices.Sort(offered)
		u.SetOfferedTools(slices.Compact(offered))
	}
	return u
}

// replaceTurnOutputMessages replaces the turn's messages other than its input message. A resumed attempt's
// state already holds the earlier attempt's messages, so appending would duplicate them.
func (w *InvokeAgentTurnWorker) replaceTurnOutputMessages(ctx context.Context, turn *ent.AgentTurn, messages []*ai.Message) error {
	return w.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		deleteOutput := tx.AgentMessage.Delete().
			Where(agtm.AgentSessionID(turn.AgentSessionID), agtm.AgentTurnID(turn.ID))
		if turn.InputMessageID != nil {
			deleteOutput.Where(agtm.IDNEQ(*turn.InputMessageID))
		}
		if _, deleteErr := deleteOutput.Exec(ctx); deleteErr != nil {
			return fmt.Errorf("delete previous agent turn messages: %w", deleteErr)
		}
		if len(messages) == 0 {
			return nil
		}

		sessMsgs := tx.AgentMessage.Query().
			Where(agtm.AgentSessionID(turn.AgentSessionID))
		nextSequence, sequenceErr := getNextAgentSessionMessageSequence(ctx, sessMsgs)
		if sequenceErr != nil {
			return sequenceErr
		}

		createMessages := tx.AgentMessage.MapCreateBulk(messages, func(cm *ent.AgentMessageCreate, i int) {
			msg := messages[i]
			cm.SetAgentSessionID(turn.AgentSessionID)
			cm.SetAgentTurnID(turn.ID)
			cm.SetSequence(nextSequence + i)
			cm.SetContent(msg.Content)
			cm.SetRole(agtm.Role(msg.Role))
			cm.SetMetadata(msg.Metadata)
		})
		if msgsErr := createMessages.Exec(ctx); msgsErr != nil {
			return fmt.Errorf("record agent messages: %w", msgsErr)
		}
		return nil
	})
}

// agentTranscriptRetention is how long a session's transcript is kept after its last turn finished, or after the
// session was created if it never ran a turn.
const agentTranscriptRetention = 90 * 24 * time.Hour

func (s *AiAgentSessionService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorkerFunc(s.pruneTranscripts),
	}
}

// pruneTranscripts prunes every session past retention, each under its own tenant. It runs as the system, since
// sessions span organizations.
func (s *AiAgentSessionService) pruneTranscripts(ctx context.Context, _ jobs.PruneAgentTranscripts) error {
	cutoff := time.Now().Add(-agentTranscriptRetention)
	var due []struct {
		ID       uuid.UUID `json:"id"`
		TenantID int       `json:"tenant_id"`
	}
	queryDue := s.db.Client(ctx).AgentSession.Query().
		Where(s.transcriptPruneDue(cutoff)).
		Select(agts.FieldID, agts.FieldTenantID)
	if scanErr := queryDue.Scan(ctx, &due); scanErr != nil {
		return fmt.Errorf("query sessions due for pruning: %w", scanErr)
	}
	var pruneErrs []error
	for _, sess := range due {
		tenantCtx := execution.NewTenantContext(ctx, sess.TenantID)
		if pruneErr := s.pruneTranscript(tenantCtx, sess.ID, cutoff); pruneErr != nil {
			pruneErrs = append(pruneErrs, fmt.Errorf("prune agent session %s: %w", sess.ID, pruneErr))
		}
	}
	return errors.Join(pruneErrs...)
}

// transcriptPruneDue matches unpruned sessions created before the cutoff with no turn queued, running or finished
// since.
func (s *AiAgentSessionService) transcriptPruneDue(cutoff time.Time) predicate.AgentSession {
	return agts.And(
		agts.TranscriptPrunedAtIsNil(),
		agts.CreatedAtLT(cutoff),
		agts.Not(agts.HasTurnsWith(agtt.Or(
			agtt.StatusIn(agtt.StatusQueued, agtt.StatusRunning),
			agtt.FinishedAtGTE(cutoff),
		))),
	)
}

// pruneTranscript removes the session's messages, artifacts and first prompt, and the items its provider reads
// cited. Its turns and provider read records stay. The session's turn lock keeps a turn from being requested
// while it is pruned.
func (s *AiAgentSessionService) pruneTranscript(ctx context.Context, sessionID uuid.UUID, cutoff time.Time) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		if lockErr := acquireAgentSessionTurnLock(ctx, s.db, sessionID); lockErr != nil {
			return fmt.Errorf("acquire agent session lock: %w", lockErr)
		}
		queryDue := tx.AgentSession.Query().
			Where(agts.ID(sessionID), s.transcriptPruneDue(cutoff))
		stillDue, dueErr := queryDue.Exist(ctx)
		if dueErr != nil {
			return fmt.Errorf("recheck session: %w", dueErr)
		}
		if !stillDue {
			return nil
		}

		return s.clearTranscript(ctx, sessionID, time.Now().UTC())
	})
}

// clearTranscript removes the session's messages, artifacts and first prompt, and the items its provider reads
// cited, and records when. The caller holds the session's turn lock.
func (s *AiAgentSessionService) clearTranscript(ctx context.Context, sessionID uuid.UUID, prunedAt time.Time) error {
	client := s.db.Client(ctx)
	if _, deleteErr := client.AgentMessage.Delete().Where(agtm.AgentSessionID(sessionID)).Exec(ctx); deleteErr != nil {
		return fmt.Errorf("delete messages: %w", deleteErr)
	}
	if _, deleteErr := client.AgentArtifact.Delete().Where(agta.AgentSessionID(sessionID)).Exec(ctx); deleteErr != nil {
		return fmt.Errorf("delete artifacts: %w", deleteErr)
	}
	clearHighlights := client.ProviderRead.Update().
		Where(provread.AgentSessionID(sessionID), provread.HighlightNotNil()).
		ClearHighlight().
		SetHighlightPrunedAt(prunedAt)
	if clearErr := clearHighlights.Exec(ctx); clearErr != nil {
		return fmt.Errorf("clear provider read highlights: %w", clearErr)
	}
	return client.AgentSession.UpdateOneID(sessionID).
		ClearInput().
		SetTranscriptPrunedAt(prunedAt).
		Exec(ctx)
}
