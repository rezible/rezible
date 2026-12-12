package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	intgactivity "github.com/rezible/rezible/ent/integrationactivity"
	unresolvedalias "github.com/rezible/rezible/ent/unresolvedenvironmentalias"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/test"
)

type EnvironmentResolutionServiceSuite struct {
	dbTestSuite
}

func TestEnvironmentResolutionServiceSuite(t *testing.T) {
	suite.Run(t, &EnvironmentResolutionServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// environmentResolutionServiceFixture holds the database the EnvironmentResolutionServiceSuite tests use.
type environmentResolutionServiceFixture struct {
	s   *EnvironmentResolutionServiceSuite
	tdb rez.Database
}

func (s *EnvironmentResolutionServiceSuite) newEnvironmentResolutionServiceFixture(ctx context.Context, tdb rez.Database) *environmentResolutionServiceFixture {
	return &environmentResolutionServiceFixture{s: s, tdb: tdb}
}

func (f *environmentResolutionServiceFixture) install(ctx context.Context) uuid.UUID {
	createIntegration := f.tdb.Client(ctx).Integration.Create().
		SetProvider("provider-a").
		SetName("provider-a").
		SetDisplayName("Provider A").
		SetProviderInstallationRef(uuid.NewString()).
		SetInstallationConfig([]byte(`{}`))
	intg, createErr := createIntegration.Save(ctx)
	f.s.Require().NoError(createErr)
	return intg.ID
}

func (s *EnvironmentResolutionServiceSuite) TestReportedEnvironmentScopesResolveThroughAliases() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentResolutionServiceFixture(ctx, tdb)
	integrationID := f.install(ctx)
	installed := &briefInstallations{installed: []rez.InstalledIntegration{&briefInstallation{intg: &ent.Integration{ID: integrationID}, capabilities: []string{integrations.CapabilityEnvironments}}}}
	environments := NewEnvironmentService(tdb, test.NewClock(time.Now()), installed)
	productionID := s.ProductionEnvironmentID(ctx, tdb)
	_, aliasErr := environments.AddEnvironmentAlias(ctx, productionID, "prod")
	s.Require().NoError(aliasErr)
	stagingParams := rez.CreateEnvironmentParams{DisplayName: "Staging", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}}
	staging, stagingErr := environments.CreateEnvironment(ctx, stagingParams)
	s.Require().NoError(stagingErr)

	// Without a default, an event that reports no environment resolves to none.
	resolver := NewEnvironmentResolutionService(tdb, test.NewClock(time.Now()))
	missing, missingErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, []rez.ReportedEnvironmentScope{{}})
	s.Require().NoError(missingErr)
	s.Nil(missing[0].Resolved)

	_, defaultErr := environments.SetIntegrationDefaultEnvironment(ctx, integrationID, &staging.ID)
	s.Require().NoError(defaultErr)

	reported := []rez.ReportedEnvironmentScope{
		{Environment: " PROD ", EnvironmentField: "env"},
		{Environment: "production"},
		{Environment: "staging"},
		{},
		{Environment: "---", EnvironmentField: "env"},
		{Environment: "qa", EnvironmentField: "env"},
	}
	envScopes, resolveErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, reported)
	s.Require().NoError(resolveErr)

	got := make([]*rez.ResolvedEnvironmentScope, len(envScopes))
	for i, envScope := range envScopes {
		got[i] = envScope.Resolved
	}
	s.Equal([]*rez.ResolvedEnvironmentScope{
		{EnvironmentID: productionID, WatchMode: environment.WatchModeWatched},
		{EnvironmentID: productionID, WatchMode: environment.WatchModeWatched},
		{EnvironmentID: staging.ID, WatchMode: environment.WatchModePassive},
		{EnvironmentID: staging.ID, WatchMode: environment.WatchModePassive},
		nil,
		nil,
	}, got, "the default applies only when no environment is reported, never to an invalid value")
	s.Equal("PROD", envScopes[0].Reported.Environment, "the reported value is kept as reported")

	settings, settingsErr := environments.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.Require().NoError(settingsErr)
	s.Equal(3, settings.UnresolvedEvents, "the count keeps events whose values a later setting resolved")
	s.ElementsMatch([]string{"", "qa"}, s.unresolvedValueList(settings))

	watched := environment.WatchModeWatched
	_, watchErr := environments.UpdateEnvironment(ctx, staging.ID, rez.UpdateEnvironmentParams{WatchMode: &watched})
	s.Require().NoError(watchErr)
	watchedScopes, watchedErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, []rez.ReportedEnvironmentScope{{}})
	s.Require().NoError(watchedErr)
	s.Require().NotNil(watchedScopes[0].Resolved)
	s.Equal(environment.WatchModeWatched, watchedScopes[0].Resolved.WatchMode, "events received after the environment is watched project")

	s.Require().NoError(environments.ArchiveEnvironment(ctx, productionID))
	archived, archivedErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, []rez.ReportedEnvironmentScope{{Environment: "prod"}})
	s.Require().NoError(archivedErr)
	s.Nil(archived[0].Resolved, "an archived environment resolves no events")
}

func (s *EnvironmentResolutionServiceSuite) TestSegmentsResolveWithinTheResolvedEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentResolutionServiceFixture(ctx, tdb)
	integrationID := f.install(ctx)
	installed := &briefInstallations{installed: []rez.InstalledIntegration{&briefInstallation{intg: &ent.Integration{ID: integrationID}, capabilities: []string{integrations.CapabilityEnvironments}}}}
	environments := NewEnvironmentService(tdb, test.NewClock(time.Now()), installed)
	productionID := s.ProductionEnvironmentID(ctx, tdb)
	_, aliasErr := environments.AddEnvironmentAlias(ctx, productionID, "prod-us")
	s.Require().NoError(aliasErr)
	us, usErr := environments.CreateEnvironmentSegment(ctx, rez.CreateEnvironmentSegmentParams{EnvironmentID: productionID, DisplayName: "US", Aliases: []string{"us", "prod-us"}})
	s.Require().NoError(usErr)
	cell, cellErr := environments.CreateEnvironmentSegment(ctx, rez.CreateEnvironmentSegmentParams{EnvironmentID: productionID, ParentID: &us.ID, DisplayName: "Cell 3", Aliases: []string{"c3"}})
	s.Require().NoError(cellErr)
	staging, stagingErr := environments.CreateEnvironment(ctx, rez.CreateEnvironmentParams{DisplayName: "Staging", WatchMode: environment.WatchModePassive, Aliases: []string{"staging"}})
	s.Require().NoError(stagingErr)
	_, stagingEUErr := environments.CreateEnvironmentSegment(ctx, rez.CreateEnvironmentSegmentParams{EnvironmentID: staging.ID, DisplayName: "EU", Aliases: []string{"eu"}})
	s.Require().NoError(stagingEUErr)

	resolver := NewEnvironmentResolutionService(tdb, test.NewClock(time.Now()))
	// A delivery with only an unresolved segment creates no IntegrationActivity row.
	onlySegmentMiss, onlySegmentErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, []rez.ReportedEnvironmentScope{{Environment: "production", Segments: []string{"eu"}}})
	s.Require().NoError(onlySegmentErr)
	s.Require().NotNil(onlySegmentMiss[0].Resolved)
	s.Nil(onlySegmentMiss[0].Resolved.EnvironmentSegmentID)
	activityExists, activityErr := tdb.Client(ctx).IntegrationActivity.Query().Where(intgactivity.IntegrationID(integrationID)).Exist(ctx)
	s.Require().NoError(activityErr)
	s.False(activityExists, "segment-only misses do not create an integration activity row")

	reported := []rez.ReportedEnvironmentScope{
		{Environment: "production", Segments: []string{"C3", "us"}},
		{Environment: "production", Segments: []string{"Cell 9", "us"}},
		{Environment: "prod-us"},
		{Environment: "production", Segments: []string{"eu"}},
		{Environment: "production", Segments: []string{"---", " "}},
		{Environment: "unknown", Segments: []string{"us"}},
	}
	envScopes, resolveErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, reported)
	s.Require().NoError(resolveErr)
	segments := make([]*uuid.UUID, len(envScopes))
	for i, envScope := range envScopes {
		if envScope.Resolved != nil {
			segments[i] = envScope.Resolved.EnvironmentSegmentID
		}
	}
	s.Equal([]*uuid.UUID{&cell.ID, &us.ID, &us.ID, nil, nil, nil}, segments,
		"the first candidate naming a segment of the resolved environment wins, the environment value last")
	s.Equal([]string{"Cell 9", "us"}, envScopes[1].Reported.Segments, "the reported values are kept as reported")

	settings, settingsErr := environments.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.Require().NoError(settingsErr)
	type unresolvedRow struct {
		environment *uuid.UUID
		value       string
	}
	rows := func(settings *rez.IntegrationEnvironmentSettings) []unresolvedRow {
		got := make([]unresolvedRow, len(settings.Unresolved))
		for i, row := range settings.Unresolved {
			got[i] = unresolvedRow{row.EnvironmentID, row.Value}
		}
		return got
	}
	s.ElementsMatch([]unresolvedRow{{nil, "unknown"}, {&productionID, "cell-9"}, {&productionID, "eu"}}, rows(settings),
		"segment values tried before the match are recorded in the environment; the environment value tried as a segment is not")
	s.Equal(1, settings.UnresolvedEvents, "a segment value that names nothing never leaves the event unresolved")

	_, cellAliasErr := environments.AddEnvironmentSegmentAlias(ctx, cell.ID, "cell-9")
	s.Require().NoError(cellAliasErr)
	settings, settingsErr = environments.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.Require().NoError(settingsErr)
	s.ElementsMatch([]unresolvedRow{{nil, "unknown"}, {&productionID, "eu"}}, rows(settings), "adding the alias deletes the rows it resolves")

	s.Require().NoError(environments.ArchiveEnvironmentSegment(ctx, cell.ID))
	archived, archivedErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, []rez.ReportedEnvironmentScope{{Environment: "production", Segments: []string{"c3"}}})
	s.Require().NoError(archivedErr)
	s.Require().NotNil(archived[0].Resolved)
	s.Nil(archived[0].Resolved.EnvironmentSegmentID, "an archived segment resolves no events")

	s.Require().NoError(environments.ArchiveEnvironment(ctx, productionID))
	settings, settingsErr = environments.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.Require().NoError(settingsErr)
	s.Equal([]unresolvedRow{{nil, "unknown"}}, rows(settings), "archiving the environment deletes the segment values reported in it")

	// Recording an unresolved segment after its environment was archived drops the row instead of creating an orphan.
	stale := &unresolvedValues{}
	stale.addSegment(productionID, "stale-seg", "stale-seg")
	s.Require().NoError(resolver.recordUnresolved(ctx, integrationID, stale))
	settings, settingsErr = environments.GetIntegrationEnvironmentSettings(ctx, integrationID)
	s.Require().NoError(settingsErr)
	s.Equal([]unresolvedRow{{nil, "unknown"}}, rows(settings), "segment misses for an archived environment are not recorded")
}

func (s *EnvironmentResolutionServiceSuite) TestUnresolvedValuesCountEveryEventAndKeepTheMostRecent() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentResolutionServiceFixture(ctx, tdb)
	integrationID := f.install(ctx)
	clock := test.NewClock(time.Now())
	resolver := NewEnvironmentResolutionService(tdb, clock)

	first := make([]rez.ReportedEnvironmentScope, 0, maxUnresolvedAliases+1)
	for i := range maxUnresolvedAliases {
		first = append(first, rez.ReportedEnvironmentScope{Environment: fmt.Sprintf("old-%d", i)})
	}
	first = append(first, rez.ReportedEnvironmentScope{Environment: "old-0"})
	_, firstErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, first)
	s.Require().NoError(firstErr)

	clock.Advance(time.Minute)
	// More new values than the cap, then a stored one: the stored value is still counted.
	second := make([]rez.ReportedEnvironmentScope, 0, maxUnresolvedAliases+1)
	for i := range maxUnresolvedAliases {
		second = append(second, rez.ReportedEnvironmentScope{Environment: fmt.Sprintf("new-%d", i)})
	}
	second = append(second, rez.ReportedEnvironmentScope{Environment: "old-0"})
	_, secondErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, second)
	s.Require().NoError(secondErr)

	unresolved, unresolvedErr := tdb.Client(ctx).UnresolvedEnvironmentAlias.Query().
		Where(unresolvedalias.IntegrationID(integrationID)).
		All(ctx)
	s.Require().NoError(unresolvedErr)
	s.Len(unresolved, maxUnresolvedAliases)
	counts := map[string]int{}
	for _, row := range unresolved {
		counts[row.Value] = row.Count
	}
	s.Equal(1, counts["new-0"])
	s.NotContains(counts, fmt.Sprintf("new-%d", maxUnresolvedAliases-1), "new values beyond the cap are dropped")
	s.Equal(3, counts["old-0"], "a repeated value counts every event")

	activity, activityErr := tdb.Client(ctx).IntegrationActivity.Query().
		Where(intgactivity.IntegrationID(integrationID)).
		Only(ctx)
	s.Require().NoError(activityErr)
	s.Equal(2*maxUnresolvedAliases+2, activity.UnresolvedEnvironmentEvents, "the activity counts events whose values were evicted")
}

func (s *EnvironmentResolutionServiceSuite) TestLongMultiByteValuesAreRecordedWithoutFailingTheDelivery() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newEnvironmentResolutionServiceFixture(ctx, tdb)
	integrationID := f.install(ctx)
	resolver := NewEnvironmentResolutionService(tdb, test.NewClock(time.Now()))
	productionID := s.ProductionEnvironmentID(ctx, tdb)

	tooLong := strings.Repeat("prod-é", 60)
	longSample := strings.Repeat("é", 200) + "qa"
	reported := []rez.ReportedEnvironmentScope{
		{Environment: tooLong},
		{Environment: longSample},
		{Environment: "production"},
	}
	envScopes, resolveErr := resolver.ResolveEnvironmentScopes(ctx, integrationID, reported)
	s.Require().NoError(resolveErr)
	s.Require().NotNil(envScopes[2].Resolved)
	s.Equal(environment.WatchModeWatched, envScopes[2].Resolved.WatchMode)
	s.Equal(productionID, envScopes[2].Resolved.EnvironmentID, "a valid environment scope in the same delivery still resolves")

	unresolved, unresolvedErr := tdb.Client(ctx).UnresolvedEnvironmentAlias.Query().
		Where(unresolvedalias.IntegrationID(integrationID)).
		All(ctx)
	s.Require().NoError(unresolvedErr)
	stored := map[string]*ent.UnresolvedEnvironmentAlias{}
	for _, row := range unresolved {
		stored[row.Value] = row
		s.True(utf8.ValidString(row.Sample))
	}
	s.Require().Contains(stored, "", "a value too long to be an alias is recorded as no usable value")
	s.Require().Contains(stored, "qa")
	s.True(strings.HasPrefix(tooLong, stored[""].Sample), "the sample is cut on a character boundary")
}
