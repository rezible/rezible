package db

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	eha "github.com/rezible/rezible/ent/entityhealthassessment"
	ehc "github.com/rezible/rezible/ent/entityhealthcheck"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type EntityHealthServiceSuite struct {
	dbTestSuite
}

func TestEntityHealthServiceSuite(t *testing.T) {
	suite.Run(t, &EntityHealthServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// healthStart is when the entity health fixtures' clock starts.
var healthStart = time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)

// entityHealthFixture configures health for a service in production, as an admin, reading the fixture's metrics
// installation.
type entityHealthFixture struct {
	s          *dbTestSuite
	tdb        rez.Database
	clock      *test.Clock
	service    *EntityHealthService
	production uuid.UUID
	entityID   uuid.UUID
	adminCtx   context.Context
	adminID    uuid.UUID
	// integrationID and datasource are the installation checks read and the datasource they preview.
	integrationID uuid.UUID
	datasource    string
	wakeUps       *entityHealthWakeUps
}

// entityHealthWakeUps records the check wake-ups a fixture's service inserts and cancels, shared by the fixture's
// copies. The n-th wake-up inserted is job n.
type entityHealthWakeUps struct {
	mu        sync.Mutex
	inserted  []jobs.RunEntityHealthCheck
	cancelled mapset.Set[int64]
	// failing is how many of the next insertions fail.
	failing int
}

func (w *entityHealthWakeUps) insert(wakeUp jobs.RunEntityHealthCheck) (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failing > 0 {
		w.failing--
		return 0, errors.New("insert failed")
	}
	w.inserted = append(w.inserted, wakeUp)
	return int64(len(w.inserted)), nil
}

func (w *entityHealthWakeUps) cancel(jobID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cancelled.Add(jobID)
}

// pending are the wake-ups inserted and not cancelled, in order.
func (w *entityHealthWakeUps) pending() []jobs.RunEntityHealthCheck {
	w.mu.Lock()
	defer w.mu.Unlock()
	var pending []jobs.RunEntityHealthCheck
	for i, wakeUp := range w.inserted {
		if !w.cancelled.Contains(int64(i + 1)) {
			pending = append(pending, wakeUp)
		}
	}
	return pending
}

// failNextInsert fails the next wake-up's insertion.
func (w *entityHealthWakeUps) failNextInsert() {
	w.failNextInserts(1)
}

// failNextInserts fails the next n wake-ups' insertions.
func (w *entityHealthWakeUps) failNextInserts(n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failing = n
}

// all are the wake-ups inserted, in order.
func (w *entityHealthWakeUps) all() []jobs.RunEntityHealthCheck {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.inserted)
}

// newEntityHealthFixture reads metrics through a watch reader installed in the fixture's own installations.
func (s *dbTestSuite) newEntityHealthFixture(ctx context.Context, tdb rez.Database) (*entityHealthFixture, *watchReader) {
	installed := &briefInstallations{}
	createIntegration := tdb.Client(ctx).Integration.Create().
		SetProvider("metrics").
		SetName("metrics").
		SetDisplayName("Metrics").
		SetProviderInstallationRef(uuid.NewString()).
		SetInstallationConfig([]byte(`{}`))
	intg, createErr := createIntegration.Save(ctx)
	s.Require().NoError(createErr)
	installation := &briefInstallation{intg: intg, capabilities: []string{integrations.CapabilityWatchMetrics}}
	reader := &watchReader{briefInstallation: installation, datasource: "prometheus:metrics"}
	installed.installed = append(installed.installed, reader)
	f := s.newEntityHealthFixtureWith(ctx, tdb, installed, intg.ID, reader.datasource)
	return f, reader
}

// newEntityHealthFixtureWith reads metrics through the installations, from the installation and datasource given.
func (s *dbTestSuite) newEntityHealthFixtureWith(ctx context.Context, tdb rez.Database, installed rez.InstalledIntegrationGetter, integrationID uuid.UUID, datasource string) *entityHealthFixture {
	clock := test.NewClock(healthStart)
	f := &entityHealthFixture{
		s:             s,
		tdb:           tdb,
		clock:         clock,
		production:    s.ProductionEnvironmentID(ctx, tdb),
		integrationID: integrationID,
		datasource:    datasource,
		wakeUps:       &entityHealthWakeUps{cancelled: mapset.NewSet[int64]()},
	}
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			s.Require().NotNil(ent.TxFromContext(ctx), "a wake-up is inserted in the transaction of the change it follows")
			wakeUp, isWakeUp := args.(jobs.RunEntityHealthCheck)
			s.Require().True(isWakeUp, "entity health inserts only check wake-ups")
			s.Require().True(wakeUp.WakeAt.Equal(opts.ScheduledAt), "a wake-up is scheduled at its time")
			jobID, insertErr := f.wakeUps.insert(wakeUp)
			if insertErr != nil {
				return nil, insertErr
			}
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{ID: jobID}}, nil
		}).
		Maybe()
	jobService.EXPECT().
		Cancel(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, jobID int64) error {
			s.Require().NotNil(ent.TxFromContext(ctx), "a wake-up is cancelled in the transaction of the change it follows")
			f.wakeUps.cancel(jobID)
			return nil
		}).
		Maybe()
	f.service = NewEntityHealthService(tdb, clock, jobService, installed)
	f.entityID = f.createService(ctx)
	f.adminID = uuid.New()
	tenantID, _ := execution.GetContext(ctx).TenantID()
	f.adminCtx = execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: f.adminID, TenantID: tenantID, Role: userauthsession.RoleAdmin})
	return f
}

func (f *entityHealthFixture) createService(ctx context.Context) uuid.UUID {
	createService := f.tdb.Client(ctx).KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service")
	service, createErr := createService.Save(ctx)
	f.s.Require().NoError(createErr)
	return service.ID
}

func (f *entityHealthFixture) scope() rez.EntityHealthScopeParams {
	return rez.EntityHealthScopeParams{EntityID: f.entityID, EnvironmentID: f.production}
}

// read selects the service's requests in production, with errors matched by status.
func (f *entityHealthFixture) read(requestMetric, service string) schematypes.RequestErrorRatioRead {
	return schematypes.RequestErrorRatioRead{
		RequestMetric: requestMetric,
		ServiceMatchers: []schematypes.WatchLabelMatcher{
			{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: service},
			{Label: "env", Op: schematypes.WatchMatcherOpEq, Value: "production"},
		},
		Errors: schematypes.WatchErrorDefinition{
			Kind:          schematypes.WatchErrorLabelMatch,
			ErrorMatchers: []schematypes.WatchLabelMatcher{{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."}},
		},
	}
}

// check is a new, confirmed check of at most 1% errors over the service's requests, with the default minimum.
func (f *entityHealthFixture) check(name, service string) rez.SaveEntityHealthCheckParams {
	return rez.SaveEntityHealthCheckParams{
		Name: name,
		Config: schematypes.EntityHealthCheckConfig{
			Kind: schematypes.EntityHealthCheckRequestErrorRatio,
			RequestErrorRatio: &schematypes.RequestErrorRatioObjectiveConfig{
				IntegrationID: f.integrationID,
				Datasource:    f.datasource,
				Read:          f.read("http_requests_total", service),
				MaxErrorRatio: 0.01,
			},
		},
		ScopeConfirmed: true,
	}
}

// kept is the stored check as a save keeps it, without a new confirmation.
func (f *entityHealthFixture) kept(check *ent.EntityHealthCheck) rez.SaveEntityHealthCheckParams {
	objective := *check.Config.RequestErrorRatio
	return rez.SaveEntityHealthCheckParams{
		ID:             &check.ID,
		Name:           check.Name,
		Responsibility: check.Responsibility,
		SegmentID:      check.EnvironmentSegmentID,
		Config:         schematypes.EntityHealthCheckConfig{Kind: check.Kind, RequestErrorRatio: &objective},
	}
}

func (f *entityHealthFixture) save(ctx context.Context, expectedVersion int, enabled bool, checks ...rez.SaveEntityHealthCheckParams) (*ent.EntityHealthProfile, error) {
	params := rez.SaveEntityHealthProfileParams{
		Scope:           f.scope(),
		ExpectedVersion: expectedVersion,
		Enabled:         enabled,
		Checks:          checks,
	}
	return f.service.SaveEntityHealthProfile(ctx, params)
}

func (f *entityHealthFixture) mustSave(expectedVersion int, enabled bool, checks ...rez.SaveEntityHealthCheckParams) *ent.EntityHealthProfile {
	profile, saveErr := f.save(f.adminCtx, expectedVersion, enabled, checks...)
	f.s.Require().NoError(saveErr)
	return profile
}

func (f *entityHealthFixture) profile() *ent.EntityHealthProfile {
	view, getErr := f.service.GetEntityHealthProfile(f.adminCtx, f.scope())
	f.s.Require().NoError(getErr)
	f.s.Require().NotNil(view.Profile)
	return view.Profile
}

// claim gives the check a live claim, as a poll holds while it reads.
func (f *entityHealthFixture) claim(ctx context.Context, checkID uuid.UUID) {
	setClaim := f.tdb.Client(ctx).EntityHealthCheck.UpdateOneID(checkID).
		SetClaimToken(uuid.New()).
		SetClaimExpiresAt(f.clock.Now().Add(time.Minute))
	f.s.Require().NoError(setClaim.Exec(ctx))
}

func (f *entityHealthFixture) getCheck(ctx context.Context, id uuid.UUID) *ent.EntityHealthCheck {
	return f.tdb.Client(ctx).EntityHealthCheck.GetX(ctx, id)
}

func (s *EntityHealthServiceSuite) TestPreviewReportsWhatTheReadSelects() {
	ctx, tdb := s.SetupTestDatabase()
	f, _ := s.newEntityHealthFixture(ctx, tdb)
	preview := func(requestMetric string) *rez.EntityHealthBindingPreview {
		params := rez.PreviewEntityHealthBindingParams{
			Scope:         f.scope(),
			IntegrationID: f.integrationID,
			Read:          f.read(requestMetric, "checkout"),
		}
		result, previewErr := f.service.PreviewEntityHealthBinding(f.adminCtx, params)
		s.Require().NoError(previewErr)
		return result
	}

	verified := preview("http_requests_total")
	s.True(verified.Verification.Verified())
	s.Equal(f.datasource, verified.Verification.Datasource)
	s.Equal(2, verified.Verification.SeriesCount)
	s.False(verified.ZeroTraffic)

	idle := preview(idleWatchMetric)
	s.True(idle.Verification.Verified(), "matched series without traffic may be saved")
	s.True(idle.ZeroTraffic, "with a warning")

	missing := preview(failingWatchMetric)
	s.False(missing.Verification.Verified(), "missing request series fail")
	s.False(missing.ZeroTraffic)
}

func (s *EntityHealthServiceSuite) TestSavesVersionTheWholeProfile() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)

	created := f.mustSave(0, true, f.check("Checkout errors", "checkout"))
	s.Equal(1, created.Version)
	s.True(created.Enabled)
	s.Require().NotNil(created.ActivatedAt)
	s.True(healthStart.Equal(*created.ActivatedAt))
	s.Require().Len(created.Edges.Checks, 1)
	check := created.Edges.Checks[0]
	s.Equal(float64(100), check.Config.RequestErrorRatio.MinRequests, "the default minimum applies")
	s.Require().NotNil(check.NextDueAt)
	s.True(healthStart.Add(12*time.Minute).Equal(*check.NextDueAt), "the first poll is due after a window and the ingestion delay")
	s.Equal(f.adminID, check.Attribution.ConfirmedBy)
	s.Equal(f.entityID, check.Attribution.EntityID)
	s.Equal(f.production, check.Attribution.EnvironmentID)
	s.Equal(1, reader.verifications, "the new binding is verified on save")

	unchanged := f.mustSave(1, true, f.kept(check))
	s.Equal(1, unchanged.Version, "a save that changes nothing is not an edit")

	f.claim(ctx, check.ID)
	f.clock.Advance(5 * time.Minute)
	stricter := f.kept(check)
	stricter.Config.RequestErrorRatio.MaxErrorRatio = 0.005
	edited := f.mustSave(1, true, stricter)
	s.Equal(2, edited.Version)
	s.Equal(1, reader.verifications, "a threshold edit reuses the binding's attribution")
	edit := f.getCheck(ctx, check.ID)
	s.Equal(0.005, edit.Config.RequestErrorRatio.MaxErrorRatio)
	s.True(check.Attribution.ConfirmedAt.Equal(edit.Attribution.ConfirmedAt))
	s.Nil(edit.ClaimToken, "an edit revokes the outstanding claim")
	s.True(healthStart.Add(17*time.Minute).Equal(*edit.NextDueAt), "the schedule restarts at the edit")

	_, staleErr := f.save(f.adminCtx, 1, false, f.kept(edit))
	s.Equal(errs.CodeConflict, errs.CodeOf(staleErr))
	s.Equal(2, f.profile().Version, "a stale save changes nothing")

	disabled := f.mustSave(2, false, f.kept(edit))
	s.Equal(3, disabled.Version)
	s.False(disabled.Enabled)
	s.Nil(disabled.ActivatedAt)
	s.Nil(f.getCheck(ctx, check.ID).NextDueAt)
}

func (s *EntityHealthServiceSuite) TestRemovedCheckKeepsItsHistory() {
	ctx, tdb := s.SetupTestDatabase()
	f, _ := s.newEntityHealthFixture(ctx, tdb)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"), f.check("Payments", "payments"))
	removed := profile.Edges.Checks[1]
	createAssessment := tdb.Client(ctx).EntityHealthAssessment.Create().
		SetProfileID(profile.ID).
		SetProfileVersion(profile.Version).
		SetCheckID(removed.ID).
		SetSubjectEntityID(f.entityID).
		SetEnvironmentID(f.production).
		SetKind(removed.Kind).
		SetConfig(removed.Config).
		SetVerdict(schematypes.EntityHealthHealthy).
		SetReasons([]schematypes.EntityHealthReason{}).
		SetSufficient(true).
		SetEvidence(schematypes.EntityHealthEvidence{Kind: removed.Kind}).
		SetEvidenceAt(healthStart.Add(10 * time.Minute)).
		SetRecordedAt(healthStart.Add(12 * time.Minute)).
		SetValidUntil(healthStart.Add(30 * time.Minute))
	assessment := createAssessment.SaveX(ctx)

	edited := f.mustSave(1, true, f.kept(profile.Edges.Checks[0]))

	s.Equal(2, edited.Version)
	s.Require().Len(edited.Edges.Checks, 1)
	s.Equal(profile.Edges.Checks[0].ID, edited.Edges.Checks[0].ID)
	s.NotNil(f.getCheck(ctx, removed.ID).RemovedAt, "a removed check keeps its row")
	kept := tdb.Client(ctx).EntityHealthAssessment.GetX(ctx, assessment.ID)
	s.Equal("payments", kept.Config.RequestErrorRatio.Read.ServiceMatchers[0].Value, "its assessments keep their rule")
}

func (s *EntityHealthServiceSuite) TestChangedBindingsNeedConfirmation() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	check := f.mustSave(0, true, f.check("Checkout", "checkout")).Edges.Checks[0]

	segmentID := s.CreateEnvironmentSegment(ctx, tdb, f.production, nil, "eu")
	resegmented := f.kept(check)
	resegmented.SegmentID = &segmentID
	_, segmentErr := f.save(f.adminCtx, 1, true, resegmented)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(segmentErr), "a changed scope needs confirmation")

	reselected := f.kept(check)
	reselected.Config.RequestErrorRatio.Read = f.read("http_requests_total", "checkout-api")
	_, selectorErr := f.save(f.adminCtx, 1, true, reselected)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(selectorErr), "changed selectors need confirmation")
	s.Equal(1, f.profile().Version, "a rejected save changes nothing")

	reader.datasource = "prometheus:other"
	resegmented.ScopeConfirmed = true
	_, datasourceErr := f.save(f.adminCtx, 1, true, resegmented)
	s.Equal(errs.CodeConflict, errs.CodeOf(datasourceErr), "the save requires the datasource the manager previewed")

	resegmented.Config.RequestErrorRatio.Datasource = reader.datasource
	confirmed := f.mustSave(1, true, resegmented)
	s.Equal(2, confirmed.Version)
	stored := f.getCheck(ctx, check.ID)
	s.Equal(&segmentID, stored.EnvironmentSegmentID)
	s.Equal(&segmentID, stored.Attribution.SegmentID, "the confirmation records the scope it confirmed")
	s.Equal("prometheus:other", stored.Attribution.Verification.Datasource)
}

func (s *EntityHealthServiceSuite) TestSaveRejectsInvalidChecks() {
	ctx, tdb := s.SetupTestDatabase()
	f, _ := s.newEntityHealthFixture(ctx, tdb)
	otherEnvironment := tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModeWatched).
		SaveX(ctx)
	foreignSegment := s.CreateEnvironmentSegment(ctx, tdb, otherEnvironment.ID, nil, "eu")
	archivedSegment := s.CreateEnvironmentSegment(ctx, tdb, f.production, nil, "us")
	tdb.Client(ctx).EnvironmentSegment.UpdateOneID(archivedSegment).SetArchivedAt(healthStart).ExecX(ctx)

	reordered := f.check("Checkout again", "checkout")
	matchers := reordered.Config.RequestErrorRatio.Read.ServiceMatchers
	reordered.Config.RequestErrorRatio.Read.ServiceMatchers = []schematypes.WatchLabelMatcher{matchers[1], matchers[0]}
	foreign := f.check("Foreign", "checkout")
	foreign.SegmentID = &foreignSegment
	archived := f.check("Archived", "checkout")
	archived.SegmentID = &archivedSegment
	failing := f.check("Failing", "checkout")
	failing.Config.RequestErrorRatio.Read.RequestMetric = failingWatchMetric
	unconfirmed := f.check("Unconfirmed", "checkout")
	unconfirmed.ScopeConfirmed = false

	cases := []struct {
		name   string
		checks []rez.SaveEntityHealthCheckParams
	}{
		{"no checks", nil},
		{"duplicate binding with matchers in another order", []rez.SaveEntityHealthCheckParams{f.check("Checkout", "checkout"), reordered}},
		{"segment of another environment", []rez.SaveEntityHealthCheckParams{foreign}},
		{"archived segment", []rez.SaveEntityHealthCheckParams{archived}},
		{"missing request series", []rez.SaveEntityHealthCheckParams{failing}},
		{"unconfirmed scope", []rez.SaveEntityHealthCheckParams{unconfirmed}},
	}
	for _, tc := range cases {
		_, saveErr := f.save(f.adminCtx, 0, true, tc.checks...)
		s.Equal(errs.CodeInvalidInput, errs.CodeOf(saveErr), tc.name)
	}
	s.False(tdb.Client(ctx).EntityHealthProfile.Query().ExistX(ctx), "no rejected save creates a profile")

	segmented := f.check("Checkout in eu", "checkout")
	euSegment := s.CreateEnvironmentSegment(ctx, tdb, f.production, nil, "eu")
	segmented.SegmentID = &euSegment
	idle := f.check("Idle", "checkout")
	idle.Config.RequestErrorRatio.Read.RequestMetric = idleWatchMetric
	saved := f.mustSave(0, true, f.check("Checkout", "checkout"), segmented, idle)
	s.Len(saved.Edges.Checks, 3, "the same read in another scope, and a read with zero traffic, are accepted")
}

func (s *EntityHealthServiceSuite) TestSaveNeedsAnAdminInTheTenant() {
	ctx, tdb := s.SetupTestDatabase()
	f, _ := s.newEntityHealthFixture(ctx, tdb)
	tenantID, _ := execution.GetContext(ctx).TenantID()
	memberCtx := execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: uuid.New(), TenantID: tenantID, Role: userauthsession.RoleMember})

	_, memberErr := f.save(memberCtx, 0, false, f.check("Checkout", "checkout"))
	s.Equal(errs.CodeForbidden, errs.CodeOf(memberErr))
	_, systemErr := f.save(ctx, 0, false, f.check("Checkout", "checkout"))
	s.Equal(errs.CodeForbidden, errs.CodeOf(systemErr), "only a person confirms attribution")

	f.mustSave(0, false, f.check("Checkout", "checkout"))
	otherCtx, other := s.NewIdentity(tdb, "other")
	otherAdmin := &ent.UserAuthSession{UserID: other.Session.UserID, TenantID: other.Session.TenantID, Role: userauthsession.RoleAdmin}
	otherAdminCtx := execution.NewUserContext(otherCtx, otherAdmin)
	_, getErr := f.service.GetEntityHealthProfile(otherAdminCtx, f.scope())
	s.Equal(errs.CodeNotFound, errs.CodeOf(getErr), "another tenant cannot see the profile")
	_, saveErr := f.service.SaveEntityHealthProfile(otherAdminCtx, rez.SaveEntityHealthProfileParams{
		Scope:  f.scope(),
		Checks: []rez.SaveEntityHealthCheckParams{f.check("Checkout", "checkout")},
	})
	s.Equal(errs.CodeNotFound, errs.CodeOf(saveErr), "nor configure its entity")

	_, missingErr := f.service.SaveEntityHealthProfile(f.adminCtx, rez.SaveEntityHealthProfileParams{
		Scope:  rez.EntityHealthScopeParams{EntityID: f.entityID},
		Checks: []rez.SaveEntityHealthCheckParams{f.check("Checkout", "checkout")},
	})
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(missingErr), "the environment is required")
}

func (s *EntityHealthServiceSuite) TestEnabledChecksAreLimitedPerTenant() {
	ctx, tdb := s.SetupTestDatabase()
	f, _ := s.newEntityHealthFixture(ctx, tdb)
	services := []string{"a", "b", "c", "d"}
	var checks []rez.SaveEntityHealthCheckParams
	for _, service := range services {
		checks = append(checks, f.check(service, service))
	}
	f.mustSave(0, true, checks...)

	second := *f
	second.entityID = f.createService(ctx)
	second.mustSave(0, false, f.check("e", "e"), f.check("f", "f"))
	_, limitErr := second.save(f.adminCtx, 1, true, second.kept(second.profile().Edges.Checks[0]), second.kept(second.profile().Edges.Checks[1]))
	s.Equal(errs.CodeConflict, errs.CodeOf(limitErr), "six enabled checks exceed the limit")
	enabled := second.mustSave(1, true, second.kept(second.profile().Edges.Checks[0]))
	s.True(enabled.Enabled, "the fifth check fits")

	// Two profiles saved at once cannot together exceed the limit.
	f.mustSave(1, false, checks...)
	second.mustSave(2, false, second.kept(second.profile().Edges.Checks[0]))
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, fixture := range []*entityHealthFixture{f, &second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			current := fixture.profile()
			kept := []rez.SaveEntityHealthCheckParams{fixture.kept(current.Edges.Checks[0])}
			for _, service := range []string{"x", "y"} {
				kept = append(kept, fixture.check(service, service+uuid.NewString()))
			}
			_, results[i] = fixture.save(fixture.adminCtx, current.Version, true, kept...)
		}()
	}
	wg.Wait()
	succeeded := 0
	for _, result := range results {
		if result == nil {
			succeeded++
		} else {
			s.Equal(errs.CodeConflict, errs.CodeOf(result))
		}
	}
	s.Equal(1, succeeded, "only one of two saves of three checks fits")
	countEnabled := tdb.Client(ctx).EntityHealthCheck.Query().
		Where(ehc.RemovedAtIsNil(), ehc.NextDueAtNotNil())
	s.Equal(3, countEnabled.CountX(ctx))
}

func (s *EntityHealthServiceSuite) TestEnablingNeedsAWatchedEnvironmentAndCurrentDatasource() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	tdb.Client(ctx).Environment.UpdateOneID(f.production).SetWatchMode(environment.WatchModePassive).ExecX(ctx)

	_, passiveErr := f.save(f.adminCtx, 0, true, f.check("Checkout", "checkout"))
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(passiveErr))
	check := f.mustSave(0, false, f.check("Checkout", "checkout")).Edges.Checks[0]
	tdb.Client(ctx).Environment.UpdateOneID(f.production).SetWatchMode(environment.WatchModeWatched).ExecX(ctx)
	enabled := f.mustSave(1, true, f.kept(check))
	s.Equal(2, enabled.Version)

	reader.datasource = "prometheus:other"
	disabled := f.mustSave(2, false, f.kept(check))
	s.False(disabled.Enabled, "disabling needs no verification")
	_, enableErr := f.save(f.adminCtx, 3, true, f.kept(check))
	s.Equal(errs.CodeConflict, errs.CodeOf(enableErr), "enabling checks the installation still reads the verified datasource")
}

// recordAssessment stores an assessment of the check, recorded at recordedAt and citing the read, as the scheduled
// poll records one.
func (f *entityHealthFixture) recordAssessment(ctx context.Context, profile *ent.EntityHealthProfile, check *ent.EntityHealthCheck, recordedAt time.Time, readID *uuid.UUID) *ent.EntityHealthAssessment {
	createAssessment := f.tdb.Client(ctx).EntityHealthAssessment.Create().
		SetProfileID(profile.ID).
		SetProfileVersion(profile.Version).
		SetCheckID(check.ID).
		SetSubjectEntityID(profile.KnowledgeEntityID).
		SetEnvironmentID(profile.EnvironmentID).
		SetKind(check.Kind).
		SetConfig(check.Config).
		SetVerdict(schematypes.EntityHealthHealthy).
		SetReasons([]schematypes.EntityHealthReason{}).
		SetSufficient(true).
		SetEvidence(schematypes.EntityHealthEvidence{Kind: check.Kind}).
		SetEvidenceAt(recordedAt.Add(-2 * time.Minute)).
		SetRecordedAt(recordedAt).
		SetValidUntil(recordedAt.Add(18 * time.Minute)).
		SetNillableProviderReadID(readID)
	return createAssessment.SaveX(ctx)
}

// recordRead stores a session-less provider read made at createdAt by the tool.
func (f *entityHealthFixture) recordRead(ctx context.Context, tool string, createdAt time.Time) uuid.UUID {
	createRead := f.tdb.Client(ctx).ProviderRead.Create().
		SetToolName(tool).
		SetIntegrationID(f.integrationID).
		SetInput([]byte(`{}`)).
		SetStatus("succeeded").
		SetCreatedAt(createdAt)
	return createRead.SaveX(ctx).ID
}

func (s *EntityHealthServiceSuite) TestRetentionPrunesOldEvidenceAndKeepsCitations() {
	ctx, tdb := s.SetupTestDatabase()
	f, _ := s.newEntityHealthFixture(ctx, tdb)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	old := healthStart.Add(-31 * 24 * time.Hour)
	recent := healthStart.Add(-29 * 24 * time.Hour)
	client := tdb.Client(ctx)

	expiredRead := f.recordRead(ctx, entityHealthReadTool, old)
	expired := f.recordAssessment(ctx, profile, check, old, &expiredRead)
	keptRead := f.recordRead(ctx, entityHealthReadTool, old)
	kept := f.recordAssessment(ctx, profile, check, recent, &keptRead)
	unreferenced := f.recordRead(ctx, entityHealthReadTool, old)
	recentRead := f.recordRead(ctx, entityHealthReadTool, recent)
	otherTool := f.recordRead(ctx, watchReadTool, old)
	citedRead := f.recordRead(ctx, entityHealthReadTool, old)
	listedRead := f.recordRead(ctx, entityHealthReadTool, old)
	learning := client.OperationalLearning.Create().
		SetKind("note").
		SetOrigin("observed").
		SetBody("Checkout errors rise with the cache cold.").
		SetLastVerifiedAt(healthStart).
		SaveX(ctx)
	client.OperationalLearningEvidence.Create().
		SetLearningID(learning.ID).
		SetObservationKey("checkout-errors").
		SetProviderReadID(citedRead).
		SetCitedProviderReadIds([]uuid.UUID{listedRead}).
		ExecX(ctx)

	pruneErr := f.service.pruneEvidence(execution.NewSystemContext(ctx), jobs.PruneEntityHealthEvidence{})

	s.Require().NoError(pruneErr)
	s.False(client.EntityHealthAssessment.Query().Where(eha.ID(expired.ID)).ExistX(ctx), "an assessment past retention is pruned")
	s.True(client.EntityHealthAssessment.Query().Where(eha.ID(kept.ID)).ExistX(ctx))
	remaining := client.ProviderRead.Query().IDsX(ctx)
	s.ElementsMatch([]uuid.UUID{keptRead, recentRead, otherTool, citedRead, listedRead}, remaining,
		"old health reads go once nothing refers to them; a kept assessment, a citation, recent reads and other tools' reads stay")
	s.NotContains(remaining, expiredRead)
	s.NotContains(remaining, unreferenced)
}

func (s *EntityHealthServiceSuite) TestPreviewSamplesTheSeriesAndStaysInTheTenant() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	reader.sample = []map[string]string{{"service": "checkout", "env": "production"}}
	params := rez.PreviewEntityHealthBindingParams{
		Scope:         f.scope(),
		IntegrationID: f.integrationID,
		Read:          f.read("http_requests_total", "checkout"),
	}
	preview, previewErr := f.service.PreviewEntityHealthBinding(f.adminCtx, params)
	s.Require().NoError(previewErr)
	s.Equal(reader.sample, preview.SeriesSample)

	otherCtx, other := s.NewIdentity(tdb, "other")
	otherAdmin := &ent.UserAuthSession{UserID: other.Session.UserID, TenantID: other.Session.TenantID, Role: userauthsession.RoleAdmin}
	otherAdminCtx := execution.NewUserContext(otherCtx, otherAdmin)
	_, entityErr := f.service.PreviewEntityHealthBinding(otherAdminCtx, params)
	s.Equal(errs.CodeNotFound, errs.CodeOf(entityErr), "another tenant cannot preview the entity")

	otherHealth := *f
	otherHealth.production = s.ProductionEnvironmentID(otherCtx, tdb)
	otherHealth.entityID = otherHealth.createService(otherCtx)
	otherHealth.adminCtx = otherAdminCtx
	params.Scope = otherHealth.scope()
	_, installationErr := f.service.PreviewEntityHealthBinding(otherAdminCtx, params)
	s.Equal(errs.CodeNotFound, errs.CodeOf(installationErr), "nor read another tenant's installation")
	_, saveErr := otherHealth.save(otherAdminCtx, 0, false, otherHealth.check("Checkout", "checkout"))
	s.Equal(errs.CodeNotFound, errs.CodeOf(saveErr))
	s.Equal(1, reader.verifications, "a rejected installation is never read")
}
