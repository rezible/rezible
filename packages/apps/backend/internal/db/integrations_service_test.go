package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	"golang.org/x/oauth2"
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
	ii, installErr := s.tryInstallTestIntegration(ctx, svc, i, ref)
	s.Require().NoError(installErr)
	return ii
}

func (s *IntegrationsServiceSuite) tryInstallTestIntegration(ctx context.Context, svc *IntegrationsService, i rez.IntegrationDefinition, ref string) (rez.InstalledIntegration, error) {
	rawCfg, encodeErr := json.Marshal(testInstalledIntegrationConfig{TestRef: ref})
	s.Require().NoError(encodeErr)
	return svc.InstallNew(ctx, i.Name(), rawCfg)
}

func (s *IntegrationsServiceSuite) TestInstallIntegration() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)

	i := &testIntegration{
		maxInstalls: new(1),
	}
	reg := s.newRegistry(i)

	svc := f.newService(reg)

	ii := s.installTestIntegration(ctx, svc, i, "foobar")
	s.Require().Equal("foobar", ii.Config().InstallationTargetRef().ResourceRef)

	reloaded, getErr := svc.GetInstalledIntegration(ctx, ii.Integration().ID)
	s.Require().NoError(getErr)
	s.Equal(ii.Config(), reloaded.Config(), "reloading keeps the identity and configuration")
	s.Equal(ii.Config().InstallationTargetRef(), reloaded.Config().InstallationTargetRef())
}

func (s *IntegrationsServiceSuite) TestManualInstallNeedsAManualInstallDefinition() {
	ctx, tdb := s.SetupTestDatabase()
	i := &setupOnlyTestIntegration{testIntegration: testIntegration{name: "setup-only"}}
	svc, serviceErr := NewIntegrationsService(s.Config(), frontend.NewLinks(s.Config().App), tdb, mocks.NewMockJobService(s.T()), s.newIntegrationsServiceFixture(ctx, tdb).installations(), s.newRegistry(i))
	s.Require().NoError(serviceErr)

	_, installErr := s.tryInstallTestIntegration(ctx, svc, i, "target")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(installErr))
	count, countErr := tdb.Client(ctx).Integration.Query().Count(ctx)
	s.Require().NoError(countErr)
	s.Zero(count)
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

	_, secondErr := s.tryInstallTestIntegration(ctx, svc, i, "target-b")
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

	i := s.newOAuthTestIntegration()
	installations, installationsErr := NewIntegrationInstallationsService(tdb)
	s.Require().NoError(installationsErr)
	svc, serviceErr := NewIntegrationsService(s.Config(), frontend.NewLinks(s.Config().App), tdb, mocks.NewMockJobService(s.T()), installations, s.newRegistry(i))
	s.Require().NoError(serviceErr)
	oauthState, stateErr := svc.makeUserOAuthInstallationState(ctx, identity.Session.UserID, i.Name())
	s.Require().NoError(stateErr)
	state, claimErr := svc.claimUserInstallationState(ctx, identity.Session.UserID, i.Name(), oauthState)
	s.Require().NoError(claimErr)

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

	_, installErr := s.tryInstallTestIntegration(ctx, svc, requiresIncidentMgmtIntg, "target-a")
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

func (s *IntegrationsServiceSuite) TestResolveInstalledKeepsFailedInstallations() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	first, broken, removed := &testIntegration{name: "pkg-a"}, &testIntegration{name: "pkg-b"}, &testIntegration{name: "pkg-c"}
	setup := f.newService(s.newRegistry(first, broken, removed))
	firstInstalled := s.installTestIntegration(ctx, setup, first, "target-a")
	brokenInstalled := s.installTestIntegration(ctx, setup, broken, "target-b")
	s.installTestIntegration(ctx, setup, removed, "target-c")
	corrupt := tdb.Client(ctx).Integration.UpdateOneID(brokenInstalled.Integration().ID).
		SetInstallationConfig([]byte(`{"TestRef":"another-target"}`))
	s.Require().NoError(corrupt.Exec(ctx))

	svc, serviceErr := NewIntegrationsService(s.Config(), frontend.NewLinks(s.Config().App), tdb, mocks.NewMockJobService(s.T()), f.installations(), s.newRegistry(first, broken))
	s.Require().NoError(serviceErr)
	resolved, resolveErr := svc.ResolveInstalled(ctx)
	s.Require().NoError(resolveErr)
	s.Require().Len(resolved, 2, "an integration that is no longer registered is left out")
	s.Equal(firstInstalled.Integration().ID, resolved[0].ID)
	s.NoError(resolved[0].Err)
	s.Equal(firstInstalled.Integration().ID, resolved[0].Installation.Integration().ID)
	s.Equal(brokenInstalled.Integration().ID, resolved[1].ID)
	s.Error(resolved[1].Err)
	s.Nil(resolved[1].Installation)
	s.Same(broken, resolved[1].Definition, "the definition is kept with the failure")

	_, strictErr := svc.ListAllInstalled(ctx)
	s.Error(strictErr, "the strict listing fails on the same installation")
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

func (p *testIntegration) NewInstallationConfig(raw []byte) (rez.IntegrationInstallationConfig, error) {
	var cfg testInstalledIntegrationConfig
	if jsonErr := json.Unmarshal(raw, &cfg); jsonErr != nil {
		return nil, fmt.Errorf("unmarshal test config: %w", jsonErr)
	}
	cfg.ProviderNamespace = p.Name()
	return &cfg, nil
}

// ValidateUserSettings accepts settings without an "invalid" key.
func (p *testIntegration) ValidateUserSettings(m []byte) error {
	var settings map[string]any
	if decodeErr := json.Unmarshal(m, &settings); decodeErr != nil {
		return fmt.Errorf("%w: settings must be an object", errs.ErrInvalidInput)
	}
	if _, invalid := settings["invalid"]; invalid {
		return fmt.Errorf("%w: invalid setting", errs.ErrInvalidInput)
	}
	return nil
}

func (p *testIntegration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	ii := &testInstalledIntegration{intg: intg}
	if jsonErr := json.Unmarshal(intg.InstallationConfig, &ii.cfg); jsonErr != nil {
		return nil, fmt.Errorf("unmarshal test installed config: %w", jsonErr)
	}
	if targetErr := integrations.CheckSavedTarget(intg, ii.cfg); targetErr != nil {
		return nil, targetErr
	}
	return ii, nil
}

// setupOnlyTestIntegration accepts no supplied configuration.
type setupOnlyTestIntegration struct {
	testIntegration
}

// NewInstallationConfig hides the embedded operation, so the definition is not an IntegrationWithManualInstall.
func (p *setupOnlyTestIntegration) NewInstallationConfig() {}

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

// metricsTestIntegration installs metrics installations that read the datasource their "datasource" setting
// names, or else their TestRef, and none when it is empty.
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
	datasource := i.cfg.TestRef
	var settings struct {
		Datasource *string `json:"datasource"`
	}
	if len(i.intg.UserSettings) > 0 {
		if decodeErr := json.Unmarshal(i.intg.UserSettings, &settings); decodeErr != nil {
			return "", decodeErr
		}
	}
	if settings.Datasource != nil {
		datasource = *settings.Datasource
	}
	if datasource == "" {
		return "", fmt.Errorf("%w: no metrics datasource", errs.ErrUnprocessableInput)
	}
	return datasource, nil
}

func (i *metricsTestInstallation) VerifyWatchMetric(_ context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	datasource, datasourceErr := i.WatchDatasource()
	if datasourceErr != nil {
		return nil, datasourceErr
	}
	result := schematypes.WatchVerification{CheckedAt: params.End, Datasource: datasource, SeriesCount: 1, Requests: 1000}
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
	reconfigure := func(datasource string) {
		settings, encodeErr := json.Marshal(map[string]string{"datasource": datasource})
		s.Require().NoError(encodeErr)
		_, updateErr := svc.UpdateInstallation(ctx, integrationID, settings)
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

// exclusiveTestIntegration installs targets that belong to one tenant at a time.
type exclusiveTestIntegration struct {
	testIntegration
}

func (p *exclusiveTestIntegration) InstallsExclusiveTarget() {}

func (s *IntegrationsServiceSuite) TestExclusiveTargetBelongsToOneTenant() {
	_, tdb := s.SetupTestDatabase()
	firstCtx, _ := s.NewIdentity(tdb, "first")
	secondCtx, _ := s.NewIdentity(tdb, "second")
	f := s.newIntegrationsServiceFixture(firstCtx, tdb)
	exclusive := &exclusiveTestIntegration{testIntegration: testIntegration{name: "exclusive"}}
	shared := &testIntegration{name: "shared"}
	svc := f.newService(s.newRegistry(exclusive, shared))
	target := uuid.NewString()
	install := func(ctx context.Context, i rez.IntegrationDefinition) error {
		_, installErr := s.tryInstallTestIntegration(ctx, svc, i, target)
		return installErr
	}

	s.Require().NoError(install(firstCtx, exclusive))
	claimErr := install(secondCtx, exclusive)
	s.Require().Error(claimErr)
	s.Equal(errs.CodeConflict, errs.CodeOf(claimErr))
	s.NotContains(errs.PublicMessage(claimErr), "first", "the owning tenant is not revealed")

	s.Require().NoError(install(firstCtx, shared))
	s.Require().NoError(install(secondCtx, shared), "a target that is not exclusive can be installed by any tenant")

	installed, listErr := svc.ListAllInstalled(firstCtx)
	s.Require().NoError(listErr)
	for _, ii := range installed {
		if ii.Integration().Name == exclusive.Name() {
			s.Require().NoError(svc.DeleteInstalled(firstCtx, ii.Integration().ID))
		}
	}
	s.Require().NoError(install(secondCtx, exclusive), "deleting the installation frees the target")
}

func (s *IntegrationsServiceSuite) TestEachInstallIssuesANewAuthorization() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	i := &testIntegration{}
	svc := f.newService(s.newRegistry(i))
	target := uuid.NewString()

	first := s.installTestIntegration(ctx, svc, i, target).Integration()
	settings := []byte(`{"kept":true}`)
	updated, updateErr := svc.UpdateInstallation(ctx, first.ID, settings)
	s.Require().NoError(updateErr)
	s.Equal(first.AuthorizationID, updated.Integration().AuthorizationID, "changing settings keeps the authorization")

	reinstalled := s.installTestIntegration(ctx, svc, i, target).Integration()
	s.Equal(first.ID, reinstalled.ID)
	s.JSONEq(string(settings), string(reinstalled.UserSettings), "setting it up again keeps the settings")
	s.NotEqual(first.AuthorizationID, reinstalled.AuthorizationID, "setting it up again issues a new authorization")

	stale := first.AuthorizationID
	s.Require().NoError(f.installations().DeleteInstallation(ctx, first.ID, &stale))
	_, lookupErr := svc.GetInstalledIntegration(ctx, first.ID)
	s.Require().NoError(lookupErr, "deleting under an earlier authorization leaves the installation alone")
	s.Require().NoError(f.installations().DeleteInstallation(ctx, first.ID, &reinstalled.AuthorizationID))
	_, lookupErr = svc.GetInstalledIntegration(ctx, first.ID)
	s.Require().ErrorIs(lookupErr, errs.ErrNotFound)
}

func (f *integrationsServiceFixture) installations() *IntegrationInstallationsService {
	installations, installationsErr := NewIntegrationInstallationsService(f.tdb)
	f.s.Require().NoError(installationsErr)
	return installations
}

// oauthTestIntegration completes OAuth against a token endpoint that accepts any code, and offers its targets.
type oauthTestIntegration struct {
	testIntegration
	tokenURL string
	targets  []string
}

func (p *oauthTestIntegration) OAuthInstallRequired() bool {
	return true
}

func (p *oauthTestIntegration) OAuth2Config() *oauth2.Config {
	return &oauth2.Config{ClientID: "client", Endpoint: oauth2.Endpoint{TokenURL: p.tokenURL, AuthStyle: oauth2.AuthStyleInParams}}
}

func (p *oauthTestIntegration) DecodeInstallationConfig(raw []byte) (rez.IntegrationInstallationConfig, error) {
	var cfg testInstalledIntegrationConfig
	if jsonErr := json.Unmarshal(raw, &cfg); jsonErr != nil {
		return nil, fmt.Errorf("unmarshal test config: %w", jsonErr)
	}
	return &cfg, nil
}

func (p *oauthTestIntegration) RetrieveInstallationTargetOptions(context.Context, *oauth2.Token) ([]rez.IntegrationInstallationTarget, error) {
	options := make([]rez.IntegrationInstallationTarget, len(p.targets))
	for index, target := range p.targets {
		options[index] = rez.IntegrationInstallationTarget{
			DisplayName: target,
			Config:      &testInstalledIntegrationConfig{TestRef: target, ProviderNamespace: p.Name()},
		}
	}
	return options, nil
}

func (s *IntegrationsServiceSuite) newOAuthTestIntegration(targets ...string) *oauthTestIntegration {
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, writeErr := w.Write([]byte(`{"access_token":"token","token_type":"bearer"}`))
		s.NoError(writeErr)
	}))
	s.T().Cleanup(tokens.Close)
	return &oauthTestIntegration{testIntegration: testIntegration{name: "oauth-test"}, tokenURL: tokens.URL, targets: targets}
}

func (s *IntegrationsServiceSuite) TestSetupStateIsUsedOnce() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "installer")
	otherCtx, _ := s.NewIdentity(tdb, "other")
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	i := s.newOAuthTestIntegration(uuid.NewString())
	svc := f.newService(s.newRegistry(i))
	complete := func(ctx context.Context, state string) error {
		verifier := "verifier"
		params := rez.CompleteIntegrationOAuth2FlowParams{Code: "code", State: state, ClientVerifier: &verifier}
		_, completeErr := svc.CompleteOAuth2Flow(ctx, i.Name(), params)
		return completeErr
	}
	start := func() string {
		state, stateErr := svc.makeUserOAuthInstallationState(ctx, identity.Session.UserID, i.Name())
		s.Require().NoError(stateErr)
		return state
	}

	s.Require().ErrorIs(complete(ctx, ""), errSetupStateInvalid, "a client verifier does not replace the state")

	state := start()
	s.Require().ErrorIs(complete(ctx, "another-state"), errSetupStateInvalid)
	s.Require().ErrorIs(complete(otherCtx, state), errSetupStateInvalid, "another tenant's user")
	s.Require().NoError(complete(ctx, state))
	s.Require().ErrorIs(complete(ctx, state), errSetupStateInvalid, "a used state")

	expired := start()
	expire := tdb.Client(ctx).IntegrationUserInstallState.Update().
		Where(iuis.OauthState(expired)).
		SetExpiresAt(time.Now().Add(-time.Second))
	s.Require().NoError(expire.Exec(ctx))
	s.Require().ErrorIs(complete(ctx, expired), errSetupStateInvalid)
}

func (s *IntegrationsServiceSuite) TestOAuthIntegrationIsNotInstalledFromSuppliedConfig() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	i := s.newOAuthTestIntegration()
	svc, serviceErr := NewIntegrationsService(s.Config(), frontend.NewLinks(s.Config().App), tdb, mocks.NewMockJobService(s.T()), f.installations(), s.newRegistry(i))
	s.Require().NoError(serviceErr)

	_, installErr := svc.InstallNew(ctx, i.Name(), []byte(`{"TestRef":"claimed"}`))
	s.Require().Error(installErr)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(installErr))
	installed, listErr := svc.ListAllInstalled(ctx)
	s.Require().NoError(listErr)
	s.Empty(installed)
}

func (s *IntegrationsServiceSuite) TestSelectedTargetsInstallOnce() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "installer")
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	first, second := uuid.NewString(), uuid.NewString()
	i := s.newOAuthTestIntegration(first, second)
	svc := f.newService(s.newRegistry(i))
	state, stateErr := svc.makeUserOAuthInstallationState(ctx, identity.Session.UserID, i.Name())
	s.Require().NoError(stateErr)

	result, completeErr := svc.CompleteOAuth2Flow(ctx, i.Name(), rez.CompleteIntegrationOAuth2FlowParams{Code: "code", State: state})
	s.Require().NoError(completeErr)
	s.Require().True(result.InstallationTargetSelectionRequired)

	_, installErr := svc.InstallFromUserInstallationTargets(ctx, i.Name(), []string{first})
	s.Require().NoError(installErr)
	_, replayErr := svc.InstallFromUserInstallationTargets(ctx, i.Name(), []string{second})
	s.Require().ErrorIs(replayErr, errSetupStateInvalid)
}

func (s *IntegrationsServiceSuite) TestLookupInstallationSelectsOneForm() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	i := &testIntegration{}
	svc := f.newService(s.newRegistry(i))
	installed := s.installTestIntegration(ctx, svc, i, uuid.NewString()).Integration()
	_, tokenErr := svc.IssueWebhookToken(ctx, installed.ID)
	s.Require().NoError(tokenErr)
	withToken, lookupErr := svc.LookupInstallation(ctx, rez.LookupInstallationParams{ID: installed.ID})
	s.Require().NoError(lookupErr)

	found := []rez.LookupInstallationParams{
		{ID: installed.ID},
		{ID: installed.ID, Name: i.Name()},
		{ID: installed.ID, AuthorizationID: installed.AuthorizationID},
		{Name: i.Name(), ProviderInstallationRef: installed.ProviderInstallationRef},
		{Name: i.Name(), WebhookTokenHash: *withToken.WebhookTokenHash},
	}
	for _, params := range found {
		intg, foundErr := svc.LookupInstallation(ctx, params)
		s.Require().NoError(foundErr, "%+v", params)
		s.Equal(installed.ID, intg.ID)
	}

	missing := []rez.LookupInstallationParams{
		{ID: installed.ID, AuthorizationID: uuid.New()},
		{Name: "another-integration", WebhookTokenHash: *withToken.WebhookTokenHash},
	}
	for _, params := range missing {
		_, missingErr := svc.LookupInstallation(ctx, params)
		s.True(ent.IsNotFound(missingErr), "%+v: %v", params, missingErr)
	}

	invalid := []rez.LookupInstallationParams{
		{},
		{Name: i.Name()},
		{AuthorizationID: installed.AuthorizationID},
		{ID: installed.ID, Name: i.Name(), AuthorizationID: installed.AuthorizationID},
		{Name: i.Name(), ProviderInstallationRef: installed.ProviderInstallationRef, WebhookTokenHash: *withToken.WebhookTokenHash},
	}
	for _, params := range invalid {
		_, invalidErr := svc.LookupInstallation(ctx, params)
		s.Require().ErrorIs(invalidErr, errs.ErrInvalidInput, "%+v", params)
	}
}

// startSelection completes a setup of the integration that offers several targets, leaving them to be selected.
func (s *IntegrationsServiceSuite) startSelection(ctx context.Context, svc *IntegrationsService, i *oauthTestIntegration) {
	userID, _ := execution.GetContext(ctx).UserID()
	state, stateErr := svc.makeUserOAuthInstallationState(ctx, userID, i.Name())
	s.Require().NoError(stateErr)
	result, completeErr := svc.CompleteOAuth2Flow(ctx, i.Name(), rez.CompleteIntegrationOAuth2FlowParams{Code: "code", State: state})
	s.Require().NoError(completeErr)
	s.Require().True(result.InstallationTargetSelectionRequired)
}

func (s *IntegrationsServiceSuite) TestSelectionIsValidatedBeforeInstalling() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "installer")
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	first, second := uuid.NewString(), uuid.NewString()
	i := s.newOAuthTestIntegration(first, second)
	svc := f.newService(s.newRegistry(i))
	s.startSelection(ctx, svc, i)
	installedCount := func() int {
		count, countErr := tdb.Client(ctx).Integration.Query().Count(ctx)
		s.Require().NoError(countErr)
		return count
	}

	_, emptyErr := svc.InstallFromUserInstallationTargets(ctx, i.Name(), nil)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(emptyErr))
	_, unknownErr := svc.InstallFromUserInstallationTargets(ctx, i.Name(), []string{first, "not-offered"})
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(unknownErr))
	s.Zero(installedCount(), "a selection with an unknown target installs nothing")

	installed, installErr := svc.InstallFromUserInstallationTargets(ctx, i.Name(), []string{first, first, second})
	s.Require().NoError(installErr, "the selection is still available")
	s.Len(installed, 2)
	s.Equal(2, installedCount(), "a repeated target installs once")
}

func (s *IntegrationsServiceSuite) TestSelectionWithinLimitsInstallsAllOrNothing() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "installer")
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	first, second := uuid.NewString(), uuid.NewString()
	i := s.newOAuthTestIntegration(first, second)
	i.maxInstalls = new(1)
	svc := f.newService(s.newRegistry(i))
	s.startSelection(ctx, svc, i)

	_, beyondErr := svc.InstallFromUserInstallationTargets(ctx, i.Name(), []string{first, second})
	s.Require().ErrorIs(beyondErr, errs.ErrConflict, "the selection's own installations count towards the limit")
	count, countErr := tdb.Client(ctx).Integration.Query().Count(ctx)
	s.Require().NoError(countErr)
	s.Zero(count)

	_, installErr := svc.InstallFromUserInstallationTargets(ctx, i.Name(), []string{second})
	s.Require().NoError(installErr, "a failed install leaves the setup to be selected again")
}

func (s *IntegrationsServiceSuite) TestInvalidSettingsChangeNothing() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIntegrationsServiceFixture(ctx, tdb)
	i := &testIntegration{}
	svc := f.newService(s.newRegistry(i))
	installed := s.installTestIntegration(ctx, svc, i, uuid.NewString()).Integration()
	_, updateErr := svc.UpdateInstallation(ctx, installed.ID, []byte(`{"kept":true}`))
	s.Require().NoError(updateErr)

	_, invalidErr := svc.UpdateInstallation(ctx, installed.ID, []byte(`{"invalid":true}`))
	s.Require().ErrorIs(invalidErr, errs.ErrInvalidInput)

	current, getErr := svc.LookupInstallation(ctx, rez.LookupInstallationParams{ID: installed.ID})
	s.Require().NoError(getErr)
	s.JSONEq(`{"kept":true}`, string(current.UserSettings))
}
