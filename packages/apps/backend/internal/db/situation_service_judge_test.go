package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"

	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitjudg "github.com/rezible/rezible/ent/situationjudgment"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/situations"
	aimocks "github.com/rezible/rezible/test/mocks/pkg/ai"
)

// judgeScript is what the model judge answers, and the inputs it was asked.
type judgeScript struct {
	answer rezai.SituationJudgeOutput
	fail   error
	inputs []rezai.SituationJudgeInput
	// running, when set, runs during each call, as the model call it stands for.
	running func()
}

// modelJudge answers from script as the model judge would, checking that no transaction is held while it runs.
func (s *SituationServiceSuite) modelJudge(script *judgeScript) *aimocks.MockAiWorkflow[rezai.SituationJudgeInput, rezai.SituationJudgeOutput] {
	judge := aimocks.NewMockAiWorkflow[rezai.SituationJudgeInput, rezai.SituationJudgeOutput](s.T())
	judge.EXPECT().
		Run(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, input rezai.SituationJudgeInput) (rezai.SituationJudgeOutput, error) {
			s.Nil(ent.TxFromContext(ctx), "no transaction is held while the model runs")
			script.inputs = append(script.inputs, input)
			if script.running != nil {
				script.running()
			}
			return script.answer, script.fail
		}).
		Maybe()
	return judge
}

// persistentCandidate is a candidate whose one alert, about a checkout service, has been active long enough
// to persist, so its outcome needs a decision. The collection window has passed.
func (f *situationServiceFixture) persistentCandidate(ctx context.Context, judge rezai.JudgeSituationCandidateWorkflow) *ent.Situation {
	f.situations.cfg.ModelJudge = true
	f.situations.judge = judge
	episode := f.alertEpisode(ctx, "checkout-errors", 0, f.entityRef(kne.CategoryContainer, "checkout"))
	candidate := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	f.clock.Advance(situations.CollectionWindow)
	return candidate
}

func (f *situationServiceFixture) countJudgments(ctx context.Context, situationID uuid.UUID) int {
	queryJudgments := f.tdb.Client(ctx).SituationJudgment.Query().
		Where(sitjudg.SituationID(situationID))
	count, countErr := queryJudgments.Count(ctx)
	f.s.Require().NoError(countErr)
	return count
}

func (s *SituationServiceSuite) TestModelJudgeDecidesOnceForUnchangedFacts() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	judge := &judgeScript{answer: rezai.SituationJudgeOutput{Decision: "hold", Reasons: []schematypes.SituationRaiseReason{}, Explanation: "Only one alert."}}
	candidate := f.persistentCandidate(ctx, s.modelJudge(judge))

	held, _ := f.evaluate(ctx, candidate.ID)
	f.evaluate(ctx, candidate.ID)
	s.Nil(held.RaisedAt)
	s.Require().Len(judge.inputs, 1, "unchanged facts are judged once")
	s.Equal(situations.JudgeModel, held.Edges.Judgments[0].Judge)
	s.Equal(sitjudg.OutcomeNeedsDecision, held.Edges.Judgments[0].Outcome)
	facts := judge.inputs[0].Facts
	s.Require().Len(facts.Entities, 1, "the judge sees the situation's entities")
	s.Equal([]uuid.UUID{facts.Entities[0].ID}, facts.Observations[0].EntityIDs)
	s.Equal(1, f.countJudgments(ctx, candidate.ID))
}

func (s *SituationServiceSuite) TestConcurrentEvaluationsCallJudgeTwiceButRecordOnce() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	judge := &judgeScript{answer: rezai.SituationJudgeOutput{Decision: "hold", Explanation: "Only one alert."}}
	candidate := f.persistentCandidate(ctx, s.modelJudge(judge))
	entered := make(chan struct{})
	release := make(chan struct{})
	judge.running = func() {
		if len(judge.inputs) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}

	// Pause the first model call before starting the second evaluation. This orders access to the
	// shared stub's inputs without sleeps, while keeping both evaluations in flight.
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- f.situations.EvaluateSituation(ctx, candidate.ID)
	}()
	s.T().Cleanup(func() { cancel(); <-done })
	select {
	case <-entered:
	case <-ctx.Done():
		s.Require().FailNow("the first evaluation did not reach the judge", "%v", ctx.Err())
	}

	// Capture reserves no in-flight judgment, so unchanged facts still trigger a second model call.
	held, _ := f.evaluate(ctx, candidate.ID)
	s.Require().Len(judge.inputs, 2)
	s.Require().NotEmpty(held.Edges.Judgments)
	judgmentID := held.Edges.Judgments[0].ID
	close(release)
	s.Require().NoError(<-done)

	// The second evaluation committed first; apply discards the first call's now-redundant answer.
	final, getErr := f.situations.GetSituation(ctx, sit.ID(candidate.ID))
	s.Require().NoError(getErr)
	s.Nil(final.RaisedAt)
	s.Equal(judgmentID, final.Edges.Judgments[0].ID)
	s.Equal(1, f.countJudgments(ctx, candidate.ID))
}

func (s *SituationServiceSuite) TestModelJudgeRaises() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	answer := rezai.SituationJudgeOutput{
		Decision:    "raise",
		Reasons:     []schematypes.SituationRaiseReason{schematypes.SituationRaiseReasonPersistence},
		Explanation: "Checkout has failed for half an hour.",
	}
	candidate := f.persistentCandidate(ctx, s.modelJudge(&judgeScript{answer: answer}))

	raised, _ := f.evaluate(ctx, candidate.ID)
	s.NotNil(raised.RaisedAt)
	s.NotNil(raised.InvestigationID)
	s.Equal(situations.JudgeModel, raised.Edges.Judgments[0].Judge)
	s.Equal(answer.Reasons, raised.Edges.Judgments[0].CitedReasons)
}

func (s *SituationServiceSuite) TestModelJudgeRejectsMalformedAndInvalidAnswers() {
	answers := map[string]*judgeScript{
		"malformed": {fail: fmt.Errorf("%w: reasons is not an array", rezai.ErrWorkflowInvalidOutput)},
		"no model":  {fail: rezai.ErrNoModel},
		"invalid": {answer: rezai.SituationJudgeOutput{
			Decision:    "raise",
			Reasons:     []schematypes.SituationRaiseReason{schematypes.SituationRaiseReasonBreadth},
			Explanation: "Many alerts.",
		}},
	}
	for name, judge := range answers {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newSituationServiceFixture(ctx, tdb)
			candidate := f.persistentCandidate(ctx, s.modelJudge(judge))

			rejected, _ := f.evaluate(ctx, candidate.ID)
			s.Nil(rejected.RaisedAt)
			s.Equal(situations.JudgeModelRejected, rejected.Edges.Judgments[0].Judge)
			s.Equal(sitjudg.DecisionHold, rejected.Edges.Judgments[0].Decision)
		})
	}
}

func (s *SituationServiceSuite) TestModelJudgeRetriesWhenUnavailable() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	judge := &judgeScript{fail: errors.New("model overloaded")}
	candidate := f.persistentCandidate(ctx, s.modelJudge(judge))

	unavailable, deadline := f.evaluate(ctx, candidate.ID)
	s.Nil(unavailable.RaisedAt)
	s.Equal(situations.JudgeUnavailable, unavailable.Edges.Judgments[0].Judge)
	s.Require().NotNil(deadline)
	s.True(f.clock.Now().Add(situations.JudgeRetryAfter).Equal(*deadline), "the retry is scheduled as a deadline")

	f.clock.Advance(situations.JudgeRetryAfter - time.Second)
	f.evaluate(ctx, candidate.ID)
	s.Len(judge.inputs, 1, "not retried before JudgeRetryAfter")

	f.clock.Set(*deadline)
	judge.fail = nil
	judge.answer = rezai.SituationJudgeOutput{Decision: "hold", Explanation: "Only one alert."}
	judged, _ := f.evaluate(ctx, candidate.ID)
	s.Len(judge.inputs, 2)
	s.Equal(situations.JudgeModel, judged.Edges.Judgments[0].Judge)
}

func (s *SituationServiceSuite) TestModelJudgeAnswerIsDiscardedWhenFactsChange() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	judge := &judgeScript{answer: rezai.SituationJudgeOutput{
		Decision:    "raise",
		Reasons:     []schematypes.SituationRaiseReason{schematypes.SituationRaiseReasonPersistence},
		Explanation: "Checkout has failed for half an hour.",
	}}
	candidate := f.persistentCandidate(ctx, s.modelJudge(judge))
	judge.running = func() {
		f.resolve(ctx, "checkout-errors", 0, 31)
	}

	discarded, _ := f.evaluate(ctx, candidate.ID)
	s.Nil(discarded.RaisedAt)
	s.Empty(discarded.Edges.Judgments)
	s.Contains(f.evaluations, jobs.EvaluateSituation{SituationID: candidate.ID}, "an evaluation is requested now")
}

func (s *SituationServiceSuite) TestModelJudgeIsLimitedPerHour() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	judge := &judgeScript{fail: errors.New("model overloaded")}
	candidate := f.persistentCandidate(ctx, s.modelJudge(judge))
	other := f.create(ctx, map[string][]uuid.UUID{"Payments": {f.alertEpisode(ctx, "payment-errors", 0)}})
	start := f.clock.Now()
	earlierCalls := tdb.Client(ctx).SituationJudgment.MapCreateBulk(make([]struct{}, situations.JudgeCallLimit-1), func(c *ent.SituationJudgmentCreate, _ int) {
		c.SetSituationID(other.ID).
			SetJudgedAt(start).
			SetOutcome(sitjudg.OutcomeNeedsDecision).
			SetDecision(sitjudg.DecisionHold).
			SetReasons([]schematypes.SituationReasonResult{}).
			SetCitedReasons([]schematypes.SituationRaiseReason{}).
			SetFacts(schematypes.SituationFacts{}).
			SetExplanation("Only one alert.").
			SetJudge(situations.JudgeModel).
			SetFingerprint("earlier")
	})
	s.Require().NoError(earlierCalls.Exec(ctx))

	failed, _ := f.evaluate(ctx, candidate.ID)
	s.Equal(situations.JudgeUnavailable, failed.Edges.Judgments[0].Judge, "the last call under the limit fails")

	f.clock.Advance(situations.JudgeRetryAfter)
	limited, deadline := f.evaluate(ctx, candidate.ID)
	s.Len(judge.inputs, 1, "the failed call counted, so the judge is not called")
	s.Equal(situations.JudgeLimited, limited.Edges.Judgments[0].Judge)
	s.Equal(sitjudg.DecisionHold, limited.Edges.Judgments[0].Decision)
	s.Require().NotNil(deadline)
	s.True(f.clock.Now().Add(situations.JudgeRetryAfter).Equal(*deadline), "a limited hold is judged again after the retry delay")

	f.clock.Set(*deadline)
	f.evaluate(ctx, candidate.ID)
	s.Equal(3, f.countJudgments(ctx, candidate.ID), "judged again, and still limited")
	s.Len(judge.inputs, 1)

	otherCtx, _ := s.SetupTestDatabase()
	otherCandidate := f.persistentCandidate(otherCtx, s.modelJudge(judge))
	otherJudged, _ := f.evaluate(otherCtx, otherCandidate.ID)
	s.Len(judge.inputs, 2, "another organization's limit is its own")
	s.NotEqual(situations.JudgeLimited, otherJudged.Edges.Judgments[0].Judge)

	f.clock.Set(start.Add(situations.JudgeCallWindow + time.Second))
	judge.fail = nil
	judge.answer = rezai.SituationJudgeOutput{Decision: "hold", Explanation: "Only one alert."}
	judged, _ := f.evaluate(ctx, candidate.ID)
	s.Len(judge.inputs, 3, "the judge is called once the earlier calls leave the hour")
	s.Equal(situations.JudgeModel, judged.Edges.Judgments[0].Judge)
}
