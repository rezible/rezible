package db

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	agtt "github.com/rezible/rezible/ent/agentturn"
	ler "github.com/rezible/rezible/ent/learningextractionrun"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/learnings"
	"github.com/rezible/rezible/pkg/messages"
	"github.com/rezible/rezible/pkg/situations"
)

// maxLearningExtractionAttempts is how many turns one evidence version of a run starts before it fails.
const maxLearningExtractionAttempts = 3

// LearningExtractionService runs the learning extractor over outcome evidence as it arrives and applies its
// validated decisions.
type LearningExtractionService struct {
	db         rez.Database
	clock      rez.Clock
	jobs       rez.JobService
	sessions   rez.AiAgentSessionService
	learnings  rez.OperationalLearningService
	outcomes   rez.OutcomeVerificationService
	situations rez.SituationService
	citations  *citationValidator
	attempts   agentTurnAttempts
}

var _ rez.LearningExtractionService = (*LearningExtractionService)(nil)

func NewLearningExtractionService(
	db rez.Database,
	clock rez.Clock,
	jobSvc rez.JobService,
	sessions rez.AiAgentSessionService,
	learnings rez.OperationalLearningService,
	outcomeVerifications rez.OutcomeVerificationService,
	situations rez.SituationService,
) *LearningExtractionService {
	return &LearningExtractionService{
		db:         db,
		clock:      clock,
		jobs:       jobSvc,
		sessions:   sessions,
		learnings:  learnings,
		outcomes:   outcomeVerifications,
		situations: situations,
		attempts:   agentTurnAttempts{db: db},
		citations:  newCitationValidator(db),
	}
}

func (s *LearningExtractionService) MessageHandlers() []rez.MessageEventHandler {
	return []rez.MessageEventHandler{
		messages.NewEventHandler("db.LearningExtractionService.onOutcomeVerificationChanged", func(ctx context.Context, ev *rez.EventOnOutcomeVerificationChanged) error {
			return s.requestVerificationExtraction(ctx, ev.OutcomeVerificationID, ev.EvaluatedAt)
		}),
		messages.NewEventHandler("db.LearningExtractionService.onSituationUpdated", func(ctx context.Context, ev *rez.EventOnSituationUpdated) error {
			return s.RequestLearningExtraction(ctx, rez.LearningExtractionSource{Kind: ler.SourceKindSituation, ID: ev.SituationID})
		}),
		messages.NewEventHandler("db.LearningExtractionService.onAgentTurnUpdated", s.onAgentTurnUpdated),
	}
}

func (s *LearningExtractionService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorkerFunc(s.startRun),
	}
}

func (s *LearningExtractionService) GetLearningExtractionRun(ctx context.Context, id uuid.UUID) (*ent.LearningExtractionRun, error) {
	return s.db.Client(ctx).LearningExtractionRun.Get(ctx, id)
}

// requestVerificationExtraction requests extraction for the verification's evidence at the announced watermark.
// A verification evaluated again since is announced again, and that announcement's run covers it.
func (s *LearningExtractionService) requestVerificationExtraction(ctx context.Context, verificationID uuid.UUID, watermark time.Time) error {
	queryVerification := s.db.Client(ctx).OutcomeVerification.Query().
		Where(ov.ID(verificationID), currentOutcome())
	verification, queryErr := queryVerification.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil
		}
		return fmt.Errorf("query outcome verification: %w", queryErr)
	}
	if verification.EvaluatedAt.After(watermark) {
		return nil
	}
	if requestErr := s.RequestLearningExtraction(ctx, rez.LearningExtractionSource{Kind: ler.SourceKindOutcomeVerification, ID: verificationID}); requestErr != nil {
		return requestErr
	}
	// A closed situation's evidence includes its outcomes, so the change is new evidence of the close too.
	if verification.SituationID == nil {
		return nil
	}
	return s.RequestLearningExtraction(ctx, rez.LearningExtractionSource{Kind: ler.SourceKindSituation, ID: *verification.SituationID})
}

// sourceVersion is the source's evidence version: its watermark and observation key. Nil when the source no
// longer exists or no longer has anything to learn from.
func (s *LearningExtractionService) sourceVersion(ctx context.Context, source rez.LearningExtractionSource) (*learningExtractionVersion, error) {
	switch source.Kind {
	case ler.SourceKindOutcomeVerification:
		queryVerification := s.db.Client(ctx).OutcomeVerification.Query().
			Where(ov.ID(source.ID), currentOutcome())
		verification, queryErr := queryVerification.Only(ctx)
		if queryErr != nil {
			if ent.IsNotFound(queryErr) {
				return nil, nil
			}
			return nil, fmt.Errorf("query outcome verification: %w", queryErr)
		}
		return &learningExtractionVersion{watermark: verification.EvaluatedAt, key: verification.ObservationKey}, nil
	case ler.SourceKindSituation:
		situation, learnable, loadErr := s.learnableSituation(ctx, source.ID)
		if loadErr != nil || !learnable {
			return nil, loadErr
		}
		listed, outcomesErr := s.outcomes.ListSituationOutcomes(ctx, situation.ID)
		if outcomesErr != nil {
			return nil, fmt.Errorf("list situation outcomes: %w", outcomesErr)
		}
		return s.situationVersion(situation, listed.Verifications), nil
	default:
		return nil, fmt.Errorf("%w: unknown learning extraction source %q", errs.ErrInvalidInput, source.Kind)
	}
}

// learningExtractionVersion is the version of a source's evidence a run is created for and prompted with.
type learningExtractionVersion struct {
	watermark time.Time
	key       string
}

// covers reports whether the run was created for this version.
func (v *learningExtractionVersion) covers(run *ent.LearningExtractionRun) bool {
	return v != nil && v.watermark.Equal(run.EvidenceWatermark) && v.key == run.ObservationKey
}

// restartIfStale reports whether the locked run's source moved past the evidence version it was created for, and
// then resets the run to the source's current version and enqueues it. A source left with nothing to learn from
// fails the run until new evidence arrives.
func (s *LearningExtractionService) restartIfStale(ctx context.Context, run *ent.LearningExtractionRun) (bool, error) {
	version, versionErr := s.sourceVersion(ctx, rez.LearningExtractionSource{Kind: run.SourceKind, ID: run.SourceID})
	if versionErr != nil {
		return false, versionErr
	}
	if version.covers(run) {
		return false, nil
	}
	if version == nil {
		failRun := s.db.Client(ctx).LearningExtractionRun.UpdateOne(run).
			SetStatus(ler.StatusFailed).
			SetError("the source no longer has evidence to learn from").
			ClearDeferredUntil()
		if failErr := failRun.Exec(ctx); failErr != nil {
			return true, fmt.Errorf("fail learning extraction run: %w", failErr)
		}
		return true, nil
	}
	return true, s.resetRun(ctx, run, version)
}

// resetRun resets the locked run in place to the evidence version, forgetting its earlier turn, decisions and
// attempts, and enqueues its start.
// A running run whose evidence went stale is reset only once its turn has ended (onAgentTurnUpdated). A completed
// run is reset by new evidence while the turn that recorded its decisions may still be finishing; the next turn
// does not run alongside it, because claimAgentTurn runs at most maxRunningNonReactiveAgentTurns (one) learning
// extractor turn of an organization at a time.
func (s *LearningExtractionService) resetRun(ctx context.Context, run *ent.LearningExtractionRun, version *learningExtractionVersion) error {
	reset := s.db.Client(ctx).LearningExtractionRun.UpdateOne(run).
		SetEvidenceWatermark(version.watermark).
		SetObservationKey(version.key).
		SetStatus(ler.StatusPending).
		ClearAgentTurnID().
		ClearError().
		ClearDeferredUntil().
		SetDecisionsJSON([]schematypes.LearningExtractionDecision{}).
		SetAttempts(0)
	if resetErr := reset.Exec(ctx); resetErr != nil {
		return fmt.Errorf("reset learning extraction run: %w", resetErr)
	}
	return s.enqueueRun(ctx, run.ID)
}

func (s *LearningExtractionService) enqueueRun(ctx context.Context, runID uuid.UUID) error {
	if _, insertErr := s.jobs.Insert(ctx, jobs.StartLearningExtraction{RunID: runID}, nil); insertErr != nil {
		return fmt.Errorf("insert start learning extraction job: %w", insertErr)
	}
	return nil
}

// RequestLearningExtraction creates the source's run, or resets it in place when the source's evidence changed and
// no turn is running. A running run is left alone, so one source never has two extractor turns at once; it
// restarts at the new version when its turn ends.
func (s *LearningExtractionService) RequestLearningExtraction(ctx context.Context, source rez.LearningExtractionSource) error {
	version, versionErr := s.sourceVersion(ctx, source)
	if versionErr != nil || version == nil {
		return versionErr
	}

	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		createRun := tx.LearningExtractionRun.Create().
			SetSourceKind(source.Kind).
			SetSourceID(source.ID).
			SetEvidenceWatermark(version.watermark).
			SetObservationKey(version.key).
			OnConflictColumns(ler.FieldTenantID, ler.FieldSourceKind, ler.FieldSourceID).
			DoNothing()
		// The source's existing run inserts nothing.
		if createErr := createRun.Exec(ctx); createErr != nil && !errors.Is(createErr, stdsql.ErrNoRows) {
			return fmt.Errorf("create learning extraction run: %w", createErr)
		}
		lockRun := tx.LearningExtractionRun.Query().
			Where(
				ler.SourceKindEQ(source.Kind),
				ler.SourceID(source.ID),
			).
			ForUpdate()
		run, lockErr := lockRun.Only(ctx)
		if lockErr != nil {
			return fmt.Errorf("lock learning extraction run: %w", lockErr)
		}
		if run.Status == ler.StatusRunning {
			return nil
		}
		// The version read before the lock may be older than the one a concurrent request reset the row to, so
		// the row is compared with the source as it is now.
		current, currentErr := s.sourceVersion(ctx, source)
		if currentErr != nil {
			return currentErr
		}
		if current != nil && !current.covers(run) {
			return s.resetRun(ctx, run, current)
		}
		// A pending run's start settles it, failing it when the source has nothing left to learn from.
		if run.Status != ler.StatusPending {
			return nil
		}
		return s.enqueueRun(ctx, run.ID)
	})
}

// learnableSituation loads the situation and reports whether its close gives something to learn from: it was
// closed rather than merged, and it had an investigation, a recorded action, an outcome verification or an
// expected mute. A candidate that expired or was dismissed with none of those teaches nothing.
func (s *LearningExtractionService) learnableSituation(ctx context.Context, situationID uuid.UUID) (*ent.Situation, bool, error) {
	situation, queryErr := s.db.Client(ctx).Situation.Get(ctx, situationID)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("query situation: %w", queryErr)
	}
	if !situations.ClosedUnmerged(situation) {
		return situation, false, nil
	}
	if situation.InvestigationID != nil || (situation.MuteReason != nil && *situation.MuteReason == sit.MuteReasonExpected) {
		return situation, true, nil
	}
	actions, actionsErr := s.situations.ListSituationActions(ctx, situationID)
	if actionsErr != nil {
		return nil, false, fmt.Errorf("list situation actions: %w", actionsErr)
	}
	if len(actions) > 0 {
		return situation, true, nil
	}
	listed, outcomesErr := s.outcomes.ListSituationOutcomes(ctx, situationID)
	if outcomesErr != nil {
		return nil, false, fmt.Errorf("list situation outcomes: %w", outcomesErr)
	}
	return situation, len(listed.Verifications) > 0, nil
}

// situationVersion is a closed situation's evidence version: its close and each outcome's evaluation, so an
// outcome whose verdict changed after the close is new evidence of it. Nil when it is open
// or merged.
func (s *LearningExtractionService) situationVersion(situation *ent.Situation, verifications []*ent.OutcomeVerification) *learningExtractionVersion {
	if !situations.ClosedUnmerged(situation) {
		return nil
	}
	version := &learningExtractionVersion{watermark: *situation.ClosedAt}
	if len(verifications) == 0 {
		version.key = learnings.ObservationKey(learnings.ClosedSituationObservationKind, []uuid.UUID{situation.ID})
		return version
	}
	evaluations := make([]string, len(verifications))
	for index, verification := range verifications {
		if verification.EvaluatedAt.After(version.watermark) {
			version.watermark = verification.EvaluatedAt
		}
		evaluations[index] = verification.ObservationKey + "@" + verification.EvaluatedAt.UTC().Format(time.RFC3339Nano)
	}
	version.key = learnings.CombinedObservationKey(evaluations)
	return version
}

// contextVersion is the evidence version of what the context loaded, which the prompt and the decisions' write
// rest on. Nil when the source no longer has anything to learn from.
func (s *LearningExtractionService) contextVersion(extraction *rez.LearningExtractionContext) *learningExtractionVersion {
	run := extraction.Run
	if run.SourceKind == ler.SourceKindOutcomeVerification {
		for _, verification := range extraction.Verifications {
			if verification.ID == run.SourceID {
				return &learningExtractionVersion{watermark: verification.EvaluatedAt, key: verification.ObservationKey}
			}
		}
		return nil
	}
	for _, loaded := range extraction.Situations {
		if loaded.Situation.ID == run.SourceID {
			return s.situationVersion(loaded.Situation, extraction.Verifications)
		}
	}
	return nil
}

// startRun starts the run's extractor session. A run whose agent's budget is used is deferred until it resets.
func (s *LearningExtractionService) startRun(ctx context.Context, args jobs.StartLearningExtraction) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// The row lock keeps a duplicate start, or a turn update of the run, from acting on the status read here.
		lockRun := tx.LearningExtractionRun.Query().
			Where(ler.ID(args.RunID)).
			ForUpdate()
		run, lockErr := lockRun.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return nil
			}
			return fmt.Errorf("lock learning extraction run: %w", lockErr)
		}
		if run.Status != ler.StatusPending && run.Status != ler.StatusDeferred {
			return nil
		}
		if run.Status == ler.StatusDeferred && run.DeferredUntil != nil && s.clock.Now().Before(*run.DeferredUntil) {
			return nil
		}
		// The prompt is built from the source's evidence as it is now, so a run created for an older version is
		// reset to the current one before it is prompted.
		if restarted, restartErr := s.restartIfStale(ctx, run); restarted || restartErr != nil {
			return restartErr
		}

		params := rez.CreateAiAgentSessionParams{
			AgentName: rezai.LearningExtractorAgentName,
			Input:     rezai.LearningExtractorSessionInput{RunID: run.ID},
		}
		session, createErr := s.sessions.CreateAgentSession(ctx, params)
		if createErr != nil {
			if s.overBudget(createErr) {
				return s.deferRun(ctx, run)
			}
			return fmt.Errorf("create learning extractor session: %w", createErr)
		}
		queryTurn := tx.AgentTurn.Query().
			Where(agtt.AgentSessionID(session.ID))
		turn, turnErr := queryTurn.Only(ctx)
		if turnErr != nil {
			return fmt.Errorf("query learning extractor turn: %w", turnErr)
		}
		return tx.LearningExtractionRun.UpdateOne(run).
			SetStatus(ler.StatusRunning).
			SetAgentTurnID(turn.ID).
			AddAttempts(1).
			ClearDeferredUntil().
			ClearError().
			Exec(ctx)
	})
}

func (s *LearningExtractionService) overBudget(cause error) bool {
	return errors.Is(cause, errs.ErrAgentTokenBudgetUsed) || errors.Is(cause, errs.ErrAgentClassTokenBudgetUsed)
}

// deferRun defers the locked run until the budget resets and schedules its start then. A deferred run made no
// decision: it starts again, unlike a failed one.
func (s *LearningExtractionService) deferRun(ctx context.Context, run *ent.LearningExtractionRun) error {
	budget, budgetErr := s.sessions.GetAgentTokenBudget(ctx)
	if budgetErr != nil {
		return fmt.Errorf("read agent token budget: %w", budgetErr)
	}
	resetsAt := budget.ResetsAt
	deferRun := s.db.Client(ctx).LearningExtractionRun.UpdateOne(run).
		SetStatus(ler.StatusDeferred).
		SetDeferredUntil(resetsAt).
		ClearError()
	if updateErr := deferRun.Exec(ctx); updateErr != nil {
		return fmt.Errorf("defer learning extraction run: %w", updateErr)
	}
	args := jobs.StartLearningExtraction{RunID: run.ID, DueAt: resetsAt}
	if _, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: resetsAt}); insertErr != nil {
		return fmt.Errorf("schedule deferred learning extraction: %w", insertErr)
	}
	slog.InfoContext(ctx, "learning extraction deferred until the budget resets", "learning_extraction_run_id", run.ID, "deferred_until", resetsAt)
	return nil
}

// onAgentTurnUpdated ends a running run whose turn ended without recording decisions. A run whose source moved
// past its evidence version restarts at the current one. A turn refused over budget defers it; any other end
// retries it until it has started maxLearningExtractionAttempts turns, then fails it.
func (s *LearningExtractionService) onAgentTurnUpdated(ctx context.Context, event *rezai.AgentTurnUpdated) error {
	if event.Status != agtt.StatusCompleted && event.Status != agtt.StatusFailed && event.Status != agtt.StatusAborted {
		return nil
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// The turn ending while its decisions are recorded would fail or defer a run the recording completes. The
		// run's row lock serializes the turn's end with the run's start and its recording, so each acts on the
		// status the last one wrote; it is the only lock taken here.
		lockRun := tx.LearningExtractionRun.Query().
			Where(ler.AgentTurnID(event.AgentTurnId)).
			ForUpdate()
		run, lockErr := lockRun.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return nil
			}
			return fmt.Errorf("lock learning extraction run of turn: %w", lockErr)
		}
		if run.Status != ler.StatusRunning {
			return nil
		}
		if restarted, restartErr := s.restartIfStale(ctx, run); restarted || restartErr != nil {
			return restartErr
		}
		if event.Status == agtt.StatusFailed && event.FinishReason == rezai.AgentTurnFinishReasonBudget {
			// The turn was refused when claimed, before it ran, so it uses none of the run's attempts.
			refund := tx.LearningExtractionRun.UpdateOne(run).
				SetAttempts(max(run.Attempts-1, 0))
			if refundErr := refund.Exec(ctx); refundErr != nil {
				return fmt.Errorf("refund learning extraction attempt: %w", refundErr)
			}
			return s.deferRun(ctx, run)
		}
		reason := "the extractor finished without recording decisions"
		switch event.Status {
		case agtt.StatusFailed:
			reason = "the extractor's turn failed"
			turn, turnErr := tx.AgentTurn.Get(ctx, event.AgentTurnId)
			if turnErr != nil {
				return fmt.Errorf("query learning extractor turn: %w", turnErr)
			}
			if turn.Error != nil && *turn.Error != "" {
				reason += ": " + *turn.Error
			}
		case agtt.StatusAborted:
			reason = "the extractor's turn was stopped"
		}
		if run.Attempts >= maxLearningExtractionAttempts {
			failRun := tx.LearningExtractionRun.UpdateOne(run).
				SetStatus(ler.StatusFailed).
				SetError(reason)
			if failErr := failRun.Exec(ctx); failErr != nil {
				return fmt.Errorf("fail learning extraction run: %w", failErr)
			}
			return nil
		}
		retryRun := tx.LearningExtractionRun.UpdateOne(run).
			SetStatus(ler.StatusPending).
			SetError(reason)
		if retryErr := retryRun.Exec(ctx); retryErr != nil {
			return fmt.Errorf("retry learning extraction run: %w", retryErr)
		}
		return s.enqueueRun(ctx, run.ID)
	})
}
