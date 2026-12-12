package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/watches"
	"github.com/rezible/rezible/test/mocks"
)

// outcomeFixture is a situation raised by the finding of a regression after deployment d-1 of checkout, with the
// verification of its recovery.
type outcomeFixture struct {
	watches   *watchServiceFixture
	situation *situationServiceFixture
	outcomes  *OutcomeVerificationService
	watched   *ent.ChangePoint
	watch     *ent.Watch
	observed  *ent.Situation
	// responder is a person of the fixture's tenant.
	responder context.Context
	// changed are the published outcome changes, in order.
	changed []rez.EventOnOutcomeVerificationChanged
}

// newOutcomeFixture opens the finding at changesAt(72): the error rate is 2% before d-1 finishes at
// changesAt(10), 8% to changesAt(80), then 2.2%, within tolerance.
func (s *SituationServiceSuite) newOutcomeFixture() *outcomeFixture {
	f := newWatchServiceFixture(&s.Suite)
	f.deploy("setup", "checkout", nil)
	f.enableNotices(f.define(f.serviceID("checkout")))
	f.regressionRates(func(minute int) float64 {
		if minute < 80 {
			return 0.08
		}
		return 0.022
	})
	o := &outcomeFixture{watches: f}
	o.watched = f.phase("d-1", projections.DeploymentStatusSucceeded, changesAt(10))
	o.watch = f.readAt(f.onlyWatch(o.watched), changesAt(72))
	finding := f.finding(o.watch)
	s.Require().NotNil(finding)

	o.situation = s.newFixture(f.tdb)
	o.situation.clock.Set(changesAt(72))
	s.Require().NoError(o.situation.situations.ProcessObservation(f.ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	o.observed = s.findingSituation(f, o.situation, finding)

	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, msg any) error {
			if changed, isChanged := msg.(rez.EventOnOutcomeVerificationChanged); isChanged {
				o.changed = append(o.changed, changed)
			}
			return nil
		}).
		Maybe()
	o.outcomes = NewOutcomeVerificationService(f.tdb, f.clock, messageQueue)

	o.responder = responderContext(f)
	return o
}

// responderContext is a person of the fixture's tenant.
func responderContext(f *watchServiceFixture) context.Context {
	createUser := f.tdb.Client(f.ctx).User.Create().
		SetName("responder").
		SetEmail(uuid.NewString() + "@example.com")
	user := createUser.SaveX(f.ctx)
	tenantID, _ := execution.GetContext(f.ctx).TenantID()
	return execution.NewUserContext(f.ctx, &ent.UserAuthSession{UserID: user.ID, TenantID: tenantID, Role: userauthsession.RoleMember})
}

// rollBack deploys checkout again at changesAt(76), before the error rate recovers, and captures it as an
// action of the situation.
func (o *outcomeFixture) rollBack() *ent.ChangePoint {
	rollback := o.watches.phase("rollback", projections.DeploymentStatusSucceeded, changesAt(76))
	o.watches.s.Require().NoError(o.situation.situations.CaptureDeploymentAction(o.watches.ctx, rollback.ID))
	return rollback
}

func (o *outcomeFixture) actions() []*ent.SystemAnalysisEntry {
	actions, listErr := o.situation.situations.ListSituationActions(o.watches.ctx, o.observed.ID)
	o.watches.s.Require().NoError(listErr)
	return actions
}

// verify reads the watch's recovery to changesAt(94), where it recovers, and verifies it.
func (o *outcomeFixture) verify() *ent.OutcomeVerification {
	return o.verifyReadAt(changesAt(94))
}

// verifyReadAt reads the watch's due buckets at the time, in one read, and verifies it.
func (o *outcomeFixture) verifyReadAt(at time.Time) *ent.OutcomeVerification {
	o.watch = o.watches.readAt(o.watch, at)
	o.watches.s.Require().NoError(o.outcomes.VerifyWatchOutcome(o.watches.ctx, o.watch.ID))
	return o.outcome()
}

func (o *outcomeFixture) outcome() *ent.OutcomeVerification {
	listed, listErr := o.outcomes.ListSituationOutcomes(o.watches.ctx, o.observed.ID)
	o.watches.s.Require().NoError(listErr)
	o.watches.s.Require().Equal(rez.SituationRecoveryMeasured, listed.RecoverySource)
	o.watches.s.Require().Len(listed.Verifications, 1)
	return listed.Verifications[0]
}

func (s *SituationServiceSuite) TestObservedDeploymentIsCapturedOnceAsAnAction() {
	o := s.newOutcomeFixture()
	ctx := o.watches.ctx

	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, o.watched.ID))
	s.Empty(o.actions(), "the watched deployment is the regression, not an action")

	rollback := o.rollBack()
	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, rollback.ID))
	actions := o.actions()
	s.Require().Len(actions, 1, "a redelivered deployment is captured once")
	action := actions[0]
	s.Equal(sae.ActionOriginObserved, *action.ActionOrigin)
	s.Equal(sae.ActionKindDeploy, *action.ActionKind)
	s.Equal(sae.RemedialIntentNone, *action.RemedialIntent, "nothing recorded says a routine deployment was a fix")
	s.Equal(&rollback.ID, action.ChangePointID)
	s.True(changesAt(76).Equal(*action.OccurredAt))

	_, markErr := o.situation.situations.MarkSituationActionRemedial(o.responder, o.observed.ID, action.ID)
	s.Require().NoError(markErr)
	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, rollback.ID))
	s.Equal(sae.RemedialIntentHumanStated, *o.actions()[0].RemedialIntent, "a replayed deployment keeps a responder's fix")
}

func (s *SituationServiceSuite) TestDeploymentIsAnActionOfOnlyTheEarliestMatchingSituation() {
	o := s.newOutcomeFixture()
	o.situation.clock.Set(changesAt(74))
	checkoutID := o.watches.serviceID("checkout")
	later := s.report(o.responder, o.situation, "Checkout is slow", &checkoutID)
	s.Require().Equal(o.observed.EnvironmentID, later.EnvironmentID)
	s.Require().True(later.OpenedAt.Before(changesAt(76)), "the later situation is open when the rollback starts")

	rollback := o.rollBack()
	actions := o.actions()
	s.Require().Len(actions, 1)
	s.Equal(&rollback.ID, actions[0].ChangePointID, "the earliest open situation owns the action")
	laterActions, listErr := o.situation.situations.ListSituationActions(o.watches.ctx, later.ID)
	s.Require().NoError(listErr)
	s.Empty(laterActions, "a later situation matching the deployment does not list it")
}

func (s *SituationServiceSuite) TestDeploymentDeliveredAfterCloseIsCapturedByWhenItStarted() {
	o := s.newOutcomeFixture()
	ctx := o.watches.ctx
	o.situation.clock.Set(changesAt(80))
	_, closeErr := o.situation.situations.CloseSituation(o.responder, o.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)

	late := o.watches.phase("late", projections.DeploymentStatusSucceeded, changesAt(85))
	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, late.ID))
	s.Empty(o.actions(), "a deployment after the close is not an action of the situation")

	// Delivered after the close, the rollback still started while the situation was open.
	rollback := o.rollBack()
	actions := o.actions()
	s.Require().Len(actions, 1)
	s.Equal(&rollback.ID, actions[0].ChangePointID)
}

func (s *SituationServiceSuite) TestOutcomeOfAWatchedRecovery() {
	o := s.newOutcomeFixture()
	o.rollBack()

	outcome := o.verify()
	s.Equal(ov.RecoveryVerdictRecovered, outcome.RecoveryVerdict)
	s.Equal(&o.observed.ID, outcome.SituationID)
	s.Require().Len(o.changed, 1)
	s.Equal(outcome.ID, o.changed[0].OutcomeVerificationID)
	s.True(outcome.EvaluatedAt.Equal(o.changed[0].EvaluatedAt), "the event carries the evidence watermark")

	evaluatedAt := outcome.EvaluatedAt
	o.watches.clock.Advance(time.Minute)
	s.Require().NoError(o.outcomes.VerifyWatchOutcome(o.watches.ctx, o.watch.ID))
	s.True(evaluatedAt.Equal(o.outcome().EvaluatedAt), "verifying the same evidence again changes nothing")
	s.Len(o.changed, 1)

	_, statedErr := o.outcomes.SetSituationOutcome(o.responder, o.observed.ID, rez.SetSituationOutcomeParams{Verdict: ov.RecoveryVerdictUnknown})
	s.ErrorIs(statedErr, errs.ErrConflict, "a measured recovery is not stated over")
}

func (s *SituationServiceSuite) TestALateFinishWithdrawsAMeasuredRecovery() {
	f, h, watch, finding := s.lateFinishFinding()
	s.Require().NoError(h.situations.ProcessObservation(f.ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	situation := s.findingSituation(f, h, finding)
	outcomes := NewOutcomeVerificationService(f.tdb, f.clock, s.nopMessageQueue())
	responder := responderContext(f)
	listOutcomes := func() *rez.SituationOutcomes {
		listed, listErr := outcomes.ListSituationOutcomes(f.ctx, situation.ID)
		s.Require().NoError(listErr)
		return listed
	}

	// Without a finish, the regression is not seen to recover by its recovery deadline.
	deadline := watches.RecoveryDeadline(watches.RecoveryEndsAt(watch.Check.Thresholds(), *watch.ConfirmedAt))
	watch = f.readAt(watch, deadline)
	s.Require().Equal(schematypes.WatchStatusRecoveryUnverified, watch.Status)
	s.Require().NoError(outcomes.VerifyWatchOutcome(f.ctx, watch.ID))
	measured := listOutcomes()
	s.Require().Equal(rez.SituationRecoveryMeasured, measured.RecoverySource)
	s.Require().Len(measured.Verifications, 1)
	_, blockedErr := outcomes.SetSituationOutcome(responder, situation.ID, rez.SetSituationOutcomeParams{Verdict: ov.RecoveryVerdictRecovered})
	s.Require().ErrorIs(blockedErr, errs.ErrConflict)

	watch = f.finish(watch, changesAt(1), deadline.Add(time.Minute))
	s.Require().Equal(schematypes.WatchStatusClear, watch.Status)
	s.Require().NoError(outcomes.VerifyWatchOutcome(f.ctx, watch.ID))

	withdrawn := listOutcomes()
	s.Equal(rez.SituationRecoveryDefaultUnknown, withdrawn.RecoverySource, "a regression no longer confirmed measures nothing")
	s.Empty(withdrawn.Verifications)
	watched, watchedErr := f.watchService.ListWatchOutcomes(f.ctx, rez.ListWatchOutcomesParams{SituationID: &situation.ID})
	s.Require().NoError(watchedErr)
	s.Require().Len(watched, 1, "the finding stays on its situation")
	s.Nil(watched[0].Verification)

	stated, statedErr := outcomes.SetSituationOutcome(responder, situation.ID, rez.SetSituationOutcomeParams{Verdict: ov.RecoveryVerdictRecovered})
	s.Require().NoError(statedErr)
	listed := listOutcomes()
	s.Equal(rez.SituationRecoveryStated, listed.RecoverySource)
	s.Require().Len(listed.Verifications, 1)
	s.Equal(stated.ID, listed.Verifications[0].ID)
}

func (s *SituationServiceSuite) TestRespondersRecordActionsAndState() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	checkout := s.entityRef(kne.CategoryContainer, "checkout")
	target := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 5, checkout)}})
	source := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-latency", 2, checkout)}})

	reference := "slack:message:C1:1700000000.000100"
	params := rez.RecordSituationActionParams{
		Reference:  &reference,
		Kind:       sae.ActionKindConfig,
		Title:      "Raised the connection pool limit",
		OccurredAt: situationTestStart.Add(10 * time.Minute),
		Remedial:   true,
	}
	recorded, recordErr := h.situations.RecordSituationAction(ctx, source.ID, params)
	s.Require().NoError(recordErr)
	s.Equal(sae.ActionOriginHuman, *recorded.ActionOrigin)
	s.Equal(sae.RemedialIntentHumanStated, *recorded.RemedialIntent)
	s.NotNil(recorded.AuthorID)
	retried, retryErr := h.situations.RecordSituationAction(ctx, source.ID, params)
	s.Require().NoError(retryErr)
	s.Equal(recorded.ID, retried.ID, "a retry with the same reference records it once")

	tenantID, _ := execution.GetContext(ctx).TenantID()
	_, systemErr := h.situations.RecordSituationAction(execution.NewTenantContext(ctx, tenantID), source.ID, params)
	s.ErrorIs(systemErr, errs.ErrForbidden, "only a person records an action")

	_, mergeErr := h.situations.MergeSituations(ctx, rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID})
	s.Require().NoError(mergeErr)
	merged, listErr := h.situations.ListSituationActions(ctx, target.ID)
	s.Require().NoError(listErr)
	s.Require().Len(merged, 1, "the merged situation's actions are the target's")
	s.Equal(recorded.ID, merged[0].ID)
	_, closedErr := h.situations.RecordSituationAction(ctx, source.ID, params)
	s.ErrorIs(closedErr, errs.ErrConflict, "a merged situation takes no actions")

	outcomeService := NewOutcomeVerificationService(tdb, h.clock, s.nopMessageQueue())
	unstated, unstatedErr := outcomeService.ListSituationOutcomes(ctx, target.ID)
	s.Require().NoError(unstatedErr)
	s.Equal(rez.SituationRecoveryDefaultUnknown, unstated.RecoverySource, "unknown by default, with nothing stored")
	s.Empty(unstated.Verifications)
	stated, statedErr := outcomeService.SetSituationOutcome(ctx, target.ID, rez.SetSituationOutcomeParams{Verdict: ov.RecoveryVerdictRecovered, Summary: "Errors stopped"})
	s.Require().NoError(statedErr)
	s.Nil(stated.WatchID)
	restated, restatedErr := outcomeService.SetSituationOutcome(ctx, target.ID, rez.SetSituationOutcomeParams{Verdict: ov.RecoveryVerdictUnchangedOrWorse})
	s.Require().NoError(restatedErr)
	s.Equal(stated.ID, restated.ID, "a situation states one outcome")
	listed, listErr := outcomeService.ListSituationOutcomes(ctx, target.ID)
	s.Require().NoError(listErr)
	s.Equal(rez.SituationRecoveryStated, listed.RecoverySource)
}

// nopMessageQueue accepts every publish.
func (s *SituationServiceSuite) nopMessageQueue() *mocks.MockMessageQueue {
	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		Return(nil).
		Maybe()
	return messageQueue
}
