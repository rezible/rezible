package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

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
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type OutcomeVerificationServiceSuite struct {
	dbTestSuite
}

func TestOutcomeVerificationServiceSuite(t *testing.T) {
	suite.Run(t, &OutcomeVerificationServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// outcomeVerificationServiceFixture is a situation raised by the finding of a regression after deployment d-1 of
// checkout, with the verification of its recovery.
type outcomeVerificationServiceFixture struct {
	watches   *watchServiceFixture
	situation *situationServiceFixture
	outcomes  *OutcomeVerificationService
	watched   *ent.ChangePoint
	watch     *ent.Watch
	observed  *ent.Situation
	// responderID is a person of the fixture's tenant.
	responderID uuid.UUID
	// changed are the published outcome changes, in order.
	changed []rez.EventOnOutcomeVerificationChanged
}

// newOutcomeVerificationServiceFixture opens the finding at changesAt(72): the error rate is 2% before d-1
// finishes at changesAt(10), 8% to changesAt(80), then 2.2%, within tolerance.
func (s *dbTestSuite) newOutcomeVerificationServiceFixture(ctx context.Context, tdb rez.Database) *outcomeVerificationServiceFixture {
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.enableNotices(ctx, f.define(ctx, f.serviceID(ctx, "checkout")))
	f.regressionRates(func(minute int) float64 {
		if minute < 80 {
			return 0.08
		}
		return 0.022
	})
	o := &outcomeVerificationServiceFixture{watches: f}
	o.watched = f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))
	o.watch = f.readAt(ctx, f.onlyWatch(ctx, o.watched), s.changesAt(72))
	finding := f.finding(ctx, o.watch)
	s.Require().NotNil(finding)

	o.situation = s.newSituationServiceFixture(ctx, f.tdb)
	o.situation.clock.Set(s.changesAt(72))
	s.Require().NoError(o.situation.situations.ProcessObservation(ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	observation := &watchFindingObservationSourceFixture{watches: f, situations: o.situation, watch: o.watch, finding: finding}
	o.observed = observation.situation(ctx)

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

	o.responderID = f.newResponder(ctx)
	return o
}

// responder acts as the fixture's responder in the context's tenant.
func (o *outcomeVerificationServiceFixture) responder(ctx context.Context) context.Context {
	return o.watches.responderAs(ctx, o.responderID)
}

// newResponder creates a person of the context's tenant and returns their ID.
func (f *watchServiceFixture) newResponder(ctx context.Context) uuid.UUID {
	createUser := f.tdb.Client(ctx).User.Create().
		SetName("responder").
		SetEmail(uuid.NewString() + "@example.com")
	return createUser.SaveX(ctx).ID
}

// responderAs acts as the person in the context's tenant.
func (f *watchServiceFixture) responderAs(ctx context.Context, userID uuid.UUID) context.Context {
	tenantID, _ := execution.GetContext(ctx).TenantID()
	return execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: userID, TenantID: tenantID, Role: userauthsession.RoleMember})
}

// responderContext creates a person of the context's tenant and acts as them.
func (f *watchServiceFixture) responderContext(ctx context.Context) context.Context {
	return f.responderAs(ctx, f.newResponder(ctx))
}

// rollBack deploys checkout again at changesAt(76), before the error rate recovers, and captures it as an
// action of the situation.
func (o *outcomeVerificationServiceFixture) rollBack(ctx context.Context) *ent.ChangePoint {
	rollback := o.watches.phase(ctx, "rollback", projections.DeploymentStatusSucceeded, o.watches.s.changesAt(76))
	o.watches.s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, rollback.ID))
	return rollback
}

func (o *outcomeVerificationServiceFixture) actions(ctx context.Context) []*ent.SystemAnalysisEntry {
	actions, listErr := o.situation.situations.ListSituationActions(ctx, o.observed.ID)
	o.watches.s.Require().NoError(listErr)
	return actions
}

// verify reads the watch's recovery to changesAt(94), where it recovers, and verifies it.
func (o *outcomeVerificationServiceFixture) verify(ctx context.Context) *ent.OutcomeVerification {
	return o.verifyReadAt(ctx, o.watches.s.changesAt(94))
}

// verifyReadAt reads the watch's due buckets at the time, in one read, and verifies it.
func (o *outcomeVerificationServiceFixture) verifyReadAt(ctx context.Context, at time.Time) *ent.OutcomeVerification {
	o.watch = o.watches.readAt(ctx, o.watch, at)
	o.watches.s.Require().NoError(o.outcomes.VerifyWatchOutcome(ctx, o.watch.ID))
	return o.outcome(ctx)
}

func (o *outcomeVerificationServiceFixture) outcome(ctx context.Context) *ent.OutcomeVerification {
	listed, listErr := o.outcomes.ListSituationOutcomes(ctx, o.observed.ID)
	o.watches.s.Require().NoError(listErr)
	o.watches.s.Require().Equal(rez.SituationRecoveryMeasured, listed.RecoverySource)
	o.watches.s.Require().Len(listed.Verifications, 1)
	return listed.Verifications[0]
}

func (s *SituationServiceSuite) TestObservedDeploymentIsCapturedOnceAsAnAction() {
	ctx, tdb := s.SetupTestDatabase()
	o := s.newOutcomeVerificationServiceFixture(ctx, tdb)

	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, o.watched.ID))
	s.Empty(o.actions(ctx), "the watched deployment is the regression, not an action")

	rollback := o.rollBack(ctx)
	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, rollback.ID))
	actions := o.actions(ctx)
	s.Require().Len(actions, 1, "a redelivered deployment is captured once")
	action := actions[0]
	s.Equal(sae.ActionOriginObserved, *action.ActionOrigin)
	s.Equal(sae.ActionKindDeploy, *action.ActionKind)
	s.Equal(sae.RemedialIntentNone, *action.RemedialIntent, "nothing recorded says a routine deployment was a fix")
	s.Equal(&rollback.ID, action.ChangePointID)
	s.True(s.changesAt(76).Equal(*action.OccurredAt))

	_, markErr := o.situation.situations.MarkSituationActionRemedial(o.responder(ctx), o.observed.ID, action.ID)
	s.Require().NoError(markErr)
	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, rollback.ID))
	s.Equal(sae.RemedialIntentHumanStated, *o.actions(ctx)[0].RemedialIntent, "a replayed deployment keeps a responder's fix")
}

func (s *SituationServiceSuite) TestDeploymentIsAnActionOfOnlyTheEarliestMatchingSituation() {
	ctx, tdb := s.SetupTestDatabase()
	o := s.newOutcomeVerificationServiceFixture(ctx, tdb)
	o.situation.clock.Set(s.changesAt(74))
	checkoutID := o.watches.serviceID(ctx, "checkout")
	later := o.situation.report(o.responder(ctx), "Checkout is slow", &checkoutID)
	s.Require().Equal(o.observed.EnvironmentID, later.EnvironmentID)
	s.Require().True(later.OpenedAt.Before(s.changesAt(76)), "the later situation is open when the rollback starts")

	rollback := o.rollBack(ctx)
	actions := o.actions(ctx)
	s.Require().Len(actions, 1)
	s.Equal(&rollback.ID, actions[0].ChangePointID, "the earliest open situation owns the action")
	laterActions, listErr := o.situation.situations.ListSituationActions(ctx, later.ID)
	s.Require().NoError(listErr)
	s.Empty(laterActions, "a later situation matching the deployment does not list it")
}

func (s *SituationServiceSuite) TestDeploymentDeliveredAfterCloseIsCapturedByWhenItStarted() {
	ctx, tdb := s.SetupTestDatabase()
	o := s.newOutcomeVerificationServiceFixture(ctx, tdb)
	o.situation.clock.Set(s.changesAt(80))
	_, closeErr := o.situation.situations.CloseSituation(o.responder(ctx), o.observed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)

	late := o.watches.phase(ctx, "late", projections.DeploymentStatusSucceeded, s.changesAt(85))
	s.Require().NoError(o.situation.situations.CaptureDeploymentAction(ctx, late.ID))
	s.Empty(o.actions(ctx), "a deployment after the close is not an action of the situation")

	// Delivered after the close, the rollback still started while the situation was open.
	rollback := o.rollBack(ctx)
	actions := o.actions(ctx)
	s.Require().Len(actions, 1)
	s.Equal(&rollback.ID, actions[0].ChangePointID)
}

func (s *OutcomeVerificationServiceSuite) TestOutcomeOfAWatchedRecovery() {
	ctx, tdb := s.SetupTestDatabase()
	o := s.newOutcomeVerificationServiceFixture(ctx, tdb)
	o.rollBack(ctx)

	outcome := o.verify(ctx)
	s.Equal(ov.RecoveryVerdictRecovered, outcome.RecoveryVerdict)
	s.Equal(&o.observed.ID, outcome.SituationID)
	s.Require().Len(o.changed, 1)
	s.Equal(outcome.ID, o.changed[0].OutcomeVerificationID)
	s.True(outcome.EvaluatedAt.Equal(o.changed[0].EvaluatedAt), "the event carries the evidence watermark")

	evaluatedAt := outcome.EvaluatedAt
	o.watches.clock.Advance(time.Minute)
	s.Require().NoError(o.outcomes.VerifyWatchOutcome(ctx, o.watch.ID))
	s.True(evaluatedAt.Equal(o.outcome(ctx).EvaluatedAt), "verifying the same evidence again changes nothing")
	s.Len(o.changed, 1)

	_, statedErr := o.outcomes.SetSituationOutcome(o.responder(ctx), o.observed.ID, rez.SetSituationOutcomeParams{Verdict: ov.RecoveryVerdictUnknown})
	s.ErrorIs(statedErr, errs.ErrConflict, "a measured recovery is not stated over")
}

func (s *OutcomeVerificationServiceSuite) TestALateFinishWithdrawsAMeasuredRecovery() {
	ctx, tdb := s.SetupTestDatabase()
	w := s.newLateFinishWatchFindingObservationSourceFixture(ctx, tdb)
	watchFixture, situationFixture, watch, finding := w.watches, w.situations, w.watch, w.finding
	s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	situation := w.situation(ctx)
	outcomes := NewOutcomeVerificationService(watchFixture.tdb, watchFixture.clock, s.nopMessageQueue())
	responder := watchFixture.responderContext(ctx)
	listOutcomes := func() *rez.SituationOutcomes {
		listed, listErr := outcomes.ListSituationOutcomes(ctx, situation.ID)
		s.Require().NoError(listErr)
		return listed
	}

	// Without a finish, the regression is not seen to recover by its recovery deadline.
	deadline := watches.RecoveryDeadline(watches.RecoveryEndsAt(watch.Check.Thresholds(), *watch.ConfirmedAt))
	watch = watchFixture.readAt(ctx, watch, deadline)
	s.Require().Equal(schematypes.WatchStatusRecoveryUnverified, watch.Status)
	s.Require().NoError(outcomes.VerifyWatchOutcome(ctx, watch.ID))
	measured := listOutcomes()
	s.Require().Equal(rez.SituationRecoveryMeasured, measured.RecoverySource)
	s.Require().Len(measured.Verifications, 1)
	_, blockedErr := outcomes.SetSituationOutcome(responder, situation.ID, rez.SetSituationOutcomeParams{Verdict: ov.RecoveryVerdictRecovered})
	s.Require().ErrorIs(blockedErr, errs.ErrConflict)

	watch = watchFixture.finish(ctx, watch, s.changesAt(1), deadline.Add(time.Minute))
	s.Require().Equal(schematypes.WatchStatusClear, watch.Status)
	s.Require().NoError(outcomes.VerifyWatchOutcome(ctx, watch.ID))

	withdrawn := listOutcomes()
	s.Equal(rez.SituationRecoveryDefaultUnknown, withdrawn.RecoverySource, "a regression no longer confirmed measures nothing")
	s.Empty(withdrawn.Verifications)
	watched, watchedErr := watchFixture.watchService.ListWatchOutcomes(ctx, rez.ListWatchOutcomesParams{SituationID: &situation.ID})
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
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	target := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5, checkout)}})
	source := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-latency", 2, checkout)}})

	reference := "slack:message:C1:1700000000.000100"
	params := rez.RecordSituationActionParams{
		Reference:  &reference,
		Kind:       sae.ActionKindConfig,
		Title:      "Raised the connection pool limit",
		OccurredAt: situationTestStart.Add(10 * time.Minute),
		Remedial:   true,
	}
	recorded, recordErr := f.situations.RecordSituationAction(ctx, source.ID, params)
	s.Require().NoError(recordErr)
	s.Equal(sae.ActionOriginHuman, *recorded.ActionOrigin)
	s.Equal(sae.RemedialIntentHumanStated, *recorded.RemedialIntent)
	s.NotNil(recorded.AuthorID)
	retried, retryErr := f.situations.RecordSituationAction(ctx, source.ID, params)
	s.Require().NoError(retryErr)
	s.Equal(recorded.ID, retried.ID, "a retry with the same reference records it once")

	tenantID, _ := execution.GetContext(ctx).TenantID()
	_, systemErr := f.situations.RecordSituationAction(execution.NewTenantContext(ctx, tenantID), source.ID, params)
	s.ErrorIs(systemErr, errs.ErrForbidden, "only a person records an action")

	_, mergeErr := f.situations.MergeSituations(ctx, rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID})
	s.Require().NoError(mergeErr)
	merged, listErr := f.situations.ListSituationActions(ctx, target.ID)
	s.Require().NoError(listErr)
	s.Require().Len(merged, 1, "the merged situation's actions are the target's")
	s.Equal(recorded.ID, merged[0].ID)
	_, closedErr := f.situations.RecordSituationAction(ctx, source.ID, params)
	s.ErrorIs(closedErr, errs.ErrConflict, "a merged situation takes no actions")

	outcomeService := NewOutcomeVerificationService(tdb, f.clock, s.nopMessageQueue())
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
func (s *dbTestSuite) nopMessageQueue() *mocks.MockMessageQueue {
	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		Return(nil).
		Maybe()
	return messageQueue
}
