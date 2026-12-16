package db

import (
	"context"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	agtt "github.com/rezible/rezible/ent/agentturn"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	lc "github.com/rezible/rezible/ent/learningcontradiction"
	ler "github.com/rezible/rezible/ent/learningextractionrun"
	ol "github.com/rezible/rezible/ent/operationallearning"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	ri "github.com/rezible/rezible/ent/reviewitem"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	"github.com/rezible/rezible/ent/userauthsession"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/learnings"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type LearningExtractionServiceSuite struct {
	dbTestSuite
}

func TestLearningExtractionServiceSuite(t *testing.T) {
	suite.Run(t, &LearningExtractionServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// learningExtractionServiceFixture extracts learnings from the outcome fixture's evidence. Its extractor's decisions are stated
// directly, as the extractor's tool states them.
type learningExtractionServiceFixture struct {
	*outcomeVerificationServiceFixture
	service   *LearningExtractionService
	learnings *OperationalLearningService
	jobs      rez.JobService
	// starts are the run starts scheduled, in order, with their insert options.
	starts    []jobs.StartLearningExtraction
	startOpts []*river.InsertOpts
}

// newLearningExtractionServiceFixture extracts learnings from a new outcome fixture's evidence, through a real
// sessions service.
func (s *LearningExtractionServiceSuite) newLearningExtractionServiceFixture(ctx context.Context, tdb rez.Database) *learningExtractionServiceFixture {
	o := s.newOutcomeVerificationServiceFixture(ctx, tdb)
	f := &learningExtractionServiceFixture{outcomeVerificationServiceFixture: o}
	jobID := int64(0)
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			if start, isStart := args.(jobs.StartLearningExtraction); isStart {
				f.starts = append(f.starts, start)
				f.startOpts = append(f.startOpts, opts)
			}
			jobID++
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{ID: jobID}}, nil
		}).
		Maybe()
	f.jobs = jobService
	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	sessions, sessionsErr := NewAiAgentSessionService(tdb, jobService, messageQueue)
	s.Require().NoError(sessionsErr)
	f.learnings = NewOperationalLearningService(tdb, o.watches.clock, &KnowledgeGraphQueryService{db: tdb})
	f.useSessions(sessions)
	return f
}

// useSessions extracts through the sessions service given.
func (f *learningExtractionServiceFixture) useSessions(sessions rez.AiAgentSessionService) {
	f.service = NewLearningExtractionService(f.watches.tdb, f.watches.clock, f.jobs, sessions, f.learnings, f.outcomes, f.situation.situations)
}

// request requests extraction from the source and returns its newest run.
func (f *learningExtractionServiceFixture) request(ctx context.Context, kind ler.SourceKind, id uuid.UUID) *ent.LearningExtractionRun {
	require := f.watches.s.Require()
	require.NoError(f.service.RequestLearningExtraction(ctx, rez.LearningExtractionSource{Kind: kind, ID: id}))
	queryRun := f.watches.tdb.Client(ctx).LearningExtractionRun.Query().
		Where(ler.SourceKindEQ(kind), ler.SourceID(id)).
		Order(ent.Desc(ler.FieldEvidenceWatermark))
	run, queryErr := queryRun.First(ctx)
	require.NoError(queryErr)
	return run
}

// start runs the run's scheduled start and returns the run.
func (f *learningExtractionServiceFixture) start(ctx context.Context, run *ent.LearningExtractionRun) *ent.LearningExtractionRun {
	require := f.watches.s.Require()
	require.NoError(f.service.startRun(ctx, jobs.StartLearningExtraction{RunID: run.ID}))
	started, getErr := f.service.GetLearningExtractionRun(ctx, run.ID)
	require.NoError(getErr)
	return started
}

// record records the decisions as the run's extractor turn, claiming the turn for an attempt as the turn worker
// does when the turn is still queued.
func (f *learningExtractionServiceFixture) record(ctx context.Context, run *ent.LearningExtractionRun, decisions ...rez.LearningExtractionDecisionParams) ([]schematypes.LearningExtractionDecision, error) {
	require := f.watches.s.Require()
	require.NotNil(run.AgentTurnID, "the run is started")
	turn, turnErr := f.service.db.Client(ctx).AgentTurn.Get(ctx, *run.AgentTurnID)
	require.NoError(turnErr)
	if turn.Status == agtt.StatusQueued {
		claimTurn := turn.Update().
			SetStatus(agtt.StatusRunning).
			SetAttemptID(uuid.New())
		var claimErr error
		turn, claimErr = claimTurn.Save(ctx)
		require.NoError(claimErr)
	}
	attemptID := uuid.Nil
	if turn.AttemptID != nil {
		attemptID = *turn.AttemptID
	}
	params := rez.RecordLearningExtractionDecisionsParams{RunID: run.ID, TurnID: turn.ID, AttemptID: attemptID, Decisions: decisions}
	return f.service.RecordLearningExtractionDecisions(ctx, params)
}

func (f *learningExtractionServiceFixture) reload(ctx context.Context, run *ent.LearningExtractionRun) *ent.LearningExtractionRun {
	reloaded, getErr := f.service.GetLearningExtractionRun(ctx, run.ID)
	f.watches.s.Require().NoError(getErr)
	return reloaded
}

func (f *learningExtractionServiceFixture) learning(ctx context.Context, id uuid.UUID) *ent.OperationalLearning {
	learning, getErr := f.learnings.GetOperationalLearning(ctx, id)
	f.watches.s.Require().NoError(getErr)
	return learning
}

// bucketRead is the read of the watch's first assessed bucket, which the situation's outputs can cite.
func (f *learningExtractionServiceFixture) bucketRead(ctx context.Context) uuid.UUID {
	for _, bucket := range f.watches.buckets(ctx, f.watch, wcr.PhaseEvaluation) {
		if bucket.ProviderReadID != nil {
			return *bucket.ProviderReadID
		}
	}
	f.watches.s.FailNow("the watch has no bucket read")
	return uuid.Nil
}

func (s *LearningExtractionServiceSuite) TestLearningExtractedFromAWatchedRecoveryCountsItsObservationOnce() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newLearningExtractionServiceFixture(ctx, tdb)
	rollback := f.rollBack(ctx)
	verification := f.verify(ctx)
	s.Require().Equal(ov.RecoveryVerdictRecovered, verification.RecoveryVerdict)

	run := f.request(ctx, ler.SourceKindOutcomeVerification, verification.ID)
	s.Equal(ler.StatusPending, run.Status)
	s.Equal(verification.ObservationKey, run.ObservationKey)
	s.True(verification.EvaluatedAt.Equal(run.EvidenceWatermark))
	again := f.request(ctx, ler.SourceKindOutcomeVerification, verification.ID)
	s.Equal(run.ID, again.ID, "the same evidence gets one run")
	s.Require().Len(f.starts, 2)
	s.Equal(run.ID, f.starts[0].RunID)

	run = f.start(ctx, run)
	s.Equal(ler.StatusRunning, run.Status)
	s.Require().NotNil(run.AgentTurnID)
	turn := f.watches.tdb.Client(ctx).AgentTurn.Query().Where(agtt.ID(*run.AgentTurnID)).WithAgentSession().OnlyX(ctx)
	s.Equal(rezai.LearningExtractorAgentName, turn.Edges.AgentSession.AgentName)
	s.Equal(ler.StatusRunning, f.start(ctx, run).Status, "a running run is not started again")

	extraction, contextErr := f.service.GetLearningExtractionContext(ctx, run.ID)
	s.Require().NoError(contextErr)
	checkoutID := f.watches.serviceID(ctx, "checkout")
	s.Require().Len(extraction.WatchedServices, 1)
	s.Equal(checkoutID, extraction.WatchedServices[0].ID)
	s.Require().Len(extraction.Actions, 1)
	s.Equal(&rollback.ID, extraction.Actions[0].ChangePointID)

	resolution := rez.LearningExtractionDecisionParams{
		Action:      schematypes.LearningExtractionActionNew,
		Kind:        ol.KindVerifiedResolution,
		Origin:      ol.OriginObserved,
		Body:        "Rolling back checkout restored its error rate after the flags rollout.",
		Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		EvidenceIDs: []uuid.UUID{f.bucketRead(ctx), rollback.ID},
	}
	records, recordErr := f.record(ctx, run, resolution)
	s.Require().NoError(recordErr)
	s.Require().Len(records, 1)
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome)
	s.Zero(f.watches.tdb.Client(ctx).ReviewItem.Query().CountX(ctx), "a routine learning is not sent to review")

	learning := f.learning(ctx, *records[0].LearningID)
	s.Equal(ol.OriginObserved, learning.Origin)
	s.Equal(1, learning.CorroborationCount)
	s.Require().Len(learning.Edges.Evidence, 1)
	s.Equal(verification.ObservationKey, learning.Edges.Evidence[0].ObservationKey)
	s.Equal(&f.watch.ID, learning.Edges.Evidence[0].WatchID)
	s.Equal([]uuid.UUID{f.bucketRead(ctx)}, learning.Edges.Evidence[0].CitedProviderReadIds, "the cited read stays with the observation")
	s.Equal([]uuid.UUID{rollback.ID}, learning.Edges.Evidence[0].CitedChangePointIds)

	completed, getErr := f.service.GetLearningExtractionRun(ctx, run.ID)
	s.Require().NoError(getErr)
	s.Equal(ler.StatusCompleted, completed.Status)
	s.Len(completed.DecisionsJSON, 1)
	_, againErr := f.record(ctx, run, resolution)
	s.Require().ErrorIs(againErr, errs.ErrConflict, "a run records its decisions once")

	// The situation's close reaches the same watch through the situation, and its closer's note is evidence of
	// its own.
	f.situation.clock.Set(s.changesAt(100))
	closing := rez.CloseSituationParams{Note: "The rollback fixed it; the flags rollout broke checkout."}
	_, closeErr := f.situation.situations.CloseSituation(f.responder(ctx), f.observed.ID, closing)
	s.Require().NoError(closeErr)
	closedRun := f.start(ctx, f.request(ctx, ler.SourceKindSituation, f.observed.ID))
	s.NotEqual(run.ID, closedRun.ID)

	uncited := rez.LearningExtractionDecisionParams{Action: schematypes.LearningExtractionActionReinforce, TargetLearningID: &learning.ID}
	_, uncitedErr := f.record(ctx, closedRun, uncited)
	s.Require().ErrorIs(uncitedErr, errs.ErrInvalidInput, "a reinforcement cites the observations it rests on")
	reinforce := uncited
	reinforce.EvidenceIDs = []uuid.UUID{f.bucketRead(ctx)}
	duplicate := resolution
	duplicate.EvidenceIDs = append(duplicate.EvidenceIDs, f.observed.ID)
	closedRecords, closedErr := f.record(ctx, closedRun, reinforce, duplicate)
	s.Require().NoError(closedErr)
	s.Equal(schematypes.LearningExtractionAlreadyRecorded, closedRecords[0].Outcome, "the watch counts once whichever source reaches it")
	s.Equal(schematypes.LearningExtractionAlreadyRecorded, closedRecords[1].Outcome, "the same observation creates no duplicate")
	s.Equal(&learning.ID, closedRecords[1].LearningID)
	unchanged := f.learning(ctx, learning.ID)
	s.Equal(1, unchanged.CorroborationCount, "the observation counts once")
	s.Len(unchanged.Edges.Evidence, 1, "a duplicate adds nothing, not even the close's note")
	s.Equal(1, f.watches.tdb.Client(ctx).OperationalLearning.Query().CountX(ctx))
}

// TestLearningExtractionRestartsAClosedSituationRunWhoseOutcomeChanged closes the situation before its watch's
// recovery is verified, so the verification is new evidence of the close.
func (s *LearningExtractionServiceSuite) TestLearningExtractionRestartsAClosedSituationRunWhoseOutcomeChanged() {
	closeUnverified := func() (context.Context, *learningExtractionServiceFixture) {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newLearningExtractionServiceFixture(ctx, tdb)
		f.rollBack(ctx)
		f.situation.clock.Set(s.changesAt(80))
		_, closeErr := f.situation.situations.CloseSituation(f.responder(ctx), f.observed.ID, rez.CloseSituationParams{})
		s.Require().NoError(closeErr)
		return ctx, f
	}

	s.Run("new evidence resets a run that is not running in place", func() {
		ctx, f := closeUnverified()
		pending := f.request(ctx, ler.SourceKindSituation, f.observed.ID)
		verified := f.verify(ctx)
		reset := f.request(ctx, ler.SourceKindSituation, f.observed.ID)
		s.Equal(pending.ID, reset.ID, "a source has one run")
		s.Equal(ler.StatusPending, reset.Status)
		s.True(verified.EvaluatedAt.Equal(reset.EvidenceWatermark))
		s.NotEqual(pending.ObservationKey, reset.ObservationKey)
	})

	s.Run("new evidence resets a failed run", func() {
		ctx, f := closeUnverified()
		failed := f.request(ctx, ler.SourceKindSituation, f.observed.ID)
		f.watches.tdb.Client(ctx).LearningExtractionRun.UpdateOne(failed).
			SetStatus(ler.StatusFailed).SetError("the extractor's turn failed").SetAttempts(3).ExecX(ctx)
		f.verify(ctx)
		reset := f.request(ctx, ler.SourceKindSituation, f.observed.ID)
		s.Equal(failed.ID, reset.ID)
		s.Equal(ler.StatusPending, reset.Status)
		s.Nil(reset.Error)
		s.Zero(reset.Attempts)
		s.Equal(reset.ID, f.starts[len(f.starts)-1].RunID)
	})

	s.Run("a turn ending after its evidence changed restarts the run at the new evidence", func() {
		ctx, f := closeUnverified()
		running := f.start(ctx, f.request(ctx, ler.SourceKindSituation, f.observed.ID))
		s.Require().Equal(ler.StatusRunning, running.Status)
		verified := f.verify(ctx)
		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *running.AgentTurnID, Status: agtt.StatusCompleted}
		s.Require().NoError(f.service.onAgentTurnUpdated(ctx, event))
		restarted := f.reload(ctx, running)
		s.Equal(ler.StatusPending, restarted.Status)
		s.Nil(restarted.AgentTurnID)
		s.Zero(restarted.Attempts)
		s.True(verified.EvaluatedAt.Equal(restarted.EvidenceWatermark))
		s.Equal(running.ID, f.starts[len(f.starts)-1].RunID)
	})

	s.Run("a run is never prompted with evidence that changed", func() {
		ctx, f := closeUnverified()
		pending := f.request(ctx, ler.SourceKindSituation, f.observed.ID)
		verified := f.verify(ctx)
		restarted := f.start(ctx, pending)
		s.Equal(ler.StatusPending, restarted.Status)
		s.Nil(restarted.AgentTurnID)
		s.True(verified.EvaluatedAt.Equal(restarted.EvidenceWatermark), "the run moves to the current evidence")
		s.Equal(pending.ID, f.starts[len(f.starts)-1].RunID, "and is enqueued again")
	})

	s.Run("decisions for evidence that changed are not applied", func() {
		ctx, f := closeUnverified()
		closed := f.start(ctx, f.request(ctx, ler.SourceKindSituation, f.observed.ID))
		s.Require().Equal(ler.StatusRunning, closed.Status)
		verified := f.verify(ctx)
		s.Require().NoError(f.service.requestVerificationExtraction(ctx, verified.ID, verified.EvaluatedAt))
		running := f.reload(ctx, closed)
		s.Equal(ler.StatusRunning, running.Status, "new evidence leaves a running run alone")
		s.Equal(closed.AgentTurnID, running.AgentTurnID)
		s.True(closed.EvidenceWatermark.Equal(running.EvidenceWatermark))

		startsOf := func() int {
			count := 0
			for _, start := range f.starts {
				if start.RunID == closed.ID {
					count++
				}
			}
			return count
		}
		startsBefore := startsOf()

		_, staleErr := f.record(ctx, closed, rez.LearningExtractionDecisionParams{
			Action:      schematypes.LearningExtractionActionNew,
			Kind:        ol.KindCaveat,
			Origin:      ol.OriginInferred,
			Body:        "Checkout's errors stayed unexplained.",
			Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: new(f.watches.serviceID(ctx, "checkout"))}},
			EvidenceIDs: []uuid.UUID{f.observed.ID},
		})
		s.Require().ErrorIs(staleErr, errs.ErrConflict, "a verification after the close is new evidence of it")
		s.Zero(f.watches.tdb.Client(ctx).OperationalLearning.Query().CountX(ctx))
		s.Equal(startsBefore, startsOf(), "a rejected recording enqueues nothing")
		rejected := f.reload(ctx, closed)
		s.Equal(ler.StatusRunning, rejected.Status, "the run waits for its turn to end")
		s.Equal(closed.AgentTurnID, rejected.AgentTurnID)
		s.True(closed.EvidenceWatermark.Equal(rejected.EvidenceWatermark))

		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *closed.AgentTurnID, Status: agtt.StatusCompleted}
		s.Require().NoError(f.service.onAgentTurnUpdated(ctx, event))
		restarted := f.reload(ctx, closed)
		s.Equal(ler.StatusPending, restarted.Status)
		s.Nil(restarted.AgentTurnID)
		s.Empty(restarted.DecisionsJSON)
		s.True(verified.EvaluatedAt.Equal(restarted.EvidenceWatermark))
		s.Equal(startsBefore+1, startsOf(), "the turn's end enqueues the restart once")

		s.Require().NoError(f.service.onAgentTurnUpdated(ctx, event))
		s.Equal(startsBefore+1, startsOf(), "a replayed end enqueues nothing")

		next := f.start(ctx, restarted)
		s.Equal(ler.StatusRunning, next.Status)
		s.NotEqual(closed.AgentTurnID, next.AgentTurnID)
		s.Equal(1, next.Attempts)
	})
}

// TestLearningExtractionJudgesEachDecisionByWhatItCites closes a situation with a recorded rollback whose measured
// recovery sits beside a stated outcome that did not recover, so one extraction holds both.
func (s *LearningExtractionServiceSuite) TestLearningExtractionJudgesEachDecisionByWhatItCites() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newLearningExtractionServiceFixture(ctx, tdb)
	f.rollBack(ctx)
	s.Require().Equal(ov.RecoveryVerdictRecovered, f.verify(ctx).RecoveryVerdict)
	f.watches.deploy(ctx, "p-1", "payments", nil)
	paymentsID := f.watches.serviceID(ctx, "payments")
	// The outcome service states no outcome beside a measured one; the row stands for a second outcome of the
	// situation, as a merge or a second watch would bring.
	f.watches.tdb.Client(ctx).OutcomeVerification.Create().
		SetSituationID(f.observed.ID).
		SetObservationKey("stated:" + f.observed.ID.String()).
		SetRecoveryVerdict(ov.RecoveryVerdictUnchangedOrWorse).
		SetEvaluatedAt(s.changesAt(95)).
		ExecX(ctx)
	f.situation.clock.Set(s.changesAt(100))
	_, closeErr := f.situation.situations.CloseSituation(f.responder(ctx), f.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	run := f.start(ctx, f.request(ctx, ler.SourceKindSituation, f.observed.ID))

	checkoutID := f.watches.serviceID(ctx, "checkout")
	resolution := rez.LearningExtractionDecisionParams{
		Action:      schematypes.LearningExtractionActionNew,
		Kind:        ol.KindVerifiedResolution,
		Origin:      ol.OriginInferred,
		Body:        "Rolling checkout back restored its error rate.",
		Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		EvidenceIDs: []uuid.UUID{f.bucketRead(ctx)},
	}
	cases := map[string]func(d *rez.LearningExtractionDecisionParams){
		"a verified resolution resting on the outcome that did not recover": func(d *rez.LearningExtractionDecisionParams) {
			d.EvidenceIDs = []uuid.UUID{f.observed.ID}
		},
		"a verified resolution citing the outcome that did not recover beside the recovery": func(d *rez.LearningExtractionDecisionParams) {
			d.EvidenceIDs = append(d.EvidenceIDs, f.observed.ID)
		},
	}
	for name, change := range cases {
		s.Run(name, func() {
			invalid := resolution
			change(&invalid)
			_, recordErr := f.record(ctx, run, invalid)
			s.Require().ErrorIs(recordErr, errs.ErrInvalidInput)
		})
	}

	// A learning about payments is not about the checkout watch.
	aboutPayments := rez.CreateOperationalLearningParams{
		OperationalLearningContent: rez.OperationalLearningContent{
			Kind:     ol.KindCaveat,
			Body:     "Payments deployments can slow authorizations.",
			Subjects: []rez.OperationalLearningSubjectRef{{EntityID: &paymentsID}},
		},
		Origin: ol.OriginHuman,
	}
	paymentsLearning, createErr := f.learnings.CreateOperationalLearning(f.responder(ctx), aboutPayments)
	s.Require().NoError(createErr)
	wrongTarget := rez.LearningExtractionDecisionParams{
		Action:           schematypes.LearningExtractionActionReinforce,
		TargetLearningID: &paymentsLearning.ID,
		EvidenceIDs:      []uuid.UUID{f.bucketRead(ctx)},
	}
	_, wrongErr := f.record(ctx, run, wrongTarget)
	s.Require().ErrorIs(wrongErr, errs.ErrInvalidInput, "the checkout watch does not support a learning about payments")

	records, recordErr := f.record(ctx, run, resolution)
	s.Require().NoError(recordErr)
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome, "the recovery of a situation with an action alone supports the resolution")
	s.Nil(f.learning(ctx, *records[0].LearningID).ConfirmedAt, "a verified resolution waits for a person's confirmation")
}

// TestAVerifiedResolutionRestsOnTheActionsOfTheSituationsAnOutcomeBelongsTo verifies the watch's recovery without
// a situation, as when a situation observes the watch only after its outcome is verified or takes it in a merge.
func (s *LearningExtractionServiceSuite) TestAVerifiedResolutionRestsOnTheActionsOfTheSituationsAnOutcomeBelongsTo() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newLearningExtractionServiceFixture(ctx, tdb)
	f.rollBack(ctx)
	verification := f.verify(ctx)
	s.Require().Equal(ov.RecoveryVerdictRecovered, verification.RecoveryVerdict)
	client := f.watches.tdb.Client(ctx)
	client.OutcomeVerification.UpdateOne(verification).ClearSituationID().ExecX(ctx)

	checkoutID := f.watches.serviceID(ctx, "checkout")
	resolution := rez.LearningExtractionDecisionParams{
		Action:      schematypes.LearningExtractionActionNew,
		Kind:        ol.KindVerifiedResolution,
		Origin:      ol.OriginObserved,
		Body:        "Checkout's error rate recovered after the rollback.",
		Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		EvidenceIDs: []uuid.UUID{f.bucketRead(ctx)},
	}

	unowned := f.start(ctx, f.request(ctx, ler.SourceKindOutcomeVerification, verification.ID))
	_, unownedErr := f.record(ctx, unowned, resolution)
	s.Require().ErrorIs(unownedErr, errs.ErrInvalidInput, "an outcome no situation owns rests on no situation's actions")

	f.situation.clock.Set(s.changesAt(100))
	_, closeErr := f.situation.situations.CloseSituation(f.responder(ctx), f.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	closed := f.start(ctx, f.request(ctx, ler.SourceKindSituation, f.observed.ID))
	records, recordErr := f.record(ctx, closed, resolution)
	s.Require().NoError(recordErr, "the situation observing the watch owns its outcome and its rollback")
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome)
}

func (s *LearningExtractionServiceSuite) TestLearningExtractionRejectsDecisionsItsEvidenceDoesNotSupport() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newLearningExtractionServiceFixture(ctx, tdb)
	verification := f.verify(ctx)
	s.Require().Equal(ov.RecoveryVerdictRecovered, verification.RecoveryVerdict)
	run := f.start(ctx, f.request(ctx, ler.SourceKindOutcomeVerification, verification.ID))

	checkoutID := f.watches.serviceID(ctx, "checkout")
	outsider := uuid.New()
	valid := rez.LearningExtractionDecisionParams{
		Action:      schematypes.LearningExtractionActionNew,
		Kind:        ol.KindFailurePattern,
		Origin:      ol.OriginObserved,
		Body:        "Checkout's error rate rose after deployment d-1.",
		Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		EvidenceIDs: []uuid.UUID{f.bucketRead(ctx)},
	}
	cases := map[string]func(d *rez.LearningExtractionDecisionParams){
		"a verified resolution without a recorded action": func(d *rez.LearningExtractionDecisionParams) { d.Kind = ol.KindVerifiedResolution },
		"expected behaviour without expected mutes":       func(d *rez.LearningExtractionDecisionParams) { d.Kind = ol.KindExpectedBehavior },
		"a subject outside the outcome's scope": func(d *rez.LearningExtractionDecisionParams) {
			d.Subjects = []rez.OperationalLearningSubjectRef{{EntityID: &outsider}}
		},
		"no concrete evidence":         func(d *rez.LearningExtractionDecisionParams) { d.EvidenceIDs = nil },
		"evidence outside the outcome": func(d *rez.LearningExtractionDecisionParams) { d.EvidenceIDs = []uuid.UUID{uuid.New()} },
		"a human origin":               func(d *rez.LearningExtractionDecisionParams) { d.Origin = ol.OriginHuman },
	}
	for name, change := range cases {
		s.Run(name, func() {
			invalid := valid
			change(&invalid)
			_, recordErr := f.record(ctx, run, valid, invalid)
			s.Require().ErrorIs(recordErr, errs.ErrInvalidInput)
		})
	}
	s.Zero(f.watches.tdb.Client(ctx).OperationalLearning.Query().CountX(ctx), "an invalid decision records none of them")
	unchanged, getErr := f.service.GetLearningExtractionRun(ctx, run.ID)
	s.Require().NoError(getErr)
	s.Equal(ler.StatusRunning, unchanged.Status)

	records, recordErr := f.record(ctx, run, valid)
	s.Require().NoError(recordErr)
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome)
}

func (s *LearningExtractionServiceSuite) TestLearningContradictionDisputesWithoutChangingTheLearning() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newLearningExtractionServiceFixture(ctx, tdb)
	checkoutID := f.watches.serviceID(ctx, "checkout")
	stated := rez.CreateOperationalLearningParams{
		OperationalLearningContent: rez.OperationalLearningContent{
			Kind:     ol.KindExpectedBehavior,
			Body:     "Checkout's error rate never rises after a deployment.",
			Subjects: []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		},
		Origin: ol.OriginHuman,
	}
	confirmed, createErr := f.learnings.CreateOperationalLearning(f.responder(ctx), stated)
	s.Require().NoError(createErr)
	s.Require().NotNil(confirmed.ConfirmedAt)

	verification := f.verify(ctx)
	run := f.start(ctx, f.request(ctx, ler.SourceKindOutcomeVerification, verification.ID))
	contradict := rez.LearningExtractionDecisionParams{
		Action:           schematypes.LearningExtractionActionContradict,
		TargetLearningID: &confirmed.ID,
		Rationale:        "The error rate rose from 2% to 8% after deployment d-1.",
		ProposedBody:     "Checkout's error rate can rise after a deployment.",
		EvidenceIDs:      []uuid.UUID{f.bucketRead(ctx)},
	}
	records, recordErr := f.record(ctx, run, contradict)
	s.Require().NoError(recordErr)
	s.Equal(schematypes.LearningExtractionContradicted, records[0].Outcome)

	disputed := f.learning(ctx, confirmed.ID)
	s.Require().NotNil(disputed.DisputedAt)
	s.Equal(confirmed.Body, disputed.Body)
	s.Equal(ol.StatusActive, disputed.Status)
	s.True(confirmed.ConfirmedAt.Equal(*disputed.ConfirmedAt), "a dispute keeps the confirmation")
	s.Require().Len(disputed.Edges.Contradictions, 1)
	contradiction := disputed.Edges.Contradictions[0]
	s.True(learnings.ContradictionOpen(disputed.DisputedAt, contradiction.CreatedAt))
	s.Equal([]string{verification.ObservationKey}, contradiction.ObservationKeys)
	s.Require().Len(disputed.Edges.ReviewItems, 1, "contradicting a confirmed learning opens its review")
	review := disputed.Edges.ReviewItems[0]

	f.situation.clock.Set(s.changesAt(100))
	_, closeErr := f.situation.situations.CloseSituation(f.responder(ctx), f.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	replay := f.start(ctx, f.request(ctx, ler.SourceKindSituation, f.observed.ID))
	viaSituation := contradict
	viaSituation.EvidenceIDs = []uuid.UUID{f.observed.ID}
	replayed, replayErr := f.record(ctx, replay, viaSituation)
	s.Require().NoError(replayErr)
	s.Equal(schematypes.LearningExtractionAlreadyRecorded, replayed[0].Outcome)
	s.Equal(1, f.watches.tdb.Client(ctx).LearningContradiction.Query().Where(lc.OperationalLearningID(confirmed.ID)).CountX(ctx),
		"replaying the observation adds no contradiction")

	reconfirmed, confirmErr := f.learnings.ConfirmOperationalLearning(f.responder(ctx), confirmed.ID)
	s.Require().NoError(confirmErr)
	s.Nil(reconfirmed.DisputedAt, "confirming ends the dispute")
	s.False(learnings.ContradictionOpen(reconfirmed.DisputedAt, contradiction.CreatedAt))
	resolved := f.watches.tdb.Client(ctx).ReviewItem.Query().
		Where(ri.ID(review.ID)).
		OnlyX(ctx)
	s.Equal(ri.StatusResolved, resolved.Status, "confirming from the learning's page resolves its review")
	s.NotNil(resolved.ResolvedByUserID)
}

func (s *LearningExtractionServiceSuite) TestLearningExtractionOverBudgetIsDeferredNotFailed() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newLearningExtractionServiceFixture(ctx, tdb)
	resetsAt := f.watches.clock.Now().Add(24 * time.Hour).UTC()
	sessions := mocks.NewMockAiAgentSessionService(s.T())
	sessions.EXPECT().
		CreateAgentSession(mock.Anything, mock.Anything).
		Return(nil, errs.ErrAgentClassTokenBudgetUsed)
	sessions.EXPECT().
		GetAgentTokenBudget(mock.Anything).
		Return(&rez.AgentTokenBudget{ResetsAt: resetsAt}, nil)
	f.useSessions(sessions)

	run := f.start(ctx, f.request(ctx, ler.SourceKindOutcomeVerification, f.verify(ctx).ID))
	s.Equal(ler.StatusDeferred, run.Status)
	s.Require().NotNil(run.DeferredUntil)
	s.True(resetsAt.Equal(*run.DeferredUntil))
	s.Require().Len(f.starts, 2)
	s.Equal(jobs.StartLearningExtraction{RunID: run.ID, DueAt: resetsAt}, f.starts[1])
	s.True(resetsAt.Equal(f.startOpts[1].ScheduledAt), "the run starts again when the budget resets")

	s.Require().NoError(f.service.startRun(ctx, jobs.StartLearningExtraction{RunID: run.ID}))
	s.Len(f.starts, 2, "a deferred run does not start before the budget resets")
}

func (s *LearningExtractionServiceSuite) TestLearningExtractionTurnEndsSettleTheRun() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newLearningExtractionServiceFixture(ctx, tdb)
	verification := f.verify(ctx)

	end := func(status agtt.Status, finishReason string) *ent.LearningExtractionRun {
		run := f.watches.tdb.Client(ctx).LearningExtractionRun.Query().OnlyX(ctx)
		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *run.AgentTurnID, Status: status, FinishReason: finishReason}
		s.Require().NoError(f.service.onAgentTurnUpdated(ctx, event))
		settled, getErr := f.service.GetLearningExtractionRun(ctx, run.ID)
		s.Require().NoError(getErr)
		return settled
	}

	run := f.start(ctx, f.request(ctx, ler.SourceKindOutcomeVerification, verification.ID))
	f.watches.tdb.Client(ctx).AgentTurn.UpdateOneID(*run.AgentTurnID).SetStatus(agtt.StatusFailed).SetFinishReason(rezai.AgentTurnFinishReasonBudget).ExecX(ctx)
	deferred := end(agtt.StatusFailed, rezai.AgentTurnFinishReasonBudget)
	s.Equal(ler.StatusDeferred, deferred.Status, "a turn refused over budget defers the run")

	s.Zero(deferred.Attempts, "a turn refused when claimed uses no attempt")

	f.watches.clock.Set(*deferred.DeferredUntil)
	restarted := f.start(ctx, deferred)
	s.Equal(ler.StatusRunning, restarted.Status)
	s.NotEqual(run.AgentTurnID, restarted.AgentTurnID, "a deferred run starts a new turn")
	s.Equal(1, restarted.Attempts)

	for attempt := 2; attempt <= 3; attempt++ {
		startsBefore := len(f.starts)
		retried := end(agtt.StatusCompleted, "stop")
		s.Equal(ler.StatusPending, retried.Status, "a turn that ends without decisions is retried")
		s.Require().NotNil(retried.Error)
		s.Len(f.starts, startsBefore+1)
		s.Equal(attempt, f.start(ctx, retried).Attempts)
	}

	failed := end(agtt.StatusAborted, "")
	s.Equal(ler.StatusFailed, failed.Status, "the third attempt's failure fails the run")
	s.Require().NotNil(failed.Error)

	s.Run("a source with nothing left to learn from fails its run when the turn ends", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newLearningExtractionServiceFixture(ctx, tdb)
		verification := f.verify(ctx)
		run := f.start(ctx, f.request(ctx, ler.SourceKindOutcomeVerification, verification.ID))
		s.Require().Equal(ler.StatusRunning, run.Status)
		f.watches.tdb.Client(ctx).OutcomeVerification.DeleteOne(verification).ExecX(ctx)
		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *run.AgentTurnID, Status: agtt.StatusCompleted}
		s.Require().NoError(f.service.onAgentTurnUpdated(ctx, event))
		gone := f.reload(ctx, run)
		s.Equal(ler.StatusFailed, gone.Status)
		s.Require().NotNil(gone.Error)
	})
}

func (s *LearningExtractionServiceSuite) TestClosedSituationsLearnOnlyFromWhatTheyRecorded() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	sessions, sessionsErr := NewAiAgentSessionService(tdb, jobService, messageQueue)
	s.Require().NoError(sessionsErr)
	outcomeVerifications := NewOutcomeVerificationService(tdb, f.clock, messageQueue)
	service := NewLearningExtractionService(tdb, f.clock, jobService, sessions, NewOperationalLearningService(tdb, f.clock, &KnowledgeGraphQueryService{db: tdb}), outcomeVerifications, f.situations)

	createUser := tdb.Client(ctx).User.Create().
		SetName("Avery").
		SetEmail(uuid.NewString() + "@example.com")
	user := createUser.SaveX(ctx)
	tenantID, _ := execution.GetContext(ctx).TenantID()
	responder := execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: user.ID, TenantID: tenantID, Role: userauthsession.RoleMember})

	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	closed := func(alert string, muted bool, start int, note string) *ent.Situation {
		situation := f.create(ctx, map[string][]uuid.UUID{"errors": {f.alertEpisode(ctx, alert, start, checkout)}})
		if muted {
			_, muteErr := f.situations.SetSituationMute(ctx, situation.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
			s.Require().NoError(muteErr)
		}
		_, closeErr := f.situations.CloseSituation(responder, situation.ID, rez.CloseSituationParams{Note: note})
		s.Require().NoError(closeErr)
		s.Require().NoError(service.RequestLearningExtraction(ctx, rez.LearningExtractionSource{Kind: ler.SourceKindSituation, ID: situation.ID}))
		return situation
	}
	run := func(situation *ent.Situation) *ent.LearningExtractionRun {
		queryRun := tdb.Client(ctx).LearningExtractionRun.Query().
			Where(ler.SourceID(situation.ID))
		return queryRun.OnlyX(ctx)
	}
	situationContext := func(situation *ent.Situation) rez.LearningExtractionSituation {
		extraction, contextErr := service.GetLearningExtractionContext(ctx, run(situation).ID)
		s.Require().NoError(contextErr)
		s.Require().Len(extraction.Situations, 1)
		return extraction.Situations[0]
	}
	// expectedBehavior records an expected-behaviour learning citing the situation, about what its scope holds.
	expectedBehavior := func(situation *ent.Situation) error {
		s.Require().NoError(service.startRun(ctx, jobs.StartLearningExtraction{RunID: run(situation).ID}))
		started := run(situation)
		s.Require().NotNil(started.AgentTurnID)
		loaded := situationContext(situation)
		s.Require().NotEmpty(loaded.Entities, "the alert's scope names an entity")
		decision := rez.LearningExtractionDecisionParams{
			Action:      schematypes.LearningExtractionActionNew,
			Kind:        ol.KindExpectedBehavior,
			Origin:      ol.OriginInferred,
			Body:        "checkout-5xx fires during the nightly batch and clears on its own.",
			Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &loaded.Entities[0].ID}},
			EvidenceIDs: []uuid.UUID{situation.ID},
		}
		// The extractor's attempt claims its turn, as the turn worker does.
		attemptID := uuid.New()
		claimTurn := tdb.Client(ctx).AgentTurn.UpdateOneID(*started.AgentTurnID).
			SetStatus(agtt.StatusRunning).
			SetAttemptID(attemptID)
		s.Require().NoError(claimTurn.Exec(ctx))
		params := rez.RecordLearningExtractionDecisionsParams{
			RunID:     started.ID,
			TurnID:    *started.AgentTurnID,
			AttemptID: attemptID,
			Decisions: []rez.LearningExtractionDecisionParams{decision},
		}
		_, recordErr := service.RecordLearningExtractionDecisions(ctx, params)
		return recordErr
	}

	s.Zero(tdb.Client(ctx).LearningExtractionRun.Query().CountX(ctx), "nothing yet")
	closed("checkout-5xx", false, 5, "")
	s.Zero(tdb.Client(ctx).LearningExtractionRun.Query().CountX(ctx), "a situation with nothing recorded teaches nothing")

	unnoted := closed("checkout-5xx", true, 10, "")
	s.Equal(1, situationContext(unnoted).ExpectedMutes, "an expected mute is something to learn from")
	s.Nil(situationContext(unnoted).ClosureNote)
	s.Require().ErrorIs(expectedBehavior(unnoted), errs.ErrInvalidInput, "one expected mute without a note is no pattern")

	second := closed("checkout-5xx", true, 20, "")
	s.Equal(2, situationContext(second).ExpectedMutes, "two expected mutes of the same source share a pattern")
	s.Require().NoError(expectedBehavior(second), "two matching unnoted mutes qualify")

	noted := closed("batch-lag", true, 30, "The nightly batch saturates checkout; nothing to do.")
	s.Equal(1, situationContext(noted).ExpectedMutes, "another alert is another pattern")
	note := situationContext(noted).ClosureNote
	s.Require().NotNil(note)
	s.Equal("Avery", note.Author, "the note is attributed to who closed the situation")
	s.Equal("The nightly batch saturates checkout; nothing to do.", note.Note)
	s.Require().NoError(expectedBehavior(noted), "one expected mute with its closer's note qualifies")
}
