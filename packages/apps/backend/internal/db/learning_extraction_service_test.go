package db

import (
	"context"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"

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
	"github.com/rezible/rezible/test/mocks"
)

// extractionFixture extracts learnings from the outcome fixture's evidence. Its extractor's decisions are stated
// directly, as the extractor's tool states them.
type extractionFixture struct {
	*outcomeFixture
	service   *LearningExtractionService
	learnings *OperationalLearningService
	// starts are the run starts scheduled, in order, with their insert options.
	starts    []jobs.StartLearningExtraction
	startOpts []*river.InsertOpts
}

// newExtractionFixture uses the sessions service given, or a real one when nil.
func (s *SituationServiceSuite) newExtractionFixture(o *outcomeFixture, sessions rez.AiAgentSessionService) *extractionFixture {
	e := &extractionFixture{outcomeFixture: o}
	jobID := int64(0)
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			if start, isStart := args.(jobs.StartLearningExtraction); isStart {
				e.starts = append(e.starts, start)
				e.startOpts = append(e.startOpts, opts)
			}
			jobID++
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{ID: jobID}}, nil
		}).
		Maybe()
	if sessions == nil {
		messageQueue := mocks.NewMockMessageQueue(s.T())
		messageQueue.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
		realSessions, sessionsErr := NewAiAgentSessionService(o.watches.tdb, jobService, messageQueue)
		s.Require().NoError(sessionsErr)
		sessions = realSessions
	}
	e.learnings = NewOperationalLearningService(o.watches.tdb, o.watches.clock, &KnowledgeGraphQueryService{db: o.watches.tdb})
	e.service = NewLearningExtractionService(o.watches.tdb, o.watches.clock, jobService, sessions, e.learnings, o.outcomes, o.situation.situations)
	return e
}

func (e *extractionFixture) ctx() context.Context {
	return e.watches.ctx
}

// request requests extraction from the source and returns its newest run.
func (e *extractionFixture) request(kind ler.SourceKind, id uuid.UUID) *ent.LearningExtractionRun {
	require := e.watches.s.Require()
	require.NoError(e.service.RequestLearningExtraction(e.ctx(), rez.LearningExtractionSource{Kind: kind, ID: id}))
	queryRun := e.watches.tdb.Client(e.ctx()).LearningExtractionRun.Query().
		Where(ler.SourceKindEQ(kind), ler.SourceID(id)).
		Order(ent.Desc(ler.FieldEvidenceWatermark))
	run, queryErr := queryRun.First(e.ctx())
	require.NoError(queryErr)
	return run
}

// start runs the run's scheduled start and returns the run.
func (e *extractionFixture) start(run *ent.LearningExtractionRun) *ent.LearningExtractionRun {
	require := e.watches.s.Require()
	require.NoError(e.service.startRun(e.ctx(), jobs.StartLearningExtraction{RunID: run.ID}))
	started, getErr := e.service.GetLearningExtractionRun(e.ctx(), run.ID)
	require.NoError(getErr)
	return started
}

func (e *extractionFixture) record(run *ent.LearningExtractionRun, decisions ...rez.LearningExtractionDecisionParams) ([]schematypes.LearningExtractionDecision, error) {
	e.watches.s.Require().NotNil(run.AgentTurnID, "the run is started")
	params := rez.RecordLearningExtractionDecisionsParams{RunID: run.ID, TurnID: *run.AgentTurnID, Decisions: decisions}
	return e.service.RecordLearningExtractionDecisions(e.ctx(), params)
}

func (e *extractionFixture) reload(run *ent.LearningExtractionRun) *ent.LearningExtractionRun {
	reloaded, getErr := e.service.GetLearningExtractionRun(e.ctx(), run.ID)
	e.watches.s.Require().NoError(getErr)
	return reloaded
}

func (e *extractionFixture) learning(id uuid.UUID) *ent.OperationalLearning {
	learning, getErr := e.learnings.GetOperationalLearning(e.ctx(), id)
	e.watches.s.Require().NoError(getErr)
	return learning
}

// bucketRead is the read of the watch's first assessed bucket, which the situation's outputs can cite.
func (e *extractionFixture) bucketRead() uuid.UUID {
	for _, bucket := range e.watches.buckets(e.watch, wcr.PhaseEvaluation) {
		if bucket.ProviderReadID != nil {
			return *bucket.ProviderReadID
		}
	}
	e.watches.s.FailNow("the watch has no bucket read")
	return uuid.Nil
}

func (s *SituationServiceSuite) TestLearningExtractedFromAWatchedRecoveryCountsItsObservationOnce() {
	o := s.newOutcomeFixture()
	rollback := o.rollBack()
	e := s.newExtractionFixture(o, nil)
	verification := o.verify()
	s.Require().Equal(ov.RecoveryVerdictRecovered, verification.RecoveryVerdict)

	run := e.request(ler.SourceKindOutcomeVerification, verification.ID)
	s.Equal(ler.StatusPending, run.Status)
	s.Equal(verification.ObservationKey, run.ObservationKey)
	s.True(verification.EvaluatedAt.Equal(run.EvidenceWatermark))
	again := e.request(ler.SourceKindOutcomeVerification, verification.ID)
	s.Equal(run.ID, again.ID, "the same evidence gets one run")
	s.Require().Len(e.starts, 2)
	s.Equal(run.ID, e.starts[0].RunID)

	run = e.start(run)
	s.Equal(ler.StatusRunning, run.Status)
	s.Require().NotNil(run.AgentTurnID)
	turn := o.watches.tdb.Client(e.ctx()).AgentTurn.Query().Where(agtt.ID(*run.AgentTurnID)).WithAgentSession().OnlyX(e.ctx())
	s.Equal(rezai.LearningExtractorAgentName, turn.Edges.AgentSession.AgentName)
	s.Equal(ler.StatusRunning, e.start(run).Status, "a running run is not started again")

	extraction, contextErr := e.service.GetLearningExtractionContext(e.ctx(), run.ID)
	s.Require().NoError(contextErr)
	checkoutID := o.watches.serviceID("checkout")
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
		EvidenceIDs: []uuid.UUID{e.bucketRead(), rollback.ID},
	}
	records, recordErr := e.record(run, resolution)
	s.Require().NoError(recordErr)
	s.Require().Len(records, 1)
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome)
	s.Zero(o.watches.tdb.Client(e.ctx()).ReviewItem.Query().CountX(e.ctx()), "a routine learning is not sent to review")

	learning := e.learning(*records[0].LearningID)
	s.Equal(ol.OriginObserved, learning.Origin)
	s.Equal(1, learning.CorroborationCount)
	s.Require().Len(learning.Edges.Evidence, 1)
	s.Equal(verification.ObservationKey, learning.Edges.Evidence[0].ObservationKey)
	s.Equal(&o.watch.ID, learning.Edges.Evidence[0].WatchID)
	s.Equal([]uuid.UUID{e.bucketRead()}, learning.Edges.Evidence[0].CitedProviderReadIds, "the cited read stays with the observation")
	s.Equal([]uuid.UUID{rollback.ID}, learning.Edges.Evidence[0].CitedChangePointIds)

	completed, getErr := e.service.GetLearningExtractionRun(e.ctx(), run.ID)
	s.Require().NoError(getErr)
	s.Equal(ler.StatusCompleted, completed.Status)
	s.Len(completed.DecisionsJSON, 1)
	_, againErr := e.record(run, resolution)
	s.Require().ErrorIs(againErr, errs.ErrConflict, "a run records its decisions once")

	// The situation's close reaches the same watch through the situation, and its closer's note is evidence of
	// its own.
	o.situation.clock.Set(changesAt(100))
	closing := rez.CloseSituationParams{Note: "The rollback fixed it; the flags rollout broke checkout."}
	_, closeErr := o.situation.situations.CloseSituation(o.responder, o.observed.ID, closing)
	s.Require().NoError(closeErr)
	closedRun := e.start(e.request(ler.SourceKindSituation, o.observed.ID))
	s.NotEqual(run.ID, closedRun.ID)

	uncited := rez.LearningExtractionDecisionParams{Action: schematypes.LearningExtractionActionReinforce, TargetLearningID: &learning.ID}
	_, uncitedErr := e.record(closedRun, uncited)
	s.Require().ErrorIs(uncitedErr, errs.ErrInvalidInput, "a reinforcement cites the observations it rests on")
	reinforce := uncited
	reinforce.EvidenceIDs = []uuid.UUID{e.bucketRead()}
	duplicate := resolution
	duplicate.EvidenceIDs = append(duplicate.EvidenceIDs, o.observed.ID)
	closedRecords, closedErr := e.record(closedRun, reinforce, duplicate)
	s.Require().NoError(closedErr)
	s.Equal(schematypes.LearningExtractionAlreadyRecorded, closedRecords[0].Outcome, "the watch counts once whichever source reaches it")
	s.Equal(schematypes.LearningExtractionAlreadyRecorded, closedRecords[1].Outcome, "the same observation creates no duplicate")
	s.Equal(&learning.ID, closedRecords[1].LearningID)
	unchanged := e.learning(learning.ID)
	s.Equal(1, unchanged.CorroborationCount, "the observation counts once")
	s.Len(unchanged.Edges.Evidence, 1, "a duplicate adds nothing, not even the close's note")
	s.Equal(1, o.watches.tdb.Client(e.ctx()).OperationalLearning.Query().CountX(e.ctx()))
}

// TestLearningExtractionRestartsAClosedSituationRunWhoseOutcomeChanged closes the situation before its watch's
// recovery is verified, so the verification is new evidence of the close.
func (s *SituationServiceSuite) TestLearningExtractionRestartsAClosedSituationRunWhoseOutcomeChanged() {
	closeUnverified := func() (*outcomeFixture, *extractionFixture) {
		o := s.newOutcomeFixture()
		o.rollBack()
		e := s.newExtractionFixture(o, nil)
		o.situation.clock.Set(changesAt(80))
		_, closeErr := o.situation.situations.CloseSituation(o.responder, o.observed.ID, rez.CloseSituationParams{})
		s.Require().NoError(closeErr)
		return o, e
	}

	s.Run("new evidence resets a run that is not running in place", func() {
		o, e := closeUnverified()
		pending := e.request(ler.SourceKindSituation, o.observed.ID)
		verified := o.verify()
		reset := e.request(ler.SourceKindSituation, o.observed.ID)
		s.Equal(pending.ID, reset.ID, "a source has one run")
		s.Equal(ler.StatusPending, reset.Status)
		s.True(verified.EvaluatedAt.Equal(reset.EvidenceWatermark))
		s.NotEqual(pending.ObservationKey, reset.ObservationKey)
	})

	s.Run("new evidence resets a failed run", func() {
		o, e := closeUnverified()
		failed := e.request(ler.SourceKindSituation, o.observed.ID)
		o.watches.tdb.Client(e.ctx()).LearningExtractionRun.UpdateOne(failed).
			SetStatus(ler.StatusFailed).SetError("the extractor's turn failed").SetAttempts(3).ExecX(e.ctx())
		o.verify()
		reset := e.request(ler.SourceKindSituation, o.observed.ID)
		s.Equal(failed.ID, reset.ID)
		s.Equal(ler.StatusPending, reset.Status)
		s.Nil(reset.Error)
		s.Zero(reset.Attempts)
		s.Equal(reset.ID, e.starts[len(e.starts)-1].RunID)
	})

	s.Run("a turn ending after its evidence changed restarts the run at the new evidence", func() {
		o, e := closeUnverified()
		running := e.start(e.request(ler.SourceKindSituation, o.observed.ID))
		s.Require().Equal(ler.StatusRunning, running.Status)
		verified := o.verify()
		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *running.AgentTurnID, Status: agtt.StatusCompleted}
		s.Require().NoError(e.service.onAgentTurnUpdated(e.ctx(), event))
		restarted := e.reload(running)
		s.Equal(ler.StatusPending, restarted.Status)
		s.Nil(restarted.AgentTurnID)
		s.Zero(restarted.Attempts)
		s.True(verified.EvaluatedAt.Equal(restarted.EvidenceWatermark))
		s.Equal(running.ID, e.starts[len(e.starts)-1].RunID)
	})

	s.Run("a run is never prompted with evidence that changed", func() {
		o, e := closeUnverified()
		pending := e.request(ler.SourceKindSituation, o.observed.ID)
		verified := o.verify()
		restarted := e.start(pending)
		s.Equal(ler.StatusPending, restarted.Status)
		s.Nil(restarted.AgentTurnID)
		s.True(verified.EvaluatedAt.Equal(restarted.EvidenceWatermark), "the run moves to the current evidence")
		s.Equal(pending.ID, e.starts[len(e.starts)-1].RunID, "and is enqueued again")
	})

	s.Run("decisions for evidence that changed are not applied", func() {
		o, e := closeUnverified()
		closed := e.start(e.request(ler.SourceKindSituation, o.observed.ID))
		s.Require().Equal(ler.StatusRunning, closed.Status)
		verified := o.verify()
		s.Require().NoError(e.service.requestVerificationExtraction(e.ctx(), verified.ID, verified.EvaluatedAt))
		running := e.reload(closed)
		s.Equal(ler.StatusRunning, running.Status, "new evidence leaves a running run alone")
		s.Equal(closed.AgentTurnID, running.AgentTurnID)
		s.True(closed.EvidenceWatermark.Equal(running.EvidenceWatermark))

		startsOf := func() int {
			count := 0
			for _, start := range e.starts {
				if start.RunID == closed.ID {
					count++
				}
			}
			return count
		}
		startsBefore := startsOf()

		_, staleErr := e.record(closed, rez.LearningExtractionDecisionParams{
			Action:      schematypes.LearningExtractionActionNew,
			Kind:        ol.KindCaveat,
			Origin:      ol.OriginInferred,
			Body:        "Checkout's errors stayed unexplained.",
			Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: new(o.watches.serviceID("checkout"))}},
			EvidenceIDs: []uuid.UUID{o.observed.ID},
		})
		s.Require().ErrorIs(staleErr, errs.ErrConflict, "a verification after the close is new evidence of it")
		s.Zero(o.watches.tdb.Client(e.ctx()).OperationalLearning.Query().CountX(e.ctx()))
		s.Equal(startsBefore, startsOf(), "a rejected recording enqueues nothing")
		rejected := e.reload(closed)
		s.Equal(ler.StatusRunning, rejected.Status, "the run waits for its turn to end")
		s.Equal(closed.AgentTurnID, rejected.AgentTurnID)
		s.True(closed.EvidenceWatermark.Equal(rejected.EvidenceWatermark))

		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *closed.AgentTurnID, Status: agtt.StatusCompleted}
		s.Require().NoError(e.service.onAgentTurnUpdated(e.ctx(), event))
		restarted := e.reload(closed)
		s.Equal(ler.StatusPending, restarted.Status)
		s.Nil(restarted.AgentTurnID)
		s.Empty(restarted.DecisionsJSON)
		s.True(verified.EvaluatedAt.Equal(restarted.EvidenceWatermark))
		s.Equal(startsBefore+1, startsOf(), "the turn's end enqueues the restart once")

		s.Require().NoError(e.service.onAgentTurnUpdated(e.ctx(), event))
		s.Equal(startsBefore+1, startsOf(), "a replayed end enqueues nothing")

		next := e.start(restarted)
		s.Equal(ler.StatusRunning, next.Status)
		s.NotEqual(closed.AgentTurnID, next.AgentTurnID)
		s.Equal(1, next.Attempts)
	})
}

// TestLearningExtractionJudgesEachDecisionByWhatItCites closes a situation with a recorded rollback whose measured
// recovery sits beside a stated outcome that did not recover, so one extraction holds both.
func (s *SituationServiceSuite) TestLearningExtractionJudgesEachDecisionByWhatItCites() {
	o := s.newOutcomeFixture()
	o.rollBack()
	e := s.newExtractionFixture(o, nil)
	ctx := e.ctx()
	s.Require().Equal(ov.RecoveryVerdictRecovered, o.verify().RecoveryVerdict)
	o.watches.deploy("p-1", "payments", nil)
	paymentsID := o.watches.serviceID("payments")
	// The outcome service states no outcome beside a measured one; the row stands for a second outcome of the
	// situation, as a merge or a second watch would bring.
	o.watches.tdb.Client(ctx).OutcomeVerification.Create().
		SetSituationID(o.observed.ID).
		SetObservationKey("stated:" + o.observed.ID.String()).
		SetRecoveryVerdict(ov.RecoveryVerdictUnchangedOrWorse).
		SetEvaluatedAt(changesAt(95)).
		ExecX(ctx)
	o.situation.clock.Set(changesAt(100))
	_, closeErr := o.situation.situations.CloseSituation(o.responder, o.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	run := e.start(e.request(ler.SourceKindSituation, o.observed.ID))

	checkoutID := o.watches.serviceID("checkout")
	resolution := rez.LearningExtractionDecisionParams{
		Action:      schematypes.LearningExtractionActionNew,
		Kind:        ol.KindVerifiedResolution,
		Origin:      ol.OriginInferred,
		Body:        "Rolling checkout back restored its error rate.",
		Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		EvidenceIDs: []uuid.UUID{e.bucketRead()},
	}
	cases := map[string]func(d *rez.LearningExtractionDecisionParams){
		"a verified resolution resting on the outcome that did not recover": func(d *rez.LearningExtractionDecisionParams) {
			d.EvidenceIDs = []uuid.UUID{o.observed.ID}
		},
		"a verified resolution citing the outcome that did not recover beside the recovery": func(d *rez.LearningExtractionDecisionParams) {
			d.EvidenceIDs = append(d.EvidenceIDs, o.observed.ID)
		},
	}
	for name, change := range cases {
		s.Run(name, func() {
			invalid := resolution
			change(&invalid)
			_, recordErr := e.record(run, invalid)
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
	paymentsLearning, createErr := e.learnings.CreateOperationalLearning(o.responder, aboutPayments)
	s.Require().NoError(createErr)
	wrongTarget := rez.LearningExtractionDecisionParams{
		Action:           schematypes.LearningExtractionActionReinforce,
		TargetLearningID: &paymentsLearning.ID,
		EvidenceIDs:      []uuid.UUID{e.bucketRead()},
	}
	_, wrongErr := e.record(run, wrongTarget)
	s.Require().ErrorIs(wrongErr, errs.ErrInvalidInput, "the checkout watch does not support a learning about payments")

	records, recordErr := e.record(run, resolution)
	s.Require().NoError(recordErr)
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome, "the recovery of a situation with an action alone supports the resolution")
	s.Nil(e.learning(*records[0].LearningID).ConfirmedAt, "a verified resolution waits for a person's confirmation")
}

// TestAVerifiedResolutionRestsOnTheActionsOfTheSituationsAnOutcomeBelongsTo verifies the watch's recovery without
// a situation, as when a situation observes the watch only after its outcome is verified or takes it in a merge.
func (s *SituationServiceSuite) TestAVerifiedResolutionRestsOnTheActionsOfTheSituationsAnOutcomeBelongsTo() {
	o := s.newOutcomeFixture()
	o.rollBack()
	e := s.newExtractionFixture(o, nil)
	verification := o.verify()
	s.Require().Equal(ov.RecoveryVerdictRecovered, verification.RecoveryVerdict)
	client := o.watches.tdb.Client(e.ctx())
	client.OutcomeVerification.UpdateOne(verification).ClearSituationID().ExecX(e.ctx())

	checkoutID := o.watches.serviceID("checkout")
	resolution := rez.LearningExtractionDecisionParams{
		Action:      schematypes.LearningExtractionActionNew,
		Kind:        ol.KindVerifiedResolution,
		Origin:      ol.OriginObserved,
		Body:        "Checkout's error rate recovered after the rollback.",
		Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		EvidenceIDs: []uuid.UUID{e.bucketRead()},
	}

	unowned := e.start(e.request(ler.SourceKindOutcomeVerification, verification.ID))
	_, unownedErr := e.record(unowned, resolution)
	s.Require().ErrorIs(unownedErr, errs.ErrInvalidInput, "an outcome no situation owns rests on no situation's actions")

	o.situation.clock.Set(changesAt(100))
	_, closeErr := o.situation.situations.CloseSituation(o.responder, o.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	closed := e.start(e.request(ler.SourceKindSituation, o.observed.ID))
	records, recordErr := e.record(closed, resolution)
	s.Require().NoError(recordErr, "the situation observing the watch owns its outcome and its rollback")
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome)
}

func (s *SituationServiceSuite) TestLearningExtractionRejectsDecisionsItsEvidenceDoesNotSupport() {
	o := s.newOutcomeFixture()
	e := s.newExtractionFixture(o, nil)
	verification := o.verify()
	s.Require().Equal(ov.RecoveryVerdictRecovered, verification.RecoveryVerdict)
	run := e.start(e.request(ler.SourceKindOutcomeVerification, verification.ID))

	checkoutID := o.watches.serviceID("checkout")
	outsider := uuid.New()
	valid := rez.LearningExtractionDecisionParams{
		Action:      schematypes.LearningExtractionActionNew,
		Kind:        ol.KindFailurePattern,
		Origin:      ol.OriginObserved,
		Body:        "Checkout's error rate rose after deployment d-1.",
		Subjects:    []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		EvidenceIDs: []uuid.UUID{e.bucketRead()},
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
			_, recordErr := e.record(run, valid, invalid)
			s.Require().ErrorIs(recordErr, errs.ErrInvalidInput)
		})
	}
	s.Zero(o.watches.tdb.Client(e.ctx()).OperationalLearning.Query().CountX(e.ctx()), "an invalid decision records none of them")
	unchanged, getErr := e.service.GetLearningExtractionRun(e.ctx(), run.ID)
	s.Require().NoError(getErr)
	s.Equal(ler.StatusRunning, unchanged.Status)

	records, recordErr := e.record(run, valid)
	s.Require().NoError(recordErr)
	s.Equal(schematypes.LearningExtractionCreated, records[0].Outcome)
}

func (s *SituationServiceSuite) TestLearningContradictionDisputesWithoutChangingTheLearning() {
	o := s.newOutcomeFixture()
	e := s.newExtractionFixture(o, nil)
	checkoutID := o.watches.serviceID("checkout")
	stated := rez.CreateOperationalLearningParams{
		OperationalLearningContent: rez.OperationalLearningContent{
			Kind:     ol.KindExpectedBehavior,
			Body:     "Checkout's error rate never rises after a deployment.",
			Subjects: []rez.OperationalLearningSubjectRef{{EntityID: &checkoutID}},
		},
		Origin: ol.OriginHuman,
	}
	confirmed, createErr := e.learnings.CreateOperationalLearning(o.responder, stated)
	s.Require().NoError(createErr)
	s.Require().NotNil(confirmed.ConfirmedAt)

	verification := o.verify()
	run := e.start(e.request(ler.SourceKindOutcomeVerification, verification.ID))
	contradict := rez.LearningExtractionDecisionParams{
		Action:           schematypes.LearningExtractionActionContradict,
		TargetLearningID: &confirmed.ID,
		Rationale:        "The error rate rose from 2% to 8% after deployment d-1.",
		ProposedBody:     "Checkout's error rate can rise after a deployment.",
		EvidenceIDs:      []uuid.UUID{e.bucketRead()},
	}
	records, recordErr := e.record(run, contradict)
	s.Require().NoError(recordErr)
	s.Equal(schematypes.LearningExtractionContradicted, records[0].Outcome)

	disputed := e.learning(confirmed.ID)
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

	o.situation.clock.Set(changesAt(100))
	_, closeErr := o.situation.situations.CloseSituation(o.responder, o.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	replay := e.start(e.request(ler.SourceKindSituation, o.observed.ID))
	viaSituation := contradict
	viaSituation.EvidenceIDs = []uuid.UUID{o.observed.ID}
	replayed, replayErr := e.record(replay, viaSituation)
	s.Require().NoError(replayErr)
	s.Equal(schematypes.LearningExtractionAlreadyRecorded, replayed[0].Outcome)
	s.Equal(1, o.watches.tdb.Client(e.ctx()).LearningContradiction.Query().Where(lc.OperationalLearningID(confirmed.ID)).CountX(e.ctx()),
		"replaying the observation adds no contradiction")

	reconfirmed, confirmErr := e.learnings.ConfirmOperationalLearning(o.responder, confirmed.ID)
	s.Require().NoError(confirmErr)
	s.Nil(reconfirmed.DisputedAt, "confirming ends the dispute")
	s.False(learnings.ContradictionOpen(reconfirmed.DisputedAt, contradiction.CreatedAt))
	resolved := o.watches.tdb.Client(e.ctx()).ReviewItem.Query().
		Where(ri.ID(review.ID)).
		OnlyX(e.ctx())
	s.Equal(ri.StatusResolved, resolved.Status, "confirming from the learning's page resolves its review")
	s.NotNil(resolved.ResolvedByUserID)
}

func (s *SituationServiceSuite) TestLearningExtractionOverBudgetIsDeferredNotFailed() {
	o := s.newOutcomeFixture()
	resetsAt := o.watches.clock.Now().Add(24 * time.Hour).UTC()
	sessions := mocks.NewMockAiAgentSessionService(s.T())
	sessions.EXPECT().
		CreateAgentSession(mock.Anything, mock.Anything).
		Return(nil, errs.ErrAgentClassTokenBudgetUsed)
	sessions.EXPECT().
		GetAgentTokenBudget(mock.Anything).
		Return(&rez.AgentTokenBudget{ResetsAt: resetsAt}, nil)
	e := s.newExtractionFixture(o, sessions)

	run := e.start(e.request(ler.SourceKindOutcomeVerification, o.verify().ID))
	s.Equal(ler.StatusDeferred, run.Status)
	s.Require().NotNil(run.DeferredUntil)
	s.True(resetsAt.Equal(*run.DeferredUntil))
	s.Require().Len(e.starts, 2)
	s.Equal(jobs.StartLearningExtraction{RunID: run.ID, DueAt: resetsAt}, e.starts[1])
	s.True(resetsAt.Equal(e.startOpts[1].ScheduledAt), "the run starts again when the budget resets")

	s.Require().NoError(e.service.startRun(e.ctx(), jobs.StartLearningExtraction{RunID: run.ID}))
	s.Len(e.starts, 2, "a deferred run does not start before the budget resets")
}

func (s *SituationServiceSuite) TestLearningExtractionTurnEndsSettleTheRun() {
	o := s.newOutcomeFixture()
	e := s.newExtractionFixture(o, nil)
	verification := o.verify()

	end := func(status agtt.Status, finishReason string) *ent.LearningExtractionRun {
		run := e.watches.tdb.Client(e.ctx()).LearningExtractionRun.Query().OnlyX(e.ctx())
		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *run.AgentTurnID, Status: status, FinishReason: finishReason}
		s.Require().NoError(e.service.onAgentTurnUpdated(e.ctx(), event))
		settled, getErr := e.service.GetLearningExtractionRun(e.ctx(), run.ID)
		s.Require().NoError(getErr)
		return settled
	}

	run := e.start(e.request(ler.SourceKindOutcomeVerification, verification.ID))
	o.watches.tdb.Client(e.ctx()).AgentTurn.UpdateOneID(*run.AgentTurnID).SetStatus(agtt.StatusFailed).SetFinishReason(rezai.AgentTurnFinishReasonBudget).ExecX(e.ctx())
	deferred := end(agtt.StatusFailed, rezai.AgentTurnFinishReasonBudget)
	s.Equal(ler.StatusDeferred, deferred.Status, "a turn refused over budget defers the run")

	s.Zero(deferred.Attempts, "a turn refused when claimed uses no attempt")

	o.watches.clock.Set(*deferred.DeferredUntil)
	restarted := e.start(deferred)
	s.Equal(ler.StatusRunning, restarted.Status)
	s.NotEqual(run.AgentTurnID, restarted.AgentTurnID, "a deferred run starts a new turn")
	s.Equal(1, restarted.Attempts)

	for attempt := 2; attempt <= 3; attempt++ {
		startsBefore := len(e.starts)
		retried := end(agtt.StatusCompleted, "stop")
		s.Equal(ler.StatusPending, retried.Status, "a turn that ends without decisions is retried")
		s.Require().NotNil(retried.Error)
		s.Len(e.starts, startsBefore+1)
		s.Equal(attempt, e.start(retried).Attempts)
	}

	failed := end(agtt.StatusAborted, "")
	s.Equal(ler.StatusFailed, failed.Status, "the third attempt's failure fails the run")
	s.Require().NotNil(failed.Error)

	s.Run("a source with nothing left to learn from fails its run when the turn ends", func() {
		o := s.newOutcomeFixture()
		e := s.newExtractionFixture(o, nil)
		verification := o.verify()
		run := e.start(e.request(ler.SourceKindOutcomeVerification, verification.ID))
		s.Require().Equal(ler.StatusRunning, run.Status)
		o.watches.tdb.Client(e.ctx()).OutcomeVerification.DeleteOne(verification).ExecX(e.ctx())
		event := &rezai.AgentTurnUpdated{AgentSessionId: uuid.New(), AgentTurnId: *run.AgentTurnID, Status: agtt.StatusCompleted}
		s.Require().NoError(e.service.onAgentTurnUpdated(e.ctx(), event))
		gone := e.reload(run)
		s.Equal(ler.StatusFailed, gone.Status)
		s.Require().NotNil(gone.Error)
	})
}

func (s *SituationServiceSuite) TestClosedSituationsLearnOnlyFromWhatTheyRecorded() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	sessions, sessionsErr := NewAiAgentSessionService(tdb, jobService, messageQueue)
	s.Require().NoError(sessionsErr)
	outcomeVerifications := NewOutcomeVerificationService(tdb, h.clock, messageQueue)
	service := NewLearningExtractionService(tdb, h.clock, jobService, sessions, NewOperationalLearningService(tdb, h.clock, &KnowledgeGraphQueryService{db: tdb}), outcomeVerifications, h.situations)

	createUser := tdb.Client(ctx).User.Create().
		SetName("Avery").
		SetEmail(uuid.NewString() + "@example.com")
	user := createUser.SaveX(ctx)
	tenantID, _ := execution.GetContext(ctx).TenantID()
	responder := execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: user.ID, TenantID: tenantID, Role: userauthsession.RoleMember})

	checkout := s.entityRef(kne.CategoryContainer, "checkout")
	closed := func(alert string, muted bool, start int, note string) *ent.Situation {
		situation := s.create(ctx, h, map[string][]uuid.UUID{"errors": {s.alertEpisode(ctx, tdb, h, alert, start, checkout)}})
		if muted {
			_, muteErr := h.situations.SetSituationMute(ctx, situation.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
			s.Require().NoError(muteErr)
		}
		_, closeErr := h.situations.CloseSituation(responder, situation.ID, rez.CloseSituationParams{Note: note})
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
		params := rez.RecordLearningExtractionDecisionsParams{RunID: started.ID, TurnID: *started.AgentTurnID, Decisions: []rez.LearningExtractionDecisionParams{decision}}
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
