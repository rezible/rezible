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
)

type AutoWatchDefinitionServiceSuite struct {
	test.Suite
}

func TestAutoWatchDefinitionServiceSuite(t *testing.T) {
	suite.Run(t, &AutoWatchDefinitionServiceSuite{Suite: test.NewSuite()})
}

// watchReader is a metrics installation reading datasource that verifies every definition except one whose
// request metric is failingWatchMetric.
type watchReader struct {
	*briefInstallation
	datasource    string
	verifications int
	// readBuckets answers bucket reads; without it a bucket read fails. bucketReads records each read's params.
	readBuckets func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error)
	bucketReads []integrations.WatchBucketReadParams
}

const failingWatchMetric = "unknown_requests_total"

var _ integrations.WatchMetricReader = (*watchReader)(nil)

func (r *watchReader) VerifyWatchMetric(_ context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	r.verifications++
	result := schematypes.WatchVerification{CheckedAt: params.End, Datasource: r.datasource, SeriesCount: 2, Requests: 1000, Errors: 4}
	if params.Definition.RequestMetric == failingWatchMetric {
		result = schematypes.WatchVerification{CheckedAt: params.End, Datasource: r.datasource, Failure: schematypes.WatchVerificationNoRequestSeries}
	}
	return &integrations.WatchMetricVerification{Result: result}, nil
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
func installWatchReader(ctx context.Context, s *test.Suite, tdb rez.Database, installed *briefInstallations) *watchReader {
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
	return reader
}

// watchCheck is an error ratio check reading requestMetric, with errors matched by label.
func watchCheck(integrationID uuid.UUID, requestMetric string) schematypes.WatchCheckConfig {
	return schematypes.WatchCheckConfig{
		Kind: schematypes.WatchCheckProviderRead,
		ProviderRead: &schematypes.WatchProviderReadCheck{
			IntegrationID: integrationID,
			Read:          schematypes.WatchReadErrorRatio,
			ErrorRatio: &schematypes.WatchErrorRatioRead{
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

// watchFixture records deployments and creates watches on them, for the suites that test watches.
type watchFixture struct {
	s          *test.Suite
	ctx        context.Context
	tdb        rez.Database
	installed  *briefInstallations
	reader     *watchReader
	service    *AutoWatchDefinitionService
	deploys    *ServiceChangesSuite
	changes    *changesFixture
	production uuid.UUID
}

func newWatchFixture(s *test.Suite) *watchFixture {
	ctx, tdb := s.SetupTestDatabase()
	installed := &briefInstallations{}
	// Deployments are recorded through the service changes suite's fixture, which projects them as the webhook
	// integration reports them.
	deploys := &ServiceChangesSuite{Suite: test.NewSuite()}
	deploys.SetT(s.T())
	return &watchFixture{
		s:          s,
		ctx:        ctx,
		tdb:        tdb,
		installed:  installed,
		reader:     installWatchReader(ctx, s, tdb, installed),
		service:    NewAutoWatchDefinitionService(tdb, test.NewClock(changesTestStart), installed),
		deploys:    deploys,
		changes:    deploys.newFixture(tdb),
		production: s.ProductionEnvironmentID(ctx, tdb),
	}
}

// deploy records a deployment of the service to the segment of production, nil for none.
func (f *watchFixture) deploy(id, service string, segmentID *uuid.UUID) *ent.ChangePoint {
	deployment := testDeployment{id: id, service: service, environment: "production", segmentID: segmentID, status: "succeeded", at: changesAt(0)}
	return f.deploys.deploy(f.ctx, f.tdb, f.changes, deployment)
}

// deployTo records a deployment of the service to the environment.
func (f *watchFixture) deployTo(id, service string, environmentID uuid.UUID) *ent.ChangePoint {
	deployment := testDeployment{id: id, service: service, environmentID: environmentID, status: "succeeded", at: changesAt(0)}
	return f.deploys.deploy(f.ctx, f.tdb, f.changes, deployment)
}

func (f *watchFixture) serviceID(service string) uuid.UUID {
	return f.deploys.serviceEntityID(f.ctx, f.tdb, service)
}

// define creates a definition scoped to the service in production.
func (f *watchFixture) define(serviceID uuid.UUID) *ent.AutoWatchDefinition {
	return f.scoped(rez.WatchScopeParams{EnvironmentID: &f.production, EntityID: &serviceID})
}

// scoped creates a definition with the scope.
func (f *watchFixture) scoped(scope rez.WatchScopeParams) *ent.AutoWatchDefinition {
	params := rez.CreateAutoWatchDefinitionParams{
		Title: "Error rate",
		Scope: scope,
		Check: watchCheck(f.reader.intg.ID, "http_requests_total"),
	}
	created, createErr := f.service.CreateAutoWatchDefinition(f.ctx, params)
	f.s.Require().NoError(createErr)
	return created
}

// edit replaces the definition's metric definition, keeping its title and scope.
func (f *watchFixture) edit(config *ent.AutoWatchDefinition, requestMetric string) (*ent.AutoWatchDefinition, error) {
	params := rez.UpdateAutoWatchDefinitionParams{
		Title: config.Title,
		Scope: rez.WatchScopeParams{EnvironmentID: config.EnvironmentID, EntityID: config.KnowledgeEntityID},
		Check: watchCheck(f.reader.intg.ID, requestMetric),
	}
	return f.service.UpdateAutoWatchDefinition(f.ctx, config.ID, params)
}

// matched are the definitions the deployment matches.
func (f *watchFixture) matched(deployment *ent.ChangePoint) []uuid.UUID {
	matches, matchErr := f.service.MatchAutoWatchDefinitions(f.ctx, deployment.ID)
	f.s.Require().NoError(matchErr)
	ids := make([]uuid.UUID, len(matches))
	for i, match := range matches {
		ids[i] = match.Definition.ID
	}
	return ids
}

// adminContext is the fixture's tenant as an admin.
func (f *watchFixture) adminContext() context.Context {
	return f.userContext(userauthsession.RoleAdmin)
}

func (f *watchFixture) userContext(role userauthsession.Role) context.Context {
	tenantID, _ := execution.GetContext(f.ctx).TenantID()
	return execution.NewUserContext(f.ctx, &ent.UserAuthSession{UserID: uuid.New(), TenantID: tenantID, Role: role})
}

func (f *watchFixture) segment(parentID *uuid.UUID, displayName string) uuid.UUID {
	return f.s.CreateEnvironmentSegment(f.ctx, f.tdb, f.production, parentID, displayName)
}

func (f *watchFixture) get(id uuid.UUID) *ent.AutoWatchDefinition {
	config, getErr := f.service.GetAutoWatchDefinition(f.ctx, id)
	f.s.Require().NoError(getErr)
	return config
}

func (s *AutoWatchDefinitionServiceSuite) TestVerificationGatesReads() {
	f := newWatchFixture(&s.Suite)
	f.deploy("d-1", "checkout", nil)
	serviceID := f.serviceID("checkout")

	created := f.define(serviceID)
	s.Equal("shadow", created.Mode.String(), "a watch starts in shadow mode")
	s.NotNil(created.VerifiedAt, "saving a definition verifies it")
	s.True(created.Verification.Verified())
	s.Require().NotNil(created.Edges.ObservationSource)
	s.Equal(ent.ObservationSourceKindAutoWatchDefinition, created.Edges.ObservationSource.Kind())

	edited, editErr := f.edit(created, failingWatchMetric)
	s.Require().NoError(editErr)
	s.Nil(edited.VerifiedAt, "editing clears verification, and a failing definition enables no reads")
	s.Equal(schematypes.WatchVerificationNoRequestSeries, edited.Verification.Failure)
	s.Equal(failingWatchMetric, edited.Check.ProviderRead.ErrorRatio.RequestMetric)

	fixed, fixErr := f.edit(created, "http_requests_total")
	s.Require().NoError(fixErr)
	s.NotNil(fixed.VerifiedAt)
}

// eligibility is the read eligibility of the config among the deployment's matches.
func (f *watchFixture) eligibility(deployment *ent.ChangePoint, configID uuid.UUID) rez.WatchReadEligibility {
	matches, matchErr := f.service.MatchAutoWatchDefinitions(f.ctx, deployment.ID)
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
	f := newWatchFixture(&s.Suite)
	deployment := f.deploy("d-1", "checkout", nil)
	config := f.define(f.serviceID("checkout"))
	s.Equal(rez.WatchReadEligible, f.eligibility(deployment, config.ID))

	f.reader.datasource = "prometheus:other"
	s.Equal(rez.WatchReadStaleDatasource, f.eligibility(deployment, config.ID),
		"a verification against the previous datasource enables no reads")
	_, verifyErr := f.service.VerifyAutoWatchDefinition(f.ctx, config.ID)
	s.Require().NoError(verifyErr)
	s.Equal(rez.WatchReadEligible, f.eligibility(deployment, config.ID))

	_, editErr := f.edit(config, failingWatchMetric)
	s.Require().NoError(editErr)
	s.Equal(rez.WatchReadNotVerified, f.eligibility(deployment, config.ID))

	f.installed.installed = nil
	s.Equal(rez.WatchReadIntegrationRemoved, f.eligibility(deployment, config.ID),
		"a definition whose installation was removed says so")
}

func (s *AutoWatchDefinitionServiceSuite) TestMatchByScope() {
	f := newWatchFixture(&s.Suite)
	staging := f.deploys.stagingEnvironment(f.ctx, f.tdb)
	f.deploy("setup", "checkout", nil)
	checkoutID := f.serviceID("checkout")

	production := f.scoped(rez.WatchScopeParams{EnvironmentID: &f.production})
	checkout := f.scoped(rez.WatchScopeParams{EntityID: &checkoutID})
	both := f.define(checkoutID)
	twin := f.define(checkoutID)

	s.ElementsMatch([]uuid.UUID{production.ID, checkout.ID, both.ID, twin.ID}, f.matched(f.deploy("checkout-prod", "checkout", nil)),
		"several definitions may have equal scopes")
	s.Equal([]uuid.UUID{production.ID}, f.matched(f.deploy("payments-prod", "payments", nil)),
		"a scope with only an environment matches every deployment there")
	s.Equal([]uuid.UUID{checkout.ID}, f.matched(f.deployTo("checkout-staging", "checkout", staging)),
		"a scope with only an entity matches a deployment of it in any environment")
	s.Empty(f.matched(f.deployTo("payments-staging", "payments", staging)))
	us := f.segment(nil, "US")
	cell := f.segment(&us, "Cell 1")
	s.ElementsMatch([]uuid.UUID{production.ID, checkout.ID, both.ID, twin.ID}, f.matched(f.deploy("checkout-cell", "checkout", &cell)),
		"a deployment to a segment matches its environment's definitions")

	_, unscopedErr := f.service.CreateAutoWatchDefinition(f.ctx, rez.CreateAutoWatchDefinitionParams{
		Title: "Everything",
		Check: watchCheck(f.reader.intg.ID, "http_requests_total"),
	})
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(unscopedErr), "a scope names an environment, an entity or both")
}

func (s *AutoWatchDefinitionServiceSuite) TestNoticesAreEnabledByAnAdminForAVerifiedWatch() {
	f := newWatchServiceFixture(&s.Suite)
	f.deploy("setup", "checkout", nil)
	config := f.define(f.serviceID("checkout"))

	_, failErr := f.edit(config, failingWatchMetric)
	s.Require().NoError(failErr)
	_, unverifiedErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(), config.ID, awd.ModeNoticesEnabled)
	s.Equal(errs.CodeConflict, errs.CodeOf(unverifiedErr), "notices need a verified definition")

	_, passErr := f.edit(config, "http_requests_total")
	s.Require().NoError(passErr)
	_, memberErr := f.service.SetAutoWatchDefinitionMode(f.userContext(userauthsession.RoleMember), config.ID, awd.ModeNoticesEnabled)
	s.Equal(errs.CodeForbidden, errs.CodeOf(memberErr))

	enabled, enableErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(), config.ID, awd.ModeNoticesEnabled)
	s.Require().NoError(enableErr)
	s.Equal(awd.ModeNoticesEnabled, enabled.Mode, "no shadow watch is needed")

	shadow, shadowErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(), config.ID, awd.ModeShadow)
	s.Require().NoError(shadowErr)
	s.Equal(awd.ModeShadow, shadow.Mode)
}

func (s *AutoWatchDefinitionServiceSuite) TestAnAdminDisablesAndEnablesAWatch() {
	f := newWatchServiceFixture(&s.Suite)
	f.deploy("setup", "checkout", nil)
	serviceID := f.serviceID("checkout")
	config := f.define(serviceID)
	_, noticesErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(), config.ID, awd.ModeNoticesEnabled)
	s.Require().NoError(noticesErr)

	_, memberErr := f.service.SetAutoWatchDefinitionEnabled(f.userContext(userauthsession.RoleMember), config.ID, false)
	s.Equal(errs.CodeForbidden, errs.CodeOf(memberErr))

	disabled, disableErr := f.service.SetAutoWatchDefinitionEnabled(f.adminContext(), config.ID, false)
	s.Require().NoError(disableErr)
	s.NotNil(disabled.DisabledAt)
	s.Equal(awd.ModeNoticesEnabled, disabled.Mode)
	s.Equal(config.Edges.ObservationSource.ID, disabled.Edges.ObservationSource.ID, "a disabled watch keeps its observation source")
	s.Empty(f.watchesOf(f.phase("while-disabled", projections.DeploymentStatusSucceeded, changesAt(10))), "a disabled watch runs nothing")

	enabled, enableErr := f.service.SetAutoWatchDefinitionEnabled(f.adminContext(), config.ID, true)
	s.Require().NoError(enableErr)
	s.Nil(enabled.DisabledAt)
	s.Equal(awd.ModeNoticesEnabled, enabled.Mode, "enabling keeps the mode")
}
