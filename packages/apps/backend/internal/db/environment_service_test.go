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
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
)

type EnvironmentServiceSuite struct {
	dbTestSuite
}

func TestEnvironmentServiceSuite(t *testing.T) {
	suite.Run(t, &EnvironmentServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

type environmentServiceFixture struct {
	s         *EnvironmentServiceSuite
	tdb       rez.Database
	installed []rez.InstalledIntegration
	service   *EnvironmentService
}

func (s *EnvironmentServiceSuite) newEnvironmentServiceFixture(ctx context.Context, tdb rez.Database) *environmentServiceFixture {
	f := &environmentServiceFixture{s: s, tdb: tdb}
	f.service = NewEnvironmentService(tdb, test.NewClock(time.Now()), s.installedIntegrations(&f.installed))
	return f
}

func (s *EnvironmentServiceSuite) TestCreateOrganizationSeedsWatchedProductionSynchronously() {
	ctx, tdb := s.SetupTestDatabase(test.WithoutSeedOrganization())
	service := NewEnvironmentService(tdb, test.NewClock(time.Now()), s.installedIntegrations(new([]rez.InstalledIntegration)))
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
	s.Equal([]string{productionAlias}, s.aliasValues(production))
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
func (f *environmentServiceFixture) install(ctx context.Context, capabilities ...string) uuid.UUID {
	createIntegration := f.tdb.Client(ctx).Integration.Create().
		SetProvider("provider-a").
		SetName("provider-a").
		SetDisplayName("Provider A").
		SetProviderInstallationRef(uuid.NewString()).
		SetInstallationConfig([]byte(`{}`))
	intg, createErr := createIntegration.Save(ctx)
	f.s.Require().NoError(createErr)
	f.installed = append(f.installed, &briefInstallation{intg: intg, capabilities: capabilities})
	return intg.ID
}

// production returns the production environment every organization is created with.
func (f *environmentServiceFixture) production(ctx context.Context) *ent.Environment {
	queryProduction := f.tdb.Client(ctx).Environment.Query().Where(environment.IsProduction(true))
	production, queryErr := queryProduction.Only(ctx)
	f.s.Require().NoError(queryErr)
	return production
}

// recordUnresolved stores an unresolved value as resolution keys it: its normalized value, empty when the event
// reported none usable.
func (f *environmentServiceFixture) recordUnresolved(ctx context.Context, integrationID uuid.UUID, reported string) {
	createUnresolved := f.tdb.Client(ctx).UnresolvedEnvironmentAlias.Create().
		SetIntegrationID(integrationID).
		SetValue(projections.NormalizeString(reported)).
		SetSample(reported).
		SetCount(1).
		SetLastSeenAt(time.Now())
	f.s.Require().NoError(createUnresolved.Exec(ctx))
}

func (s *EnvironmentServiceSuite) aliasValues(env *ent.Environment) []string {
	values := make([]string, len(env.Edges.Aliases))
	for i, alias := range env.Edges.Aliases {
		values[i] = alias.Value
	}
	return values
}

func (s *dbTestSuite) unresolvedValueList(settings *rez.IntegrationEnvironmentSettings) []string {
	values := make([]string, len(settings.Unresolved))
	for i, unresolved := range settings.Unresolved {
		values[i] = unresolved.Value
	}
	return values
}

func (s *EnvironmentServiceSuite) TestCreatedEnvironmentsNormalizeAliasesAndCanBeWatched() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentServiceFixture(ctx, tdb)

	params := rez.CreateEnvironmentParams{
		DisplayName: "Staging EU",
		WatchMode:   environment.WatchModePassive,
		Aliases:     []string{" Staging EU ", "stg-eu", "STG EU"},
	}
	staging, createErr := f.service.CreateEnvironment(ctx, params)
	s.Require().NoError(createErr)
	s.Equal([]string{"staging-eu", "stg-eu"}, s.aliasValues(staging))
	s.Equal(environment.WatchModePassive, staging.WatchMode)

	watched := environment.WatchModeWatched
	updated, watchErr := f.service.UpdateEnvironment(ctx, staging.ID, rez.UpdateEnvironmentParams{WatchMode: &watched})
	s.Require().NoError(watchErr)
	s.Equal(environment.WatchModeWatched, updated.WatchMode)

	duplicate := rez.CreateEnvironmentParams{DisplayName: "Again", WatchMode: environment.WatchModePassive, Aliases: []string{"STG-EU"}}
	_, duplicateErr := f.service.CreateEnvironment(ctx, duplicate)
	s.Equal(errs.CodeConflict, errs.CodeOf(duplicateErr), "a value names at most one environment")

	_, aliasErr := f.service.AddEnvironmentAlias(ctx, staging.ID, "production")
	s.Equal(errs.CodeConflict, errs.CodeOf(aliasErr), "production already names the production environment")
	_, invalidErr := f.service.AddEnvironmentAlias(ctx, staging.ID, "---")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(invalidErr))
}

func (s *EnvironmentServiceSuite) TestArchiveIsRefusedWhileAnIntegrationDefaultsToTheEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentServiceFixture(ctx, tdb)
	integrationID := f.install(ctx, integrations.CapabilityEnvironments)
	params := rez.CreateEnvironmentParams{DisplayName: "Staging", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}}
	staging, createErr := f.service.CreateEnvironment(ctx, params)
	s.Require().NoError(createErr)

	_, defaultErr := f.service.SetIntegrationDefaultEnvironment(ctx, integrationID, &staging.ID)
	s.Require().NoError(defaultErr)
	s.Equal(errs.CodeConflict, errs.CodeOf(f.service.ArchiveEnvironment(ctx, staging.ID)))

	settings, clearErr := f.service.SetIntegrationDefaultEnvironment(ctx, integrationID, nil)
	s.Require().NoError(clearErr)
	s.Nil(settings.DefaultEnvironmentID)
	s.Require().NoError(f.service.ArchiveEnvironment(ctx, staging.ID))

	_, archivedDefaultErr := f.service.SetIntegrationDefaultEnvironment(ctx, integrationID, &staging.ID)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedDefaultErr), "an archived environment cannot be a default")
	_, archivedAliasErr := f.service.AddEnvironmentAlias(ctx, staging.ID, "stg")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedAliasErr), "an archived environment gains no alias")

	listed, listErr := f.service.ListEnvironments(ctx)
	s.Require().NoError(listErr)
	s.Require().Len(listed, 1, "only active environments are listed")
	s.NotEqual(staging.ID, listed[0].ID)

	queryArchived := f.tdb.Client(ctx).Environment.Query().
		Where(environment.ID(staging.ID)).
		WithAliases()
	archived, archivedErr := queryArchived.Only(ctx)
	s.Require().NoError(archivedErr)
	s.NotNil(archived.ArchivedAt)
	s.Empty(archived.Edges.Aliases, "archiving deletes the environment's aliases")

	recreate := rez.CreateEnvironmentParams{DisplayName: "Staging again", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}}
	_, recreateErr := f.service.CreateEnvironment(ctx, recreate)
	s.NoError(recreateErr, "an archived environment's alias can name another")
}

func (s *EnvironmentServiceSuite) TestAliasesAndDefaultsResolveUnresolvedValues() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentServiceFixture(ctx, tdb)
	integrationID := f.install(ctx, integrations.CapabilityEnvironments)
	otherIntegrationID := f.install(ctx, integrations.CapabilityEnvironments)
	production := f.production(ctx)
	for _, reported := range []string{"Prod-US", "", "qa"} {
		f.recordUnresolved(ctx, integrationID, reported)
	}
	f.recordUnresolved(ctx, otherIntegrationID, "qa")

	updated, aliasErr := f.service.AddEnvironmentAlias(ctx, production.ID, "PROD US")
	s.Require().NoError(aliasErr)
	s.ElementsMatch([]string{"prod-us", "production"}, s.aliasValues(updated))
	settings, getErr := f.service.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.Require().NoError(getErr)
	s.ElementsMatch([]string{"", "qa"}, s.unresolvedValueList(settings))

	settings, defaultErr := f.service.SetIntegrationDefaultEnvironment(ctx, integrationID, &production.ID)
	s.Require().NoError(defaultErr)
	s.Equal([]string{"qa"}, s.unresolvedValueList(settings), "the default resolves events that report no environment")
	s.Equal(production.ID, *settings.DefaultEnvironmentID)

	qa := rez.CreateEnvironmentParams{DisplayName: "QA", WatchMode: environment.WatchModePassive, Aliases: []string{"QA"}}
	_, qaErr := f.service.CreateEnvironment(ctx, qa)
	s.Require().NoError(qaErr)
	settings, getErr = f.service.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.Require().NoError(getErr)
	s.Empty(settings.Unresolved, "a new environment's aliases resolve their values")
	otherSettings, otherErr := f.service.GetIntegrationEnvironmentSettings(ctx, otherIntegrationID)
	s.Require().NoError(otherErr)
	s.Empty(otherSettings.Unresolved, "aliases belong to the organization, not to one integration")
}

func (s *EnvironmentServiceSuite) TestIntegrationsThatReportNoEnvironmentHaveNoSettings() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentServiceFixture(ctx, tdb)
	integrationID := f.install(ctx, "logs")
	production := f.production(ctx)

	_, getErr := f.service.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.ErrorIs(getErr, integrations.ErrCapabilityNotSupported)
	_, defaultErr := f.service.SetIntegrationDefaultEnvironment(ctx, integrationID, &production.ID)
	s.ErrorIs(defaultErr, integrations.ErrCapabilityNotSupported)
}

func (s *EnvironmentServiceSuite) segmentAliasValues(segment *ent.EnvironmentSegment) []string {
	values := make([]string, len(segment.Edges.Aliases))
	for i, alias := range segment.Edges.Aliases {
		values[i] = alias.Value
	}
	return values
}

func (s *EnvironmentServiceSuite) TestSegmentsNestInsideTheirEnvironmentAndArchiveWithTheirSubtree() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentServiceFixture(ctx, tdb)
	production := f.production(ctx)
	stagingParams := rez.CreateEnvironmentParams{DisplayName: "Staging", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}}
	staging, stagingErr := f.service.CreateEnvironment(ctx, stagingParams)
	s.Require().NoError(stagingErr)

	createSegment := func(environmentID uuid.UUID, parentID *uuid.UUID, name string, aliases ...string) (*ent.EnvironmentSegment, error) {
		params := rez.CreateEnvironmentSegmentParams{EnvironmentID: environmentID, ParentID: parentID, DisplayName: name, Aliases: aliases}
		return f.service.CreateEnvironmentSegment(ctx, params)
	}
	us, usErr := createSegment(production.ID, nil, "US", "US", "production")
	s.Require().NoError(usErr)
	s.Equal([]string{"production", "us"}, s.segmentAliasValues(us), "a segment alias may repeat an environment alias")
	cell, cellErr := createSegment(production.ID, &us.ID, "Cell 3", "c3")
	s.Require().NoError(cellErr)
	s.Equal(us.ID, *cell.ParentID)
	_, stagingUSErr := createSegment(staging.ID, nil, "US", "us")
	s.NoError(stagingUSErr, "segment aliases are unique within an environment")

	_, otherParentErr := createSegment(staging.ID, &us.ID, "Elsewhere")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(otherParentErr), "a parent is in the segment's environment")
	_, duplicateErr := f.service.AddEnvironmentSegmentAlias(ctx, cell.ID, "us")
	s.Equal(errs.CodeConflict, errs.CodeOf(duplicateErr), "a value names at most one segment within an environment")

	renamed, renameErr := f.service.RenameEnvironmentSegment(ctx, cell.ID, " Cell three ")
	s.Require().NoError(renameErr)
	s.Equal("Cell three", renamed.DisplayName)

	s.Require().NoError(f.service.ArchiveEnvironmentSegment(ctx, us.ID))
	listed, listErr := f.service.ListEnvironments(ctx)
	s.Require().NoError(listErr)
	for _, env := range listed {
		if env.ID == production.ID {
			s.Empty(env.Edges.Segments, "archiving a segment archives the segments beneath it")
			s.Equal([]string{productionAlias}, s.aliasValues(env), "the environment keeps its own aliases")
		}
	}
	_, archivedParentErr := createSegment(production.ID, &us.ID, "Cell 4")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedParentErr))
	_, reusedErr := createSegment(production.ID, nil, "US again", "us", "c3")
	s.NoError(reusedErr, "archiving deletes the aliases of the subtree, so their values can be used again")

	s.Require().NoError(f.service.ArchiveEnvironment(ctx, staging.ID))
	_, archivedEnvironmentErr := createSegment(staging.ID, nil, "EU")
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(archivedEnvironmentErr))
	remaining, remainingErr := f.tdb.Client(ctx).EnvironmentAlias.Query().Count(ctx)
	s.Require().NoError(remainingErr)
	s.Equal(3, remaining, "archiving an environment deletes its segments' aliases: production, us and c3 remain")
}

func (s *EnvironmentServiceSuite) TestArchivingTheEnvironmentDisablesItsWatches() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAutoWatchDefinitionServiceFixture(ctx, tdb)
	f.deploy(ctx, "d-1", "checkout", nil)
	watch := f.define(ctx, f.serviceID(ctx, "checkout"))
	us := f.segment(ctx, nil, "US")
	environments := NewEnvironmentService(f.tdb, test.NewClock(time.Now()), s.installedIntegrations(new([]rez.InstalledIntegration)))

	s.Require().NoError(environments.ArchiveEnvironmentSegment(ctx, us))
	s.Nil(f.get(ctx, watch.ID).DisabledAt, "archiving a segment leaves the environment's watch running")

	s.Require().NoError(environments.ArchiveEnvironment(ctx, f.production))
	s.NotNil(f.get(ctx, watch.ID).DisabledAt, "archiving an environment disables its watches")
	s.NotNil(f.get(ctx, watch.ID).Edges.ObservationSource, "a disabled watch keeps its observation source")

	tenantID, _ := execution.GetContext(ctx).TenantID()
	admin := execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: uuid.New(), TenantID: tenantID, Role: userauthsession.RoleAdmin})
	_, enableErr := f.service.SetAutoWatchDefinitionEnabled(admin, watch.ID, true)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(enableErr), "an archived environment's watch cannot be enabled")
	s.NotNil(f.get(ctx, watch.ID).DisabledAt)
}

func (s *EnvironmentServiceSuite) TestShuttingDownAnEnvironmentDisablesItsHealthProfiles() {
	ctx, tdb := s.SetupTestDatabase()
	health, _ := s.newEntityHealthFixture(ctx, tdb)
	environments := NewEnvironmentService(tdb, health.clock, s.installedIntegrations(new([]rez.InstalledIntegration)))
	check := health.mustSave(0, true, health.check("Checkout", "checkout")).Edges.Checks[0]
	health.claim(ctx, check.ID)

	passive := environment.WatchModePassive
	_, passiveErr := environments.UpdateEnvironment(ctx, health.production, rez.UpdateEnvironmentParams{WatchMode: &passive})
	s.Require().NoError(passiveErr)
	disabled := health.profile()
	s.False(disabled.Enabled)
	s.Equal(2, disabled.Version, "disabling resets the profile's current evidence")
	stopped := health.getCheck(ctx, check.ID)
	s.Nil(stopped.ClaimToken)
	s.Nil(stopped.NextDueAt)

	watched := environment.WatchModeWatched
	_, watchedErr := environments.UpdateEnvironment(ctx, health.production, rez.UpdateEnvironmentParams{WatchMode: &watched})
	s.Require().NoError(watchedErr)
	s.False(health.profile().Enabled, "returning to watched needs explicit enablement")

	created, createErr := environments.CreateEnvironment(ctx, rez.CreateEnvironmentParams{DisplayName: "Staging", WatchMode: watched})
	s.Require().NoError(createErr)
	staging := *health
	staging.production = created.ID
	staging.mustSave(0, true, staging.check("Checkout", "checkout"))
	s.Require().NoError(environments.ArchiveEnvironment(ctx, created.ID))
	archived := staging.profile()
	s.False(archived.Enabled, "archiving the environment disables its profiles")
	s.Equal(2, archived.Version)
}

func (s *EnvironmentServiceSuite) TestArchivingASegmentInvalidatesItsHealthChecks() {
	ctx, tdb := s.SetupTestDatabase()
	health, _ := s.newEntityHealthFixture(ctx, tdb)
	environments := NewEnvironmentService(tdb, health.clock, s.installedIntegrations(new([]rez.InstalledIntegration)))
	segmentID := s.CreateEnvironmentSegment(ctx, tdb, health.production, nil, "eu")
	segmented := health.check("Checkout in eu", "checkout")
	segmented.SegmentID = &segmentID
	profile := health.mustSave(0, true, health.check("Checkout", "checkout"), segmented)

	s.Require().NoError(environments.ArchiveEnvironmentSegment(ctx, segmentID))

	whole, inSegment := health.getCheck(ctx, profile.Edges.Checks[0].ID), health.getCheck(ctx, profile.Edges.Checks[1].ID)
	s.Nil(whole.InvalidatedAt, "unrelated checks continue")
	s.NotNil(whole.NextDueAt)
	s.Require().NotNil(inSegment.Invalidation)
	s.Equal(schematypes.EntityHealthBindingSegmentArchived, *inSegment.Invalidation)
	s.Nil(inSegment.NextDueAt)
	s.Equal(1, health.profile().Version, "invalidating a check is not an edit")

	_, enableErr := health.save(health.adminCtx, 1, true, health.kept(whole), health.kept(inSegment))
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(enableErr), "an invalid binding needs fresh confirmation")
	disabled := health.mustSave(1, false, health.kept(whole), health.kept(inSegment))
	s.False(disabled.Enabled, "a manager can disable without revalidating")
}
