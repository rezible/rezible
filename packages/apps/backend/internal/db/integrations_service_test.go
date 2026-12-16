package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	in "github.com/rezible/rezible/ent/integration"
	iuis "github.com/rezible/rezible/ent/integrationuserinstallstate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
)

type IntegrationsServiceSuite struct {
	dbTestSuite
}

func TestIntegrationsServiceSuite(t *testing.T) {
	suite.Run(t, &IntegrationsServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// integrationsServiceFixture holds the database the IntegrationsServiceSuite tests use.
type integrationsServiceFixture struct {
	s   *IntegrationsServiceSuite
	tdb rez.Database
}

func (s *IntegrationsServiceSuite) newIntegrationsServiceFixture(ctx context.Context, tdb rez.Database) *integrationsServiceFixture {
	return &integrationsServiceFixture{s: s, tdb: tdb}
}

func (s *IntegrationsServiceSuite) newRegistry(defs ...rez.IntegrationDefinition) *integrations.Registry {
	reg, registryErr := integrations.NewRegistry(defs...)
	s.Require().NoError(registryErr)
	return reg
}

func (f *integrationsServiceFixture) newService(reg *integrations.Registry) *IntegrationsService {
	jobs := mocks.NewMockJobService(f.s.T())
	jobs.EXPECT().Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(nil, nil)

	installations, installationsErr := NewIntegrationInstallationsService(f.tdb)
	f.s.Require().NoError(installationsErr)

	svc, serviceErr := NewIntegrationsService(f.s.Config(), frontend.NewLinks(f.s.Config().App), f.tdb, jobs, installations, reg)
	f.s.Require().NoError(serviceErr)

	return svc
}

func (s *IntegrationsServiceSuite) installTestIntegration(ctx context.Context, svc *IntegrationsService, i rez.IntegrationDefinition, ref string) rez.InstalledIntegration {
	config := &testInstalledIntegrationConfig{
		TestRef:           ref,
		ProviderNamespace: i.Name(),
	}
	target := rez.IntegrationInstallationTarget{
		DisplayName: i.DisplayName(),
		Config:      config,
	}
	s.T().Logf("installing integration %+v", target)
	ii, installErr := svc.InstallFromTarget(ctx, target)
	s.Require().NoError(installErr)
	return ii
}

func (s *IntegrationsServiceSuite) TestInstallIntegration() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)

	i := &testIntegration{
		maxInstalls: new(1),
	}
	reg := s.newRegistry(i)

	svc := f.newService(reg)

	cfg := testInstalledIntegrationConfig{TestRef: "foobar"}
	rawCfg, jsonErr := json.Marshal(cfg)
	s.Require().NoError(jsonErr)

	ic, cfgErr := i.ValidateInstallationConfig(rawCfg)
	s.Require().NoError(cfgErr)

	target := rez.IntegrationInstallationTarget{
		DisplayName: i.DisplayName(),
		Config:      ic,
	}
	ii, installErr := svc.InstallFromTarget(ctx, target)
	s.Require().NoError(installErr)

	s.Require().Equal(cfg.TestRef, ii.Config().InstallationTargetRef().ResourceRef)
}

func (s *IntegrationsServiceSuite) TestGetInstalledIntegrationReportsMissingAsNotFound() {
	ctx, tdb := s.SetupTestDatabase()
	installations, installationsErr := NewIntegrationInstallationsService(tdb)
	s.Require().NoError(installationsErr)
	jobs := mocks.NewMockJobService(s.T())
	svc, serviceErr := NewIntegrationsService(s.Config(), frontend.NewLinks(s.Config().App), tdb, jobs, installations, s.newRegistry())
	s.Require().NoError(serviceErr)

	_, getErr := svc.GetInstalledIntegration(ctx, uuid.New())

	s.Require().ErrorIs(getErr, errs.ErrNotFound)
}

func (s *IntegrationsServiceSuite) TestInstallSameTargetUpdatesExistingInstallation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)

	i := &testIntegration{}
	svc := f.newService(s.newRegistry(i))

	first := s.installTestIntegration(ctx, svc, i, "same-target")
	second := s.installTestIntegration(ctx, svc, i, "same-target")

	s.Equal(first.Integration().ID, second.Integration().ID)
	query := tdb.Client(ctx).Integration.Query()
	count, countErr := query.Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(1, count)
}

func (s *IntegrationsServiceSuite) TestInstallRejectsNewTargetsBeyondMaxInstalls() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)

	i := &testIntegration{
		maxInstalls: new(1),
	}
	svc := f.newService(s.newRegistry(i))
	first := s.installTestIntegration(ctx, svc, i, "target-a")

	secondTarget := rez.IntegrationInstallationTarget{
		DisplayName: i.DisplayName(),
		Config: &testInstalledIntegrationConfig{
			TestRef:           "target-b",
			ProviderNamespace: i.Name(),
		},
	}
	_, secondErr := svc.InstallFromTarget(ctx, secondTarget)
	s.Require().ErrorIs(secondErr, errs.ErrConflict)

	reinstalled := s.installTestIntegration(ctx, svc, i, "target-a")
	s.Equal(first.Integration().ID, reinstalled.Integration().ID)
}

func (s *IntegrationsServiceSuite) TestIssueWebhookTokenReplacesEarlierToken() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)

	i := &testIntegration{}
	svc := f.newService(s.newRegistry(i))
	installed := s.installTestIntegration(ctx, svc, i, "webhook-target")
	id := installed.Integration().ID

	storedHash := func() []byte {
		intg, getErr := tdb.Client(ctx).Integration.Get(ctx, id)
		s.Require().NoError(getErr)
		s.Require().NotNil(intg.WebhookTokenHash)
		return *intg.WebhookTokenHash
	}
	tokenOf := func(webhookUrl string) string {
		prefix := "https://app.test/api/webhooks/" + i.Name() + "/"
		s.Require().True(strings.HasPrefix(webhookUrl, prefix), webhookUrl)
		return strings.TrimPrefix(webhookUrl, prefix)
	}

	firstUrl, firstErr := svc.IssueWebhookToken(ctx, id)
	s.Require().NoError(firstErr)
	firstToken := tokenOf(firstUrl)
	s.Len(firstToken, 43, "32 random bytes, URL-safe base64")
	s.Equal(integrations.WebhookTokenHash(firstToken), storedHash(), "only the token's hash is stored")

	secondUrl, secondErr := svc.IssueWebhookToken(ctx, id)
	s.Require().NoError(secondErr)
	secondToken := tokenOf(secondUrl)
	s.NotEqual(firstToken, secondToken)
	s.Equal(integrations.WebhookTokenHash(secondToken), storedHash())

	_, missingErr := svc.IssueWebhookToken(ctx, uuid.New())
	s.ErrorIs(missingErr, errs.ErrNotFound)
}

func (s *IntegrationsServiceSuite) TestInstallationConfigIsEncryptedAtRest() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)

	i := &testIntegration{}
	svc := f.newService(s.newRegistry(i))
	id := s.installTestIntegration(ctx, svc, i, "secret-target").Integration().ID

	storedConfig := func() []byte {
		var rows []struct {
			InstallationConfig []byte `json:"installation_config"`
		}
		query := tdb.Client(ctx).Integration.Query().
			Where(in.ID(id)).
			Select(in.FieldInstallationConfig)
		s.Require().NoError(query.Scan(ctx, &rows))
		s.Require().Len(rows, 1)
		return rows[0].InstallationConfig
	}
	first := storedConfig()
	s.NotContains(string(first), "secret-target")

	s.installTestIntegration(ctx, svc, i, "secret-target")
	s.NotEqual(first, storedConfig(), "each write uses a fresh nonce")

	installed, getErr := svc.GetInstalledIntegration(ctx, id)
	s.Require().NoError(getErr)
	s.Equal("secret-target", installed.Config().InstallationTargetRef().ResourceRef)
}

func (s *IntegrationsServiceSuite) TestUserInstallationTargetsAreEncryptedAtRest() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "installer")

	i := &testIntegration{}
	installations, installationsErr := NewIntegrationInstallationsService(tdb)
	s.Require().NoError(installationsErr)
	svc, serviceErr := NewIntegrationsService(s.Config(), frontend.NewLinks(s.Config().App), tdb, mocks.NewMockJobService(s.T()), installations, s.newRegistry(i))
	s.Require().NoError(serviceErr)
	_, stateErr := svc.makeUserOAuthInstallationState(ctx, identity.Session.UserID, i.Name())
	s.Require().NoError(stateErr)
	state, lookupErr := svc.lookupUserInstallationState(ctx, identity.Session.UserID, i.Name())
	s.Require().NoError(lookupErr)

	options := []rez.IntegrationInstallationTarget{
		{DisplayName: "Workspace A", Config: &testInstalledIntegrationConfig{TestRef: "secret-a", ProviderNamespace: i.Name()}},
		{DisplayName: "Workspace B", Config: &testInstalledIntegrationConfig{TestRef: "secret-b", ProviderNamespace: i.Name()}},
	}
	s.Require().NoError(svc.updateUserInstallationStateWithOptions(ctx, state.ID, options))

	var rows []struct {
		InstallationTargetConfigs []byte `json:"installation_target_configs"`
	}
	query := tdb.Client(ctx).IntegrationUserInstallState.Query().
		Where(iuis.ID(state.ID)).
		Select(iuis.FieldInstallationTargetConfigs)
	s.Require().NoError(query.Scan(ctx, &rows))
	s.Require().Len(rows, 1)
	s.NotContains(string(rows[0].InstallationTargetConfigs), "secret-a")

	targets, listErr := svc.ListUserInstallationTargets(ctx)
	s.Require().NoError(listErr)
	s.ElementsMatch(options, targets)
}

func (s *IntegrationsServiceSuite) TestInstallRequirementsUseOrganizationPreferences() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	organizationID, organizationErr := tdb.Client(ctx).Organization.Query().OnlyID(ctx)
	s.Require().NoError(organizationErr)

	createRequiredPrefs := tdb.Client(ctx).OrganizationPreferences.Create().
		SetOrganizationID(organizationID).
		SetEnableIncidentManagement(true)

	unrestrictedIntg := &testIntegration{name: "unrestricted"}

	requiresIncidentMgmtIntg := &testIntegration{
		name: "restricted",
		checkStateFn: func(state *integrations.IntegrationInstallState) error {
			if state.Preferences == nil || !state.Preferences.EnableIncidentManagement {
				return fmt.Errorf("incident management not enabled")
			}
			return nil
		},
	}
	svc := f.newService(s.newRegistry(unrestrictedIntg, requiresIncidentMgmtIntg))

	installable, listErr := svc.ListInstallable(ctx)
	s.Require().NoError(listErr)
	s.Equal([]rez.IntegrationDefinition{unrestrictedIntg}, installable)

	restrictedTarget := rez.IntegrationInstallationTarget{
		DisplayName: requiresIncidentMgmtIntg.DisplayName(),
		Config: &testInstalledIntegrationConfig{
			TestRef:           "target-a",
			ProviderNamespace: requiresIncidentMgmtIntg.Name(),
		},
	}
	_, installErr := svc.InstallFromTarget(ctx, restrictedTarget)
	s.Require().ErrorIs(installErr, errs.ErrConflict)

	s.Require().NoError(createRequiredPrefs.Exec(ctx))

	installable, listErr = svc.ListInstallable(ctx)
	s.Require().NoError(listErr)
	s.ElementsMatch([]rez.IntegrationDefinition{unrestrictedIntg, requiresIncidentMgmtIntg}, installable)

	s.installTestIntegration(ctx, svc, requiresIncidentMgmtIntg, "target-a")
}

func (s *IntegrationsServiceSuite) TestGetAvailableAgentToolsSkipsIntegrationsWithoutTools() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)

	intgs := client.Integration.Query().AllX(ctx)
	for _, intg := range intgs {
		fmt.Printf("\nintegration %+v\n", intg)
	}

	i := &testIntegration{}
	svc := f.newService(s.newRegistry(i))
	s.installTestIntegration(ctx, svc, i, "target-a")

	tools, toolsErr := svc.GetAvailableAgentTools(ctx, rez.GetAvailableAiAgentToolsParams{})
	s.Require().NoError(toolsErr)
	s.Empty(tools)
}

func (s *IntegrationsServiceSuite) TestGetAvailableAgentToolsRejectsDuplicateToolNames() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)

	tools := []ai.Tool{s.newTestAgentTool("duplicate_tool")}
	i1 := &testIntegration{name: "pkg-a", tools: tools}
	i2 := &testIntegration{name: "pkg-b", tools: tools}

	svc := f.newService(s.newRegistry(i1, i2))
	s.installTestIntegration(ctx, svc, i1, "target-a")
	s.installTestIntegration(ctx, svc, i2, "target-b")

	_, toolsErr := svc.GetAvailableAgentTools(ctx, rez.GetAvailableAiAgentToolsParams{})
	s.Require().Error(toolsErr)
	s.ErrorContains(toolsErr, "duplicate agent tool")
}

type testIntegration struct {
	name         string
	unavailable  bool
	maxInstalls  *int
	checkStateFn func(*integrations.IntegrationInstallState) error
	tools        []ai.Tool
}

func (p *testIntegration) Name() string {
	if p.name != "" {
		return p.name
	}
	return "test-package"
}

func (p *testIntegration) DisplayName() string {
	return "Test Package"
}

func (p *testIntegration) Description() string {
	return ""
}

func (p *testIntegration) Capabilities() []string {
	return nil
}

func (p *testIntegration) Provider() string {
	return "testing"
}

func (p *testIntegration) IsAvailable() (bool, error) {
	return !p.unavailable, nil
}

func (p *testIntegration) MaxInstalls() *int {
	return p.maxInstalls
}

func (p *testIntegration) CheckInstallRequirements(state *integrations.IntegrationInstallState) error {
	if p.checkStateFn != nil {
		return p.checkStateFn(state)
	}
	return nil
}

func (p *testIntegration) InstallationLinks() []rez.IntegrationInstallationLink {
	return nil
}

func (p *testIntegration) OAuthInstallRequired() bool {
	return false
}

func (p *testIntegration) ValidateInstallationConfig(raw []byte) (rez.IntegrationInstallationConfig, error) {
	var cfg testInstalledIntegrationConfig
	if jsonErr := json.Unmarshal(raw, &cfg); jsonErr != nil {
		return nil, fmt.Errorf("unmarshal test config: %w", jsonErr)
	}
	cfg.ProviderNamespace = p.Name()
	return &cfg, nil
}

func (p *testIntegration) ValidateUserSettings(m []byte) error {
	return nil
}

func (p *testIntegration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	ii := &testInstalledIntegration{intg: intg}
	if jsonErr := json.Unmarshal(intg.InstallationConfig, &ii.cfg); jsonErr != nil {
		return nil, fmt.Errorf("unmarshal test installed config: %w", jsonErr)
	}
	return ii, nil
}

func (p *testIntegration) GetAvailableAgentTools(ctx context.Context, installations []rez.InstalledIntegration, params rez.GetAvailableAiAgentToolsParams) ([]ai.Tool, error) {
	return p.tools, nil
}

type testInstalledIntegration struct {
	intg *ent.Integration
	cfg  *testInstalledIntegrationConfig
}

func (i *testInstalledIntegration) Integration() *ent.Integration {
	return i.intg
}

func (i *testInstalledIntegration) Config() rez.IntegrationInstallationConfig {
	return i.cfg
}

func (i *testInstalledIntegration) Capabilities() []string {
	return nil
}

type testInstalledIntegrationConfig struct {
	TestRef           string
	ProviderNamespace string
}

func (c *testInstalledIntegrationConfig) Encode() ([]byte, error) {
	return json.Marshal(c)
}

func (c *testInstalledIntegrationConfig) InstallationTargetRef() rez.ProviderResourceRef {
	return rez.ProviderResourceRef{
		Provider:          "testing",
		ProviderNamespace: c.ProviderNamespace,
		ResourceRef:       c.TestRef,
	}
}

func (s *IntegrationsServiceSuite) newTestAgentTool(name string) ai.Tool {
	return ai.NewTool[map[string]any, map[string]any](
		name,
		"test tool",
		func(ctx *ai.ToolContext, input map[string]any) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		},
	)
}

func (s *IntegrationsServiceSuite) TestScheduledSyncQueuesOneSyncPerDeclaringInstallation() {
	firstCtx, tdb := s.SetupTestDatabase(test.WithFreshDatabase())
	secondCtx, _ := s.NewIdentity(tdb, "second organization")

	type queuedSync struct {
		tenantID int
		args     jobs.SyncIntegrationSourceEvents
		opts     *river.InsertOpts
	}
	var queued []queuedSync
	jobSvc := mocks.NewMockJobService(s.T())
	jobSvc.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			tenantID, _ := execution.GetContext(ctx).TenantID()
			queued = append(queued, queuedSync{tenantID: tenantID, args: args.(jobs.SyncIntegrationSourceEvents), opts: opts})
			return &rivertype.JobInsertResult{}, nil
		})
	installations, installationsErr := NewIntegrationInstallationsService(tdb)
	s.Require().NoError(installationsErr)
	declaring := &scheduledSyncTestIntegration{testIntegration: testIntegration{name: "provider-a"}, sources: []string{"services"}}
	undeclared := &testIntegration{name: "provider-b"}
	svc, serviceErr := NewIntegrationsService(s.Config(), frontend.NewLinks(s.Config().App), tdb, jobSvc, installations, s.newRegistry(declaring, undeclared))
	s.Require().NoError(serviceErr)

	first := s.installTestIntegration(firstCtx, svc, declaring, "first.example.com")
	s.installTestIntegration(firstCtx, svc, undeclared, "provider-b")
	second := s.installTestIntegration(secondCtx, svc, declaring, "second.example.com")
	queued = nil

	syncErr := svc.syncScheduledIntegrationSources(execution.NewSystemContext(s.T().Context()), jobs.SyncScheduledIntegrationSources{})

	s.Require().NoError(syncErr)
	unique := &river.InsertOpts{
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: jobs.UniqueStateNonCompleted},
	}
	expected := []queuedSync{
		{tenantID: first.Integration().TenantID, args: jobs.SyncIntegrationSourceEvents{
			IntegrationId: first.Integration().ID, Sources: []string{"services"}, SyncReason: "scheduled",
		}, opts: unique},
		{tenantID: second.Integration().TenantID, args: jobs.SyncIntegrationSourceEvents{
			IntegrationId: second.Integration().ID, Sources: []string{"services"}, SyncReason: "scheduled",
		}, opts: unique},
	}
	s.NotEqual(expected[0].tenantID, expected[1].tenantID)
	s.ElementsMatch(expected, queued)
}

// scheduledSyncTestIntegration declares sources to sync hourly.
type scheduledSyncTestIntegration struct {
	testIntegration
	sources []string
}

func (p *scheduledSyncTestIntegration) ScheduledSyncSources() []string {
	return p.sources
}

// createTestIntegration creates an installation of provider-a with the installation reference.
func (s *dbTestSuite) createTestIntegration(ctx context.Context, tdb rez.Database, ref string) *ent.Integration {
	createIntegration := tdb.Client(ctx).Integration.Create().
		SetProvider("provider-a").
		SetName("provider-a").
		SetDisplayName("Provider A").
		SetProviderInstallationRef(ref).
		SetInstallationConfig([]byte(`{}`))
	integration, integrationErr := createIntegration.Save(ctx)
	s.Require().NoError(integrationErr)
	return integration
}

// metricsTestIntegration installs metrics installations that read the datasource their TestRef names, and none
// without one.
type metricsTestIntegration struct {
	testIntegration
}

func (p *metricsTestIntegration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	installed, installedErr := p.testIntegration.GetInstalledIntegration(intg)
	if installedErr != nil {
		return nil, installedErr
	}
	return &metricsTestInstallation{testInstalledIntegration: installed.(*testInstalledIntegration)}, nil
}

type metricsTestInstallation struct {
	*testInstalledIntegration
}

func (i *metricsTestInstallation) WatchDatasource() (string, error) {
	if i.cfg.TestRef == "" {
		return "", fmt.Errorf("%w: no metrics datasource", errs.ErrUnprocessableInput)
	}
	return i.cfg.TestRef, nil
}

func (i *metricsTestInstallation) VerifyWatchMetric(_ context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	result := schematypes.WatchVerification{CheckedAt: params.End, Datasource: i.cfg.TestRef, SeriesCount: 1, Requests: 1000}
	return &integrations.WatchMetricVerification{Result: result}, nil
}

func (i *metricsTestInstallation) ReadWatchBuckets(context.Context, integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	return nil, errors.New("the installation reads no buckets")
}

func (s *IntegrationsServiceSuite) TestReconfiguringAnInstallationInvalidatesHealthBindingsOffItsDatasource() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	svc := f.newService(s.newRegistry(&metricsTestIntegration{testIntegration{name: "metrics"}}))
	installed := s.installTestIntegration(ctx, svc, &metricsTestIntegration{testIntegration{name: "metrics"}}, "metrics-a")
	integrationID := installed.Integration().ID
	health := s.newEntityHealthFixtureWith(ctx, tdb, svc, integrationID, "metrics-a")
	check := health.mustSave(0, true, health.check("Checkout", "checkout")).Edges.Checks[0]
	reconfigure := func(ref string) {
		config, encodeErr := json.Marshal(testInstalledIntegrationConfig{TestRef: ref, ProviderNamespace: "metrics"})
		s.Require().NoError(encodeErr)
		_, updateErr := svc.UpdateInstallation(ctx, integrationID, func(m *ent.IntegrationMutation) {
			m.SetInstallationConfig(config)
		})
		s.Require().NoError(updateErr)
	}

	reconfigure("metrics-a")
	s.Nil(health.getCheck(ctx, check.ID).InvalidatedAt, "a change that keeps the datasource keeps the binding")

	reconfigure("")
	disconnected := health.getCheck(ctx, check.ID)
	s.Require().NotNil(disconnected.Invalidation, "an installation that cannot read invalidates its bindings")
	s.Equal(schematypes.EntityHealthBindingDatasourceChanged, *disconnected.Invalidation)
	s.Nil(disconnected.NextDueAt)

	reconfigure("metrics-a")
	s.NotNil(health.getCheck(ctx, check.ID).InvalidatedAt, "reconnecting does not revive the binding")
	_, enableErr := health.save(health.adminCtx, 1, true, health.kept(disconnected))
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(enableErr))
	disabled := health.mustSave(1, false, health.kept(disconnected))
	s.NotNil(disabled.Edges.Checks[0].InvalidatedAt, "disabling leaves the binding invalid without revalidating it")
	confirmed := health.kept(disconnected)
	confirmed.ScopeConfirmed = true
	reverified := health.mustSave(2, false, confirmed)
	s.Equal(3, reverified.Version)
	s.False(reverified.Enabled)
	s.Nil(reverified.Edges.Checks[0].InvalidatedAt, "a confirmed binding is verified again while the profile stays disabled")
	enabled := health.mustSave(3, true, health.kept(reverified.Edges.Checks[0]))
	s.True(enabled.Enabled, "and enabling it then needs no further confirmation")
}

func (s *IntegrationsServiceSuite) TestDeletingAnInstallationInvalidatesItsHealthBindings() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	definition := &metricsTestIntegration{testIntegration{name: "metrics"}}
	svc := f.newService(s.newRegistry(definition))
	integrationID := s.installTestIntegration(ctx, svc, definition, "metrics-a").Integration().ID
	health := s.newEntityHealthFixtureWith(ctx, tdb, svc, integrationID, "metrics-a")
	check := health.mustSave(0, true, health.check("Checkout", "checkout")).Edges.Checks[0]
	health.claim(ctx, check.ID)

	s.Require().NoError(svc.DeleteInstalled(ctx, integrationID))

	deleted := health.getCheck(ctx, check.ID)
	s.Require().NotNil(deleted.Invalidation)
	s.Equal(schematypes.EntityHealthBindingIntegrationRemoved, *deleted.Invalidation)
	s.Nil(deleted.ClaimToken, "the claim is revoked")
	s.Nil(deleted.NextDueAt, "and the check is no longer due")
	s.Nil(deleted.IntegrationID)
}
