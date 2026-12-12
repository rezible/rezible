package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
)

type EnvironmentServiceSuite struct {
	test.Suite
}

func TestEnvironmentServiceSuite(t *testing.T) {
	suite.Run(t, &EnvironmentServiceSuite{Suite: test.NewSuite()})
}

type environmentsFixture struct {
	ctx       context.Context
	client    *ent.Client
	installed *briefInstallations
	service   *EnvironmentService
}

func (s *EnvironmentServiceSuite) setup() *environmentsFixture {
	ctx, tdb := s.SetupTestDatabase()
	installed := &briefInstallations{}
	return &environmentsFixture{
		ctx:       ctx,
		client:    tdb.Client(ctx),
		installed: installed,
		service:   NewEnvironmentService(tdb, test.NewClock(time.Now()), installed),
	}
}

func (s *EnvironmentServiceSuite) TestCreateOrganizationSeedsWatchedProductionSynchronously() {
	ctx, tdb := s.SetupTestDatabase(test.WithoutSeedOrganization())
	service := NewEnvironmentService(tdb, test.NewClock(time.Now()), &briefInstallations{})
	seeder := NewEnvironmentOrganizationSeeder(tdb)
	orgs, orgsErr := NewOrganizationService(tdb, []OrganizationSeeder{seeder})
	s.Require().NoError(orgsErr)

	org, orgErr := orgs.CreateOrganization(ctx, func(m *ent.OrganizationMutation) {
		m.SetName("Organization")
		m.SetAuthProviderID(uuid.NewString())
	})
	s.Require().NoError(orgErr)

	environments, listErr := service.ListEnvironments(ctx)
	s.Require().NoError(listErr)
	s.Require().Len(environments, 1, "creating an organization seeds production in the same transaction")
	production := environments[0]
	s.Equal([]string{productionAlias}, aliasValues(production))
	s.True(production.IsProduction)
	s.Equal(environment.WatchModeWatched, production.WatchMode)

	s.Require().NoError(seeder.SeedOrganization(ctx, org), "seeding again is a no-op")
	environments, listErr = service.ListEnvironments(ctx)
	s.Require().NoError(listErr)
	s.Len(environments, 1)

	s.Require().NoError(service.ArchiveEnvironment(ctx, production.ID))
	s.Require().NoError(seeder.SeedOrganization(ctx, org))
	active, activeErr := service.ListEnvironments(ctx)
	s.Require().NoError(activeErr)
	s.Empty(active, "an archived production environment is not seeded again")
}

// install stores an installation with the capabilities.
func (f *environmentsFixture) install(s *EnvironmentServiceSuite, capabilities ...string) uuid.UUID {
	createIntegration := f.client.Integration.Create().
		SetProvider("provider-a").
		SetName("provider-a").
		SetDisplayName("Provider A").
		SetProviderInstallationRef(uuid.NewString()).
		SetInstallationConfig([]byte(`{}`))
	intg, createErr := createIntegration.Save(f.ctx)
	s.Require().NoError(createErr)
	f.installed.installed = append(f.installed.installed, &briefInstallation{intg: intg, capabilities: capabilities})
	return intg.ID
}

// production returns the production environment every organization is created with.
func (f *environmentsFixture) production(s *EnvironmentServiceSuite) *ent.Environment {
	queryProduction := f.client.Environment.Query().Where(environment.IsProduction(true))
	production, queryErr := queryProduction.Only(f.ctx)
	s.Require().NoError(queryErr)
	return production
}

// recordUnresolved stores an unresolved value as resolution keys it: its normalized value, empty when the event
// reported none usable.
func (f *environmentsFixture) recordUnresolved(s *EnvironmentServiceSuite, integrationID uuid.UUID, reported string) {
	createUnresolved := f.client.UnresolvedEnvironmentAlias.Create().
		SetIntegrationID(integrationID).
		SetValue(projections.NormalizeString(reported)).
		SetSample(reported).
		SetCount(1).
		SetLastSeenAt(time.Now())
	s.Require().NoError(createUnresolved.Exec(f.ctx))
}

func aliasValues(env *ent.Environment) []string {
	values := make([]string, len(env.Edges.Aliases))
	for i, alias := range env.Edges.Aliases {
		values[i] = alias.Value
	}
	return values
}

func unresolvedValueList(settings *rez.IntegrationEnvironmentSettings) []string {
	values := make([]string, len(settings.Unresolved))
	for i, unresolved := range settings.Unresolved {
		values[i] = unresolved.Value
	}
	return values
}

func (s *EnvironmentServiceSuite) TestCreatedEnvironmentsNormalizeAliasesAndCanBeWatched() {
	f := s.setup()

	params := rez.CreateEnvironmentParams{
		DisplayName: "Staging EU",
		WatchMode:   environment.WatchModePassive,
		Aliases:     []string{" Staging EU ", "stg-eu", "STG EU"},
	}
	staging, createErr := f.service.CreateEnvironment(f.ctx, params)
	s.Require().NoError(createErr)
	s.Equal([]string{"staging-eu", "stg-eu"}, aliasValues(staging))
	s.Equal(environment.WatchModePassive, staging.WatchMode)

	watched := environment.WatchModeWatched
	updated, watchErr := f.service.UpdateEnvironment(f.ctx, staging.ID, rez.UpdateEnvironmentParams{WatchMode: &watched})
	s.Require().NoError(watchErr)
	s.Equal(environment.WatchModeWatched, updated.WatchMode)

	duplicate := rez.CreateEnvironmentParams{DisplayName: "Again", WatchMode: environment.WatchModePassive, Aliases: []string{"STG-EU"}}
	_, duplicateErr := f.service.CreateEnvironment(f.ctx, duplicate)
	s.Equal(errs.CodeConflict, errs.CodeOf(duplicateErr), "a value names at most one environment")

	_, aliasErr := f.service.AddEnvironmentAlias(f.ctx, staging.ID, "production")
	s.Equal(errs.CodeConflict, errs.CodeOf(aliasErr), "production already names the production environment")
	_, invalidErr := f.service.AddEnvironmentAlias(f.ctx, staging.ID, "---")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(invalidErr))
}

func (s *EnvironmentServiceSuite) TestArchiveIsRefusedWhileAnIntegrationDefaultsToTheEnvironment() {
	f := s.setup()
	integrationID := f.install(s, integrations.CapabilityEnvironments)
	params := rez.CreateEnvironmentParams{DisplayName: "Staging", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}}
	staging, createErr := f.service.CreateEnvironment(f.ctx, params)
	s.Require().NoError(createErr)

	_, defaultErr := f.service.SetIntegrationDefaultEnvironment(f.ctx, integrationID, &staging.ID)
	s.Require().NoError(defaultErr)
	s.Equal(errs.CodeConflict, errs.CodeOf(f.service.ArchiveEnvironment(f.ctx, staging.ID)))

	settings, clearErr := f.service.SetIntegrationDefaultEnvironment(f.ctx, integrationID, nil)
	s.Require().NoError(clearErr)
	s.Nil(settings.DefaultEnvironmentID)
	s.Require().NoError(f.service.ArchiveEnvironment(f.ctx, staging.ID))

	_, archivedDefaultErr := f.service.SetIntegrationDefaultEnvironment(f.ctx, integrationID, &staging.ID)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedDefaultErr), "an archived environment cannot be a default")
	_, archivedAliasErr := f.service.AddEnvironmentAlias(f.ctx, staging.ID, "stg")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedAliasErr), "an archived environment gains no alias")

	listed, listErr := f.service.ListEnvironments(f.ctx)
	s.Require().NoError(listErr)
	s.Require().Len(listed, 1, "only active environments are listed")
	s.NotEqual(staging.ID, listed[0].ID)

	queryArchived := f.client.Environment.Query().
		Where(environment.ID(staging.ID)).
		WithAliases()
	archived, archivedErr := queryArchived.Only(f.ctx)
	s.Require().NoError(archivedErr)
	s.NotNil(archived.ArchivedAt)
	s.Empty(archived.Edges.Aliases, "archiving deletes the environment's aliases")

	recreate := rez.CreateEnvironmentParams{DisplayName: "Staging again", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}}
	_, recreateErr := f.service.CreateEnvironment(f.ctx, recreate)
	s.NoError(recreateErr, "an archived environment's alias can name another")
}

func (s *EnvironmentServiceSuite) TestAliasesAndDefaultsResolveUnresolvedValues() {
	f := s.setup()
	integrationID := f.install(s, integrations.CapabilityEnvironments)
	otherIntegrationID := f.install(s, integrations.CapabilityEnvironments)
	production := f.production(s)
	for _, reported := range []string{"Prod-US", "", "qa"} {
		f.recordUnresolved(s, integrationID, reported)
	}
	f.recordUnresolved(s, otherIntegrationID, "qa")

	updated, aliasErr := f.service.AddEnvironmentAlias(f.ctx, production.ID, "PROD US")
	s.Require().NoError(aliasErr)
	s.ElementsMatch([]string{"prod-us", "production"}, aliasValues(updated))
	settings, getErr := f.service.GetIntegrationEnvironmentSettings(f.ctx, integrationID)
	s.Require().NoError(getErr)
	s.ElementsMatch([]string{"", "qa"}, unresolvedValueList(settings))

	settings, defaultErr := f.service.SetIntegrationDefaultEnvironment(f.ctx, integrationID, &production.ID)
	s.Require().NoError(defaultErr)
	s.Equal([]string{"qa"}, unresolvedValueList(settings), "the default resolves events that report no environment")
	s.Equal(production.ID, *settings.DefaultEnvironmentID)

	qa := rez.CreateEnvironmentParams{DisplayName: "QA", WatchMode: environment.WatchModePassive, Aliases: []string{"QA"}}
	_, qaErr := f.service.CreateEnvironment(f.ctx, qa)
	s.Require().NoError(qaErr)
	settings, getErr = f.service.GetIntegrationEnvironmentSettings(f.ctx, integrationID)
	s.Require().NoError(getErr)
	s.Empty(settings.Unresolved, "a new environment's aliases resolve their values")
	otherSettings, otherErr := f.service.GetIntegrationEnvironmentSettings(f.ctx, otherIntegrationID)
	s.Require().NoError(otherErr)
	s.Empty(otherSettings.Unresolved, "aliases belong to the organization, not to one integration")
}

func (s *EnvironmentServiceSuite) TestIntegrationsThatReportNoEnvironmentHaveNoSettings() {
	f := s.setup()
	integrationID := f.install(s, "logs")
	production := f.production(s)

	_, getErr := f.service.GetIntegrationEnvironmentSettings(f.ctx, integrationID)
	s.ErrorIs(getErr, integrations.ErrCapabilityNotSupported)
	_, defaultErr := f.service.SetIntegrationDefaultEnvironment(f.ctx, integrationID, &production.ID)
	s.ErrorIs(defaultErr, integrations.ErrCapabilityNotSupported)
}

func segmentAliasValues(segment *ent.EnvironmentSegment) []string {
	values := make([]string, len(segment.Edges.Aliases))
	for i, alias := range segment.Edges.Aliases {
		values[i] = alias.Value
	}
	return values
}

func (s *EnvironmentServiceSuite) TestSegmentsNestInsideTheirEnvironmentAndArchiveWithTheirSubtree() {
	f := s.setup()
	production := f.production(s)
	stagingParams := rez.CreateEnvironmentParams{DisplayName: "Staging", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}}
	staging, stagingErr := f.service.CreateEnvironment(f.ctx, stagingParams)
	s.Require().NoError(stagingErr)

	createSegment := func(environmentID uuid.UUID, parentID *uuid.UUID, name string, aliases ...string) (*ent.EnvironmentSegment, error) {
		params := rez.CreateEnvironmentSegmentParams{EnvironmentID: environmentID, ParentID: parentID, DisplayName: name, Aliases: aliases}
		return f.service.CreateEnvironmentSegment(f.ctx, params)
	}
	us, usErr := createSegment(production.ID, nil, "US", "US", "production")
	s.Require().NoError(usErr)
	s.Equal([]string{"production", "us"}, segmentAliasValues(us), "a segment alias may repeat an environment alias")
	cell, cellErr := createSegment(production.ID, &us.ID, "Cell 3", "c3")
	s.Require().NoError(cellErr)
	s.Equal(us.ID, *cell.ParentID)
	_, stagingUSErr := createSegment(staging.ID, nil, "US", "us")
	s.NoError(stagingUSErr, "segment aliases are unique within an environment")

	_, otherParentErr := createSegment(staging.ID, &us.ID, "Elsewhere")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(otherParentErr), "a parent is in the segment's environment")
	_, duplicateErr := f.service.AddEnvironmentSegmentAlias(f.ctx, cell.ID, "us")
	s.Equal(errs.CodeConflict, errs.CodeOf(duplicateErr), "a value names at most one segment within an environment")

	renamed, renameErr := f.service.RenameEnvironmentSegment(f.ctx, cell.ID, " Cell three ")
	s.Require().NoError(renameErr)
	s.Equal("Cell three", renamed.DisplayName)

	s.Require().NoError(f.service.ArchiveEnvironmentSegment(f.ctx, us.ID))
	listed, listErr := f.service.ListEnvironments(f.ctx)
	s.Require().NoError(listErr)
	for _, env := range listed {
		if env.ID == production.ID {
			s.Empty(env.Edges.Segments, "archiving a segment archives the segments beneath it")
			s.Equal([]string{productionAlias}, aliasValues(env), "the environment keeps its own aliases")
		}
	}
	_, archivedParentErr := createSegment(production.ID, &us.ID, "Cell 4")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedParentErr))
	_, reusedErr := createSegment(production.ID, nil, "US again", "us", "c3")
	s.NoError(reusedErr, "archiving deletes the aliases of the subtree, so their values can be used again")

	s.Require().NoError(f.service.ArchiveEnvironment(f.ctx, staging.ID))
	_, archivedEnvironmentErr := createSegment(staging.ID, nil, "EU")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedEnvironmentErr))
	remaining, remainingErr := f.client.EnvironmentAlias.Query().Count(f.ctx)
	s.Require().NoError(remainingErr)
	s.Equal(3, remaining, "archiving an environment deletes its segments' aliases: production, us and c3 remain")
}

func (s *EnvironmentServiceSuite) TestArchivingTheEnvironmentDisablesItsWatches() {
	f := newWatchFixture(&s.Suite)
	f.deploy("d-1", "checkout", nil)
	watch := f.define(f.serviceID("checkout"))
	us := f.segment(nil, "US")
	environments := NewEnvironmentService(f.tdb, test.NewClock(time.Now()), &briefInstallations{})

	s.Require().NoError(environments.ArchiveEnvironmentSegment(f.ctx, us))
	s.Nil(f.get(watch.ID).DisabledAt, "archiving a segment leaves the environment's watch running")

	s.Require().NoError(environments.ArchiveEnvironment(f.ctx, f.production))
	s.NotNil(f.get(watch.ID).DisabledAt, "archiving an environment disables its watches")
	s.NotNil(f.get(watch.ID).Edges.ObservationSource, "a disabled watch keeps its observation source")

	tenantID, _ := execution.GetContext(f.ctx).TenantID()
	admin := execution.NewUserContext(f.ctx, &ent.UserAuthSession{UserID: uuid.New(), TenantID: tenantID, Role: userauthsession.RoleAdmin})
	_, enableErr := f.service.SetAutoWatchDefinitionEnabled(admin, watch.ID, true)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(enableErr), "an archived environment's watch cannot be enabled")
	s.NotNil(f.get(watch.ID).DisabledAt)
}
