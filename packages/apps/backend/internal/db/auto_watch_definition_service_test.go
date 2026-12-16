package db

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type AutoWatchDefinitionServiceSuite struct {
	dbTestSuite
}

func TestAutoWatchDefinitionServiceSuite(t *testing.T) {
	suite.Run(t, &AutoWatchDefinitionServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// watchReader is a metrics installation reading datasource that verifies every definition except one whose
// request metric is failingWatchMetric, and finds zero traffic on matched series for idleWatchMetric.
type watchReader struct {
	*briefInstallation
	datasource    string
	verifications int
	// readBuckets answers bucket reads; without it a bucket read fails. bucketReads records each read's params.
	readBuckets func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error)
	bucketReads []integrations.WatchBucketReadParams
	// sample is the series sample each verification returns.
	sample []map[string]string
}

const (
	failingWatchMetric = "unknown_requests_total"
	idleWatchMetric    = "idle_requests_total"
)

var _ integrations.WatchMetricReader = (*watchReader)(nil)

func (r *watchReader) VerifyWatchMetric(_ context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	r.verifications++
	result := schematypes.WatchVerification{CheckedAt: params.End, Datasource: r.datasource, SeriesCount: 2, Requests: 1000, Errors: 4}
	switch params.Definition.RequestMetric {
	case failingWatchMetric:
		result = schematypes.WatchVerification{CheckedAt: params.End, Datasource: r.datasource, Failure: schematypes.WatchVerificationNoRequestSeries}
	case idleWatchMetric:
		result = schematypes.WatchVerification{CheckedAt: params.End, Datasource: r.datasource, SeriesCount: 2}
	}
	return &integrations.WatchMetricVerification{Result: result, SeriesSample: r.sample}, nil
}

func (r *watchReader) ReadWatchBuckets(_ context.Context, params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	r.bucketReads = append(r.bucketReads, params)
	if r.readBuckets == nil {
		return nil, errors.New("the reader reads no buckets")
	}
	return r.readBuckets(params)
}

func (r *watchReader) WatchDatasource() (string, error) {
	return r.datasource, nil
}

// installWatchReader stores a metrics installation and returns its reader.
func (f *autoWatchDefinitionServiceFixture) installWatchReader(ctx context.Context) *watchReader {
	createIntegration := f.tdb.Client(ctx).Integration.Create().
		SetProvider("metrics").
		SetName("metrics").
		SetDisplayName("Metrics").
		SetProviderInstallationRef(uuid.NewString()).
		SetInstallationConfig([]byte(`{}`))
	intg, createErr := createIntegration.Save(ctx)
	f.s.Require().NoError(createErr)
	installation := &briefInstallation{intg: intg, capabilities: []string{integrations.CapabilityWatchMetrics}}
	reader := &watchReader{briefInstallation: installation, datasource: "prometheus:metrics"}
	f.installed = append(f.installed, reader)
	return reader
}

// watchCheck is an error ratio check reading requestMetric, with errors matched by label.
func (s *dbTestSuite) watchCheck(integrationID uuid.UUID, requestMetric string) schematypes.WatchCheckConfig {
	return schematypes.WatchCheckConfig{
		Kind: schematypes.WatchCheckProviderRead,
		ProviderRead: &schematypes.WatchProviderReadCheck{
			IntegrationID: integrationID,
			Read:          schematypes.WatchReadErrorRatio,
			ErrorRatio: &schematypes.RequestErrorRatioRead{
				RequestMetric: requestMetric,
				ServiceMatchers: []schematypes.WatchLabelMatcher{
					{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: "checkout"},
				},
				Errors: schematypes.WatchErrorDefinition{
					Kind:          schematypes.WatchErrorLabelMatch,
					ErrorMatchers: []schematypes.WatchLabelMatcher{{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."}},
				},
			},
		},
	}
}

// autoWatchDefinitionServiceFixture records deployments and creates watches on them, for the suites that test watches.
type autoWatchDefinitionServiceFixture struct {
	s         *dbTestSuite
	tdb       rez.Database
	installed []rez.InstalledIntegration
	// installations serves installed.
	installations *mocks.MockIntegrationService
	reader        *watchReader
	service       *AutoWatchDefinitionService
	deploys       *ServiceChangesSuite
	changes       *serviceChangesFixture
	production    uuid.UUID
}

func (s *dbTestSuite) newAutoWatchDefinitionServiceFixture(ctx context.Context, tdb rez.Database) *autoWatchDefinitionServiceFixture {
	// Deployments are recorded through the service changes suite's fixture, which projects them as the webhook
	// integration reports them.
	deploys := &ServiceChangesSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}}
	deploys.SetT(s.T())
	f := &autoWatchDefinitionServiceFixture{
		s:          s,
		tdb:        tdb,
		deploys:    deploys,
		changes:    deploys.newServiceChangesFixture(ctx, tdb),
		production: s.ProductionEnvironmentID(ctx, tdb),
	}
	f.installations = s.installedIntegrations(&f.installed)
	f.service = NewAutoWatchDefinitionService(tdb, test.NewClock(changesTestStart), f.installations)
	f.reader = f.installWatchReader(ctx)
	return f
}

// deploy records a deployment of the service to the segment of production, nil for none.
func (f *autoWatchDefinitionServiceFixture) deploy(ctx context.Context, id, service string, segmentID *uuid.UUID) *ent.ChangePoint {
	deployment := testDeployment{id: id, service: service, environment: "production", segmentID: segmentID, status: "succeeded", at: f.s.changesAt(0)}
	return f.changes.deploy(ctx, deployment)
}

// deployTo records a deployment of the service to the environment.
func (f *autoWatchDefinitionServiceFixture) deployTo(ctx context.Context, id, service string, environmentID uuid.UUID) *ent.ChangePoint {
	deployment := testDeployment{id: id, service: service, environmentID: environmentID, status: "succeeded", at: f.s.changesAt(0)}
	return f.changes.deploy(ctx, deployment)
}

func (f *autoWatchDefinitionServiceFixture) serviceID(ctx context.Context, service string) uuid.UUID {
	return f.changes.serviceEntityID(ctx, service)
}

// define creates a definition scoped to the service in production.
func (f *autoWatchDefinitionServiceFixture) define(ctx context.Context, serviceID uuid.UUID) *ent.AutoWatchDefinition {
	return f.scoped(ctx, rez.WatchScopeParams{EnvironmentID: &f.production, EntityID: &serviceID})
}

// scoped creates a definition with the scope.
func (f *autoWatchDefinitionServiceFixture) scoped(ctx context.Context, scope rez.WatchScopeParams) *ent.AutoWatchDefinition {
	params := rez.CreateAutoWatchDefinitionParams{
		Title: "Error rate",
		Scope: scope,
		Check: f.s.watchCheck(f.reader.intg.ID, "http_requests_total"),
	}
	created, createErr := f.service.CreateAutoWatchDefinition(ctx, params)
	f.s.Require().NoError(createErr)
	return created
}

// edit replaces the definition's metric definition, keeping its title and scope.
func (f *autoWatchDefinitionServiceFixture) edit(ctx context.Context, config *ent.AutoWatchDefinition, requestMetric string) (*ent.AutoWatchDefinition, error) {
	params := rez.UpdateAutoWatchDefinitionParams{
		Title: config.Title,
		Scope: rez.WatchScopeParams{EnvironmentID: config.EnvironmentID, EntityID: config.KnowledgeEntityID},
		Check: f.s.watchCheck(f.reader.intg.ID, requestMetric),
	}
	return f.service.UpdateAutoWatchDefinition(ctx, config.ID, params)
}

// matched are the definitions the deployment matches.
func (f *autoWatchDefinitionServiceFixture) matched(ctx context.Context, deployment *ent.ChangePoint) []uuid.UUID {
	matches, matchErr := f.service.MatchAutoWatchDefinitions(ctx, deployment.ID)
	f.s.Require().NoError(matchErr)
	ids := make([]uuid.UUID, len(matches))
	for i, match := range matches {
		ids[i] = match.Definition.ID
	}
	return ids
}

// adminContext is the fixture's tenant as an admin.
func (f *autoWatchDefinitionServiceFixture) adminContext(ctx context.Context) context.Context {
	return f.userContext(ctx, userauthsession.RoleAdmin)
}

func (f *autoWatchDefinitionServiceFixture) userContext(ctx context.Context, role userauthsession.Role) context.Context {
	tenantID, _ := execution.GetContext(ctx).TenantID()
	return execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: uuid.New(), TenantID: tenantID, Role: role})
}

func (f *autoWatchDefinitionServiceFixture) segment(ctx context.Context, parentID *uuid.UUID, displayName string) uuid.UUID {
	return f.s.CreateEnvironmentSegment(ctx, f.tdb, f.production, parentID, displayName)
}

func (f *autoWatchDefinitionServiceFixture) get(ctx context.Context, id uuid.UUID) *ent.AutoWatchDefinition {
	config, getErr := f.service.GetAutoWatchDefinition(ctx, id)
	f.s.Require().NoError(getErr)
	return config
}

func (s *AutoWatchDefinitionServiceSuite) TestVerificationGatesReads() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAutoWatchDefinitionServiceFixture(ctx, tdb)
	f.deploy(ctx, "d-1", "checkout", nil)
	serviceID := f.serviceID(ctx, "checkout")

	created := f.define(ctx, serviceID)
	s.Equal("shadow", created.Mode.String(), "a watch starts in shadow mode")
	s.NotNil(created.VerifiedAt, "saving a definition verifies it")
	s.True(created.Verification.Verified())
	s.Require().NotNil(created.Edges.ObservationSource)
	s.Equal(ent.ObservationSourceKindAutoWatchDefinition, created.Edges.ObservationSource.Kind())

	edited, editErr := f.edit(ctx, created, failingWatchMetric)
	s.Require().NoError(editErr)
	s.Nil(edited.VerifiedAt, "editing clears verification, and a failing definition enables no reads")
	s.Equal(schematypes.WatchVerificationNoRequestSeries, edited.Verification.Failure)
	s.Equal(failingWatchMetric, edited.Check.ProviderRead.ErrorRatio.RequestMetric)

	fixed, fixErr := f.edit(ctx, created, "http_requests_total")
	s.Require().NoError(fixErr)
	s.NotNil(fixed.VerifiedAt)
}

func (s *AutoWatchDefinitionServiceSuite) TestZeroTrafficFailsAWatchAsNoRequestSeries() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAutoWatchDefinitionServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	config := f.define(ctx, f.serviceID(ctx, "checkout"))

	idle, editErr := f.edit(ctx, config, idleWatchMetric)
	s.Require().NoError(editErr)
	s.Nil(idle.VerifiedAt)
	s.Equal(schematypes.WatchVerification{
		CheckedAt:   idle.Verification.CheckedAt,
		Failure:     schematypes.WatchVerificationNoRequestSeries,
		Datasource:  f.reader.datasource,
		SeriesCount: 2,
	}, idle.Verification, "matched series without requests fail as they did before zero traffic was reported")
}

// eligibility is the read eligibility of the config among the deployment's matches.
func (f *autoWatchDefinitionServiceFixture) eligibility(ctx context.Context, deployment *ent.ChangePoint, configID uuid.UUID) rez.WatchReadEligibility {
	matches, matchErr := f.service.MatchAutoWatchDefinitions(ctx, deployment.ID)
	f.s.Require().NoError(matchErr)
	for _, match := range matches {
		if match.Definition.ID == configID {
			return match.Eligibility
		}
	}
	f.s.FailNow("the deployment matched no such watch")
	return ""
}

func (s *AutoWatchDefinitionServiceSuite) TestReadsNeedAVerificationOfTheCurrentDatasource() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAutoWatchDefinitionServiceFixture(ctx, tdb)
	deployment := f.deploy(ctx, "d-1", "checkout", nil)
	config := f.define(ctx, f.serviceID(ctx, "checkout"))
	s.Equal(rez.WatchReadEligible, f.eligibility(ctx, deployment, config.ID))

	f.reader.datasource = "prometheus:other"
	s.Equal(rez.WatchReadStaleDatasource, f.eligibility(ctx, deployment, config.ID),
		"a verification against the previous datasource enables no reads")
	_, verifyErr := f.service.VerifyAutoWatchDefinition(ctx, config.ID)
	s.Require().NoError(verifyErr)
	s.Equal(rez.WatchReadEligible, f.eligibility(ctx, deployment, config.ID))

	_, editErr := f.edit(ctx, config, failingWatchMetric)
	s.Require().NoError(editErr)
	s.Equal(rez.WatchReadNotVerified, f.eligibility(ctx, deployment, config.ID))

	f.installed = nil
	s.Equal(rez.WatchReadIntegrationRemoved, f.eligibility(ctx, deployment, config.ID),
		"a definition whose installation was removed says so")
}

func (s *AutoWatchDefinitionServiceSuite) TestMatchByScope() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAutoWatchDefinitionServiceFixture(ctx, tdb)
	staging := f.changes.stagingEnvironment(ctx)
	f.deploy(ctx, "setup", "checkout", nil)
	checkoutID := f.serviceID(ctx, "checkout")

	production := f.scoped(ctx, rez.WatchScopeParams{EnvironmentID: &f.production})
	checkout := f.scoped(ctx, rez.WatchScopeParams{EntityID: &checkoutID})
	both := f.define(ctx, checkoutID)
	twin := f.define(ctx, checkoutID)

	s.ElementsMatch([]uuid.UUID{production.ID, checkout.ID, both.ID, twin.ID}, f.matched(ctx, f.deploy(ctx, "checkout-prod", "checkout", nil)),
		"several definitions may have equal scopes")
	s.Equal([]uuid.UUID{production.ID}, f.matched(ctx, f.deploy(ctx, "payments-prod", "payments", nil)),
		"a scope with only an environment matches every deployment there")
	s.Equal([]uuid.UUID{checkout.ID}, f.matched(ctx, f.deployTo(ctx, "checkout-staging", "checkout", staging)),
		"a scope with only an entity matches a deployment of it in any environment")
	s.Empty(f.matched(ctx, f.deployTo(ctx, "payments-staging", "payments", staging)))
	us := f.segment(ctx, nil, "US")
	cell := f.segment(ctx, &us, "Cell 1")
	s.ElementsMatch([]uuid.UUID{production.ID, checkout.ID, both.ID, twin.ID}, f.matched(ctx, f.deploy(ctx, "checkout-cell", "checkout", &cell)),
		"a deployment to a segment matches its environment's definitions")

	_, unscopedErr := f.service.CreateAutoWatchDefinition(ctx, rez.CreateAutoWatchDefinitionParams{
		Title: "Everything",
		Check: s.watchCheck(f.reader.intg.ID, "http_requests_total"),
	})
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(unscopedErr), "a scope names an environment, an entity or both")
}

func (s *AutoWatchDefinitionServiceSuite) TestNoticesAreEnabledByAnAdminForAVerifiedWatch() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	config := f.define(ctx, f.serviceID(ctx, "checkout"))

	_, failErr := f.edit(ctx, config, failingWatchMetric)
	s.Require().NoError(failErr)
	_, unverifiedErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(ctx), config.ID, awd.ModeNoticesEnabled)
	s.Equal(errs.CodeConflict, errs.CodeOf(unverifiedErr), "notices need a verified definition")

	_, passErr := f.edit(ctx, config, "http_requests_total")
	s.Require().NoError(passErr)
	_, memberErr := f.service.SetAutoWatchDefinitionMode(f.userContext(ctx, userauthsession.RoleMember), config.ID, awd.ModeNoticesEnabled)
	s.Equal(errs.CodeForbidden, errs.CodeOf(memberErr))

	enabled, enableErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(ctx), config.ID, awd.ModeNoticesEnabled)
	s.Require().NoError(enableErr)
	s.Equal(awd.ModeNoticesEnabled, enabled.Mode, "no shadow watch is needed")

	shadow, shadowErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(ctx), config.ID, awd.ModeShadow)
	s.Require().NoError(shadowErr)
	s.Equal(awd.ModeShadow, shadow.Mode)
}

func (s *AutoWatchDefinitionServiceSuite) TestAnAdminDisablesAndEnablesAWatch() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	serviceID := f.serviceID(ctx, "checkout")
	config := f.define(ctx, serviceID)
	_, noticesErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(ctx), config.ID, awd.ModeNoticesEnabled)
	s.Require().NoError(noticesErr)

	_, memberErr := f.service.SetAutoWatchDefinitionEnabled(f.userContext(ctx, userauthsession.RoleMember), config.ID, false)
	s.Equal(errs.CodeForbidden, errs.CodeOf(memberErr))

	disabled, disableErr := f.service.SetAutoWatchDefinitionEnabled(f.adminContext(ctx), config.ID, false)
	s.Require().NoError(disableErr)
	s.NotNil(disabled.DisabledAt)
	s.Equal(awd.ModeNoticesEnabled, disabled.Mode)
	s.Equal(config.Edges.ObservationSource.ID, disabled.Edges.ObservationSource.ID, "a disabled watch keeps its observation source")
	s.Empty(f.watchesOf(ctx, f.phase(ctx, "while-disabled", projections.DeploymentStatusSucceeded, s.changesAt(10))), "a disabled watch runs nothing")

	enabled, enableErr := f.service.SetAutoWatchDefinitionEnabled(f.adminContext(ctx), config.ID, true)
	s.Require().NoError(enableErr)
	s.Nil(enabled.DisabledAt)
	s.Equal(awd.ModeNoticesEnabled, enabled.Mode, "enabling keeps the mode")
}
