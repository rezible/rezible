package db

import (
	"context"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

// memberCtx is a member of the fixture's tenant who does not manage the organization.
func (f *entityHealthFixture) memberCtx(ctx context.Context) context.Context {
	tenantID, _ := execution.GetContext(ctx).TenantID()
	return execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: uuid.New(), TenantID: tenantID, Role: userauthsession.RoleMember})
}

func (f *entityHealthFixture) health(ctx context.Context) *rez.EntityHealth {
	health, getErr := f.service.GetEntityHealth(ctx, f.scope())
	f.s.Require().NoError(getErr)
	return health
}

func (f *entityHealthFixture) history(ctx context.Context, checkID *uuid.UUID) []*ent.EntityHealthAssessment {
	params := rez.ListEntityHealthAssessmentsParams{Scope: f.scope(), CheckID: checkID}
	listed, listErr := f.service.ListEntityHealthAssessments(ctx, params)
	f.s.Require().NoError(listErr)
	return listed.Data
}

func (s *EntityHealthServiceSuite) TestAnUnconfiguredLookupStoresAndSchedulesNothing() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)

	health := f.health(f.memberCtx(ctx))
	s.Equal(schematypes.EntityHealthUnknown, health.Verdict)
	s.Equal(rez.EntityHealthProfileUnconfigured, health.ProfileState)
	s.Equal([]schematypes.EntityHealthReason{schematypes.EntityHealthReasonUnconfigured}, health.Reasons)
	s.Nil(health.Profile)
	s.Zero(health.Total)
	s.Empty(f.history(ctx, nil))

	view, viewErr := f.service.GetEntityHealthProfile(f.adminCtx, f.scope())
	s.Require().NoError(viewErr)
	s.Nil(view.Profile, "an unconfigured entity has no profile to edit")
	s.Equal(f.production, view.Environment.ID)

	client := tdb.Client(ctx)
	s.False(client.EntityHealthProfile.Query().ExistX(ctx))
	s.False(client.EntityHealthCheck.Query().ExistX(ctx))
	s.False(client.EntityHealthAssessment.Query().ExistX(ctx))
	s.Empty(f.wakeUps.all(), "a lookup schedules no poll")
	s.Zero(reader.verifications)
	s.Empty(reader.bucketReads)
}

// Current health is derived at the time of the read: an expired assessment is unknown now, while history keeps
// the verdict it recorded. Neither read calls the provider.
func (s *EntityHealthServiceSuite) TestCurrentHealthExpiresWhileHistoryKeepsTheVerdict() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	reader.readBuckets = s.steady(5)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))
	verifications, reads := reader.verifications, len(reader.bucketReads)
	memberCtx := f.memberCtx(ctx)

	health := f.health(memberCtx)
	s.Equal(schematypes.EntityHealthHealthy, health.Verdict)
	s.Equal(1, health.Covered)
	s.Equal(1, health.Total)
	s.Require().Len(health.Checks, 1)
	s.Equal(check.ID, health.Checks[0].Check.ID)
	s.Require().NotNil(health.Checks[0].Latest)
	s.True(healthAt(30).Equal(health.Checks[0].Latest.ValidUntil))

	// No poll runs after 10:12; the 10:10 evidence expires at 10:30.
	f.clock.Set(healthAt(30))
	expired := f.health(memberCtx)
	s.Equal(schematypes.EntityHealthUnknown, expired.Verdict)
	s.Equal([]schematypes.EntityHealthReason{schematypes.EntityHealthReasonExpired}, expired.Reasons)
	s.Zero(expired.Covered)
	s.Equal(health.Checks[0].Latest.ID, expired.Checks[0].Latest.ID, "the expired assessment is still referenced")

	history := f.history(memberCtx, &check.ID)
	s.Require().Len(history, 1)
	s.Equal(schematypes.EntityHealthHealthy, history[0].Verdict, "history keeps the recorded verdict")
	detail, detailErr := f.service.GetEntityHealthAssessment(memberCtx, history[0].ID)
	s.Require().NoError(detailErr)
	s.Equal(schematypes.EntityHealthHealthy, detail.Assessment.Verdict)
	s.Equal(check.ID, detail.Assessment.Edges.Check.ID)
	s.Require().NotNil(detail.Evidence)
	s.NotNil(detail.Evidence.Requests, "the assessment cites its range read's queries")

	s.Equal(verifications, reader.verifications, "reads verify nothing")
	s.Len(reader.bucketReads, reads, "reads read no metrics")
}

func (s *EntityHealthServiceSuite) TestHistorySpansVersionsWhileCurrentHealthResets() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	reader.readBuckets = s.steady(5)
	v1 := f.mustSave(0, true, f.check("Checkout", "checkout"), f.check("Payments", "payments"))
	checkout, payments := v1.Edges.Checks[0], v1.Edges.Checks[1]
	f.pollAt(ctx, f.wakeUp(v1, checkout.ID, healthAt(12)), healthAt(12))
	f.pollAt(ctx, f.wakeUp(v1, payments.ID, healthAt(12)), healthAt(13))
	f.pollAt(ctx, f.lastWakeUp(), healthAt(22))

	f.clock.Set(healthAt(25))
	stricter := f.kept(checkout)
	stricter.Config.RequestErrorRatio.MaxErrorRatio = 0.001
	f.mustSave(1, true, stricter, f.kept(payments))

	health := f.health(ctx)
	s.Equal(schematypes.EntityHealthUnknown, health.Verdict, "the edit resets current evidence")
	s.Equal([]schematypes.EntityHealthReason{schematypes.EntityHealthReasonAwaitingFirstSample}, health.Reasons)
	for _, status := range health.Checks {
		s.Nil(status.Latest, "no version 1 assessment is current in version 2")
	}

	all := f.history(ctx, nil)
	s.Require().Len(all, 3)
	s.True(healthAt(20).Equal(all[0].EvidenceAt), "newest evidence first")
	s.Equal(payments.ID, all[0].CheckID)
	s.Len(f.history(ctx, &checkout.ID), 1)
}

func (s *EntityHealthServiceSuite) TestCurrentHealthShowsABindingInvalidNow() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	reader.readBuckets = s.steady(5)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))

	reader.datasource = "prometheus:other"
	health := f.health(ctx)
	s.Equal(schematypes.EntityHealthUnknown, health.Verdict, "a datasource change overrides fresh evidence")
	s.Equal([]schematypes.EntityHealthReason{schematypes.EntityHealthReasonBindingRevalidationRequired}, health.Reasons)
	view, viewErr := f.service.GetEntityHealthProfile(f.adminCtx, f.scope())
	s.Require().NoError(viewErr)
	s.Equal(map[uuid.UUID]schematypes.EntityHealthBindingInvalidation{
		check.ID: schematypes.EntityHealthBindingDatasourceChanged,
	}, view.InvalidBindings)
	s.Nil(f.getCheck(ctx, check.ID).InvalidatedAt, "a read records nothing")
}

func (s *EntityHealthServiceSuite) TestHealthReadsStayInTheTenant() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	reader.readBuckets = s.steady(5)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	f.pollAt(ctx, f.wakeUp(profile, profile.Edges.Checks[0].ID, healthAt(12)), healthAt(12))
	assessmentID := f.history(ctx, nil)[0].ID

	_, memberViewErr := f.service.GetEntityHealthProfile(f.memberCtx(ctx), f.scope())
	s.Equal(errs.CodeForbidden, errs.CodeOf(memberViewErr), "only a manager views the profile")

	otherCtx, other := s.NewIdentity(tdb, "other")
	otherAdmin := &ent.UserAuthSession{UserID: other.Session.UserID, TenantID: other.Session.TenantID, Role: userauthsession.RoleAdmin}
	otherCtx = execution.NewUserContext(otherCtx, otherAdmin)
	_, healthErr := f.service.GetEntityHealth(otherCtx, f.scope())
	s.Equal(errs.CodeNotFound, errs.CodeOf(healthErr))
	_, historyErr := f.service.ListEntityHealthAssessments(otherCtx, rez.ListEntityHealthAssessmentsParams{Scope: f.scope()})
	s.Equal(errs.CodeNotFound, errs.CodeOf(historyErr))
	_, assessmentErr := f.service.GetEntityHealthAssessment(otherCtx, assessmentID)
	s.Equal(errs.CodeNotFound, errs.CodeOf(assessmentErr))
	_, viewErr := f.service.GetEntityHealthProfile(otherCtx, f.scope())
	s.Equal(errs.CodeNotFound, errs.CodeOf(viewErr))

	_, missingErr := f.service.GetEntityHealth(ctx, rez.EntityHealthScopeParams{EntityID: f.entityID})
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(missingErr), "the environment is required")
}
