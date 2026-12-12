package db

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	ic "github.com/rezible/rezible/ent/incidentchange"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	"github.com/rezible/rezible/ent/incidentseverity"
	"github.com/rezible/rezible/ent/retrospective"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type IncidentDetailsServiceSuite struct {
	dbTestSuite
	incidentNumber int
}

func TestIncidentDetailsServiceSuite(t *testing.T) {
	suite.Run(t, &IncidentDetailsServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// incidentDetailsServiceFixture holds the database and the incident details service the IncidentDetailsServiceSuite
// tests use.
type incidentDetailsServiceFixture struct {
	s       *IncidentDetailsServiceSuite
	tdb     rez.Database
	service *IncidentDetailsService
}

func (s *IncidentDetailsServiceSuite) newIncidentDetailsServiceFixture(ctx context.Context, tdb rez.Database) *incidentDetailsServiceFixture {
	// The strict mocks and the missing retrospective service fail any test that runs milestone lifecycle effects.
	svc, svcErr := NewIncidentDetailsService(tdb, mocks.NewMockMessageQueue(s.T()), mocks.NewMockSituationService(s.T()), nil)
	s.Require().NoError(svcErr)
	return &incidentDetailsServiceFixture{s: s, tdb: tdb, service: svc}
}

func (f *incidentDetailsServiceFixture) createIncident(ctx context.Context, title string, openedAt time.Time) *ent.Incident {
	createSeverity := f.tdb.Client(ctx).IncidentSeverity.Create().
		SetName("SEV-" + uuid.NewString()).
		SetRank(1)
	severity, severityErr := createSeverity.Save(ctx)
	f.s.Require().NoError(severityErr)
	f.s.incidentNumber++
	createIncident := f.tdb.Client(ctx).Incident.Create().
		SetSystemAnalysis(f.tdb.Client(ctx).SystemAnalysis.Create().SaveX(ctx)).
		SetNumber(f.s.incidentNumber).
		SetTitle(title).
		SetSeverityID(severity.ID).
		SetOpenedAt(openedAt)
	inc, incidentErr := createIncident.Save(ctx)
	f.s.Require().NoError(incidentErr)
	return inc
}

func (s *IncidentDetailsServiceSuite) TestRecordObservedIncident() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentDetailsServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	severityID := client.IncidentSeverity.Create().SetName("SEV-" + uuid.NewString()).SetRank(1).SaveX(ctx).ID
	typeID := client.IncidentType.Create().SetName("Type " + uuid.NewString()).SaveX(ctx).ID
	ref := rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "incidents", ResourceRef: "incident-" + uuid.NewString()}
	observedAt := time.Now()
	record := func(ref rez.ProviderResourceRef, title string) uuid.UUID {
		observedAt = observedAt.Add(time.Minute)
		params := rez.RecordObservedIncidentParams{
			ProviderResourceRef: ref,
			Title:               title,
			SeverityID:          severityID,
			TypeID:              typeID,
			OpenedAt:            time.Now(),
			ObservedAt:          observedAt,
		}
		id, recordErr := f.service.RecordObservedIncident(ctx, params)
		s.Require().NoError(recordErr)
		return id
	}

	first := record(ref, "Search outage")
	s.Equal(first, record(ref, "Search outage, all regions"), "the same provider reference updates one incident")
	s.Equal("Search outage, all regions", client.Incident.GetX(ctx, first).Title)

	otherNamespace := ref
	otherNamespace.ProviderNamespace = "other"
	s.NotEqual(first, record(otherNamespace, "Search outage"), "the namespace is part of the reference")
}

// observedIncident records observations of one provider incident, opened at 10:00.
type observedIncident struct {
	s       *dbTestSuite
	service *IncidentDetailsService
	params  rez.RecordObservedIncidentParams
}

func (f *incidentDetailsServiceFixture) observedIncident(ctx context.Context) *observedIncident {
	return f.s.dbTestSuite.observedIncident(ctx, f.tdb, f.service)
}

func (s *dbTestSuite) observedIncident(ctx context.Context, tdb rez.Database, service *IncidentDetailsService) *observedIncident {
	client := tdb.Client(ctx)
	params := rez.RecordObservedIncidentParams{
		ProviderResourceRef: rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "incidents", ResourceRef: "incident-" + uuid.NewString()},
		Title:               "Search outage",
		SeverityID:          client.IncidentSeverity.Create().SetName("SEV-" + uuid.NewString()).SetRank(1).SaveX(ctx).ID,
		TypeID:              client.IncidentType.Create().SetName("Type " + uuid.NewString()).SaveX(ctx).ID,
		OpenedAt:            observedClock(0),
	}
	return &observedIncident{s: s, service: service, params: params}
}

// observedClock is the time the given minutes after 10:00.
func observedClock(minutes int) time.Time {
	return time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute)
}

// observe records the observation at the minute, resolved at the given minute or unresolved when it is nil.
func (o *observedIncident) observe(ctx context.Context, minute int, resolvedMinute *int) (uuid.UUID, error) {
	params := o.params
	params.ObservedAt = observedClock(minute)
	if resolvedMinute != nil {
		params.ResolvedAt = new(observedClock(*resolvedMinute))
	}
	return o.service.RecordObservedIncident(ctx, params)
}

func (o *observedIncident) mustObserve(ctx context.Context, minute int, resolvedMinute *int) uuid.UUID {
	id, observeErr := o.observe(ctx, minute, resolvedMinute)
	o.s.Require().NoError(observeErr)
	return id
}

func (s *IncidentDetailsServiceSuite) TestFirstImportOfAnObservedIncident() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentDetailsServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)

	s.Run("a resolved incident is created resolved, without lifecycle effects", func() {
		id := f.observedIncident(ctx).mustObserve(ctx, 40, new(30))
		inc := client.Incident.Query().
			Where(incident.ID(id)).
			WithMilestones().
			WithRetrospective().
			OnlyX(ctx)
		s.Equal(incident.ResponseStateResolved, inc.ResponseState)
		s.Require().NotNil(inc.ResolvedAt)
		s.True(inc.ResolvedAt.Equal(observedClock(30)))
		s.Require().NotNil(inc.ProviderObservedAt)
		s.True(inc.ProviderObservedAt.Equal(observedClock(40)))
		s.Require().Len(inc.Edges.Milestones, 1)
		resolution := inc.Edges.Milestones[0]
		s.Equal(im.KindResolution, resolution.Kind)
		s.True(resolution.Timestamp.Equal(observedClock(30)))
		s.Equal("test", resolution.Source, "the provider recorded it")
		s.Nil(resolution.UserID)
		s.Nil(inc.Edges.Retrospective, "a resolved import starts no retrospective")
	})

	s.Run("an unresolved incident is created started, without milestones", func() {
		id := f.observedIncident(ctx).mustObserve(ctx, 5, nil)
		inc := client.Incident.Query().
			Where(incident.ID(id)).
			WithMilestones().
			OnlyX(ctx)
		s.Equal(incident.ResponseStateStarted, inc.ResponseState)
		s.Nil(inc.ResolvedAt)
		s.Empty(inc.Edges.Milestones)
	})

	s.Run("a resolution before the opening is invalid", func() {
		before := client.Incident.Query().CountX(ctx)
		_, observeErr := f.observedIncident(ctx).observe(ctx, 5, new(-1))
		s.Equal(errs.CodeInvalidInput, errs.CodeOf(observeErr))
		s.Equal(before, client.Incident.Query().CountX(ctx))
	})

	s.Run("an observation without a provider time is invalid", func() {
		observed := f.observedIncident(ctx)
		_, observeErr := observed.service.RecordObservedIncident(ctx, observed.params)
		s.Equal(errs.CodeInvalidInput, errs.CodeOf(observeErr))
	})
}

// observedLifecycleFixture records observed incidents through details services that run the real milestone
// lifecycle, with incident management off.
func (s *dbTestSuite) observedLifecycleFixture(ctx context.Context, tdb rez.Database) (*situationServiceFixture, *incidentsFixture) {
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	organizationID, organizationErr := tdb.Client(ctx).Organization.Query().OnlyID(ctx)
	s.Require().NoError(organizationErr)
	orgs, orgsErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	_, disableErr := orgs.SetPreferences(ctx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(false)
	})
	s.Require().NoError(disableErr)
	return f, incs
}

func (s *IncidentDetailsServiceSuite) TestObservedIncidentFollowsTheProvidersLatestObservation() {
	ctx, tdb := s.SetupTestDatabase()
	f, incs := s.observedLifecycleFixture(ctx, tdb)
	client := tdb.Client(ctx)
	observed := s.observedIncident(ctx, tdb, incs.details)
	id := observed.mustObserve(ctx, 0, nil)
	linked := f.create(ctx, map[string][]uuid.UUID{"Search": {f.alertEpisode(ctx, "search-errors", 5)}})
	s.Require().NoError(incs.details.LinkSituation(ctx, id, linked.ID))
	refreshed := rez.EventOnSituationUpdated{SituationID: linked.ID}
	load := func() *ent.Incident {
		return client.Incident.Query().
			Where(incident.ID(id)).
			WithMilestones().
			OnlyX(ctx)
	}
	retrospectives := func() ent.Retrospectives {
		return client.Retrospective.Query().Where(retrospective.IncidentID(id)).AllX(ctx)
	}

	f.situationUpdates = nil
	observed.mustObserve(ctx, 30, new(35))
	resolved := load()
	s.Equal(incident.ResponseStateResolved, resolved.ResponseState)
	s.True(resolved.ResolvedAt.Equal(observedClock(35)), "at the provider's resolution time")
	s.Contains(f.situationUpdates, refreshed, "resolving refreshes the linked situation")
	retros := retrospectives()
	s.Require().Len(retros, 1, "resolving starts the retrospective while incident management is off")
	s.Equal(retrospective.StateDraft, retros[0].State)
	s.Nil(retros[0].OwnerID, "an observed incident has no declarer to own it")
	resolution := resolved.Edges.Milestones[0]
	s.Equal("test", resolution.Source)
	s.Nil(resolution.UserID)

	s.Run("an unresolved observation at or before the resolution is stale", func() {
		observed.mustObserve(ctx, 33, nil)
		s.Equal(incident.ResponseStateResolved, load().ResponseState, "the provider has not reopened it")
		s.True(load().ProviderObservedAt.Equal(observedClock(30)), "a stale observation keeps the stored time")
	})

	f.situationUpdates = nil
	observed.mustObserve(ctx, 40, nil)
	reopened := load()
	s.Equal(incident.ResponseStateStarted, reopened.ResponseState)
	s.Nil(reopened.ResolvedAt)
	s.Contains(f.situationUpdates, refreshed, "reopening refreshes the linked situation")
	reopening := ent.IncidentMilestones(reopened.Edges.Milestones).GetLatest(im.KindImpact)
	s.Require().NotNil(reopening)
	s.True(reopening.Timestamp.Equal(observedClock(40)), "at the observation's time")

	s.Run("an older observation changes nothing", func() {
		observed.params.Title = "Search outage, earlier"
		observed.mustObserve(ctx, 35, new(35))
		unchanged := load()
		s.Equal("Search outage", unchanged.Title)
		s.Equal(incident.ResponseStateStarted, unchanged.ResponseState)
		s.True(unchanged.ProviderObservedAt.Equal(observedClock(40)))
		observed.params.Title = "Search outage"
	})

	s.Run("replaying the resolution after the reopening changes nothing", func() {
		observed.mustObserve(ctx, 50, new(35))
		replayed := load()
		s.Equal(incident.ResponseStateStarted, replayed.ResponseState)
		s.Len(replayed.Edges.Milestones, 2)
		s.True(replayed.ProviderObservedAt.Equal(observedClock(40)), "a stale resolution keeps the stored time")
	})

	s.Run("a newer unchanged observation advances the stored time only", func() {
		f.situationUpdates = nil
		observed.mustObserve(ctx, 55, nil)
		advanced := load()
		s.True(advanced.ProviderObservedAt.Equal(observedClock(55)))
		s.Len(advanced.Edges.Milestones, 2)
		s.Empty(f.situationUpdates)
	})

	observed.mustObserve(ctx, 70, new(65))
	again := load()
	s.Equal(incident.ResponseStateResolved, again.ResponseState)
	s.True(again.ResolvedAt.Equal(observedClock(65)))
	s.Len(retrospectives(), 1, "resolving again starts no second retrospective")

	s.Run("a resolved observation keeps the recorded resolution", func() {
		observed.mustObserve(ctx, 80, new(75))
		kept := load()
		s.True(kept.ResolvedAt.Equal(observedClock(65)))
		s.Len(kept.Edges.Milestones, 3)
	})
}

func (s *IncidentDetailsServiceSuite) TestAReplayWithinAMicrosecondCannotReopen() {
	ctx, tdb := s.SetupTestDatabase()
	_, incs := s.observedLifecycleFixture(ctx, tdb)
	observed := s.observedIncident(ctx, tdb, incs.details)
	// The provider's time has nanoseconds, which the database does not store.
	resolvedAt := observedClock(30).Add(700 * time.Nanosecond)
	resolved := observed.params
	resolved.ObservedAt = resolvedAt
	resolved.ResolvedAt = &resolvedAt
	id, resolveErr := incs.details.RecordObservedIncident(ctx, resolved)
	s.Require().NoError(resolveErr)

	replay := observed.params
	replay.ObservedAt = resolvedAt
	_, replayErr := incs.details.RecordObservedIncident(ctx, replay)
	s.Require().NoError(replayErr)
	inc := tdb.Client(ctx).Incident.Query().
		Where(incident.ID(id)).
		WithMilestones().
		OnlyX(ctx)
	s.Equal(incident.ResponseStateResolved, inc.ResponseState, "an observation at the stored time is stale")
	s.Len(inc.Edges.Milestones, 1)
}

func (s *IncidentDetailsServiceSuite) TestResolvedImportGetsOneRetrospectiveWhenResolvedAgain() {
	ctx, tdb := s.SetupTestDatabase()
	f, incs := s.observedLifecycleFixture(ctx, tdb)
	client := tdb.Client(ctx)
	declarerCtx, declarerID := f.declarer(ctx)
	observed := s.observedIncident(ctx, tdb, incs.details)

	id := observed.mustObserve(ctx, 20, new(10))
	s.False(client.Retrospective.Query().Where(retrospective.IncidentID(id)).ExistX(ctx))
	observed.mustObserve(ctx, 30, nil)
	observed.mustObserve(ctx, 40, new(35))
	retro := client.Retrospective.Query().Where(retrospective.IncidentID(id)).OnlyX(ctx)
	s.Equal(retrospective.StateDraft, retro.State)

	retros, retrosErr := NewRetrospectiveService(tdb, nil)
	s.Require().NoError(retrosErr)
	_, ownErr := retros.SetOwner(declarerCtx, retro.ID, declarerID)
	s.Require().NoError(ownErr)
	_, skipErr := retros.SkipReview(declarerCtx, retro.ID, "Handled in the provider")
	s.Require().NoError(skipErr)

	observed.mustObserve(ctx, 50, nil)
	observed.mustObserve(ctx, 60, new(55))
	kept := client.Retrospective.Query().Where(retrospective.IncidentID(id)).OnlyX(ctx)
	s.Equal(retro.ID, kept.ID)
	s.Equal(retrospective.StateClosed, kept.State, "a skipped retrospective stays skipped")
}

func (s *IncidentDetailsServiceSuite) TestListIncidentsFindsAReference() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentDetailsServiceFixture(ctx, tdb)
	f.createIncident(ctx, "Checkout outage", time.Now())
	target := f.createIncident(ctx, "Search outage", time.Now())
	f.createIncident(ctx, "Billing outage", time.Now())

	for _, search := range []string{target.Reference(), strings.ToLower(target.Reference()), strconv.Itoa(target.Number)} {
		found, listErr := f.service.ListIncidents(ctx, rez.ListIncidentsParams{Search: search})
		s.Require().NoError(listErr)
		s.Require().Len(found.Data, 1, search)
		s.Equal(target.ID, found.Data[0].ID, search)
	}
}

func (s *IncidentDetailsServiceSuite) TestListIncidentsUsesFilteredTotalsAndStablePages() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentDetailsServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	openedAt := time.Now().UTC()

	incidents := make([]*ent.Incident, 2)
	for i := range incidents {
		incidents[i] = f.createIncident(ctx, "Matching incident", openedAt)
	}
	highest := client.IncidentSeverity.Create().
		SetName("SEV-0").
		SetRank(0).
		SaveX(ctx)
	lower := client.IncidentSeverity.Create().
		SetName("SEV-2").
		SetRank(2).
		SaveX(ctx)
	incidents[0] = client.Incident.UpdateOneID(incidents[0].ID).
		SetSeverityID(highest.ID).
		SetUpdatedAt(openedAt.Add(2 * time.Hour)).
		SaveX(ctx)
	incidents[1] = client.Incident.UpdateOneID(incidents[1].ID).
		SetSeverityID(lower.ID).
		SetUpdatedAt(openedAt.Add(3 * time.Hour)).
		SaveX(ctx)
	unrelated := f.createIncident(ctx, "Unrelated incident", openedAt)

	params := rez.ListIncidentsParams{Search: "matching", PageSize: 1}
	firstPage, firstErr := f.service.ListIncidents(ctx, params)
	s.Require().NoError(firstErr)
	s.Equal(2, firstPage.Total)
	s.Equal(1, firstPage.Page)
	s.Equal(1, firstPage.PageSize)
	s.Require().Len(firstPage.Data, 1)
	s.Equal(incidents[0].ID, firstPage.Data[0].ID)

	params.Page = 2
	secondPage, secondErr := f.service.ListIncidents(ctx, params)
	s.Require().NoError(secondErr)
	s.Equal(2, secondPage.Total)
	s.Require().Len(secondPage.Data, 1)
	s.NotEqual(firstPage.Data[0].ID, secondPage.Data[0].ID)

	repeatedFirstPage, repeatedErr := f.service.ListIncidents(ctx, rez.ListIncidentsParams{
		Search: "matching", PageSize: 1,
	})
	s.Require().NoError(repeatedErr)
	s.Equal(firstPage.Data[0].ID, repeatedFirstPage.Data[0].ID)

	// Within the same severity, latest update wins before the page is sliced.
	updateSecond := client.Incident.UpdateOneID(incidents[1].ID).
		SetSeverityID(highest.ID).
		SetUpdatedAt(openedAt.Add(3 * time.Hour))
	s.Require().NoError(updateSecond.Exec(ctx))
	latest, latestErr := f.service.ListIncidents(ctx, rez.ListIncidentsParams{Search: "matching", PageSize: 1})
	s.Require().NoError(latestErr)
	s.Require().Len(latest.Data, 1)
	s.Equal(incidents[1].ID, latest.Data[0].ID)

	updateFirst := client.Incident.UpdateOneID(incidents[0].ID).
		SetUpdatedAt(openedAt.Add(3 * time.Hour))
	s.Require().NoError(updateFirst.Exec(ctx))
	tied, tiedErr := f.service.ListIncidents(ctx, rez.ListIncidentsParams{Search: "matching", PageSize: 1})
	s.Require().NoError(tiedErr)
	s.Require().Len(tied.Data, 1)
	expected := incidents[0].ID
	if incidents[1].ID.String() < expected.String() {
		expected = incidents[1].ID
	}
	s.Equal(expected, tied.Data[0].ID)

	resolve := client.Incident.UpdateOneID(unrelated.ID).
		SetResponseState(incident.ResponseStateResolved).
		SetResolvedAt(openedAt)
	s.Require().NoError(resolve.Exec(ctx))
	resolved, resolvedErr := f.service.ListIncidents(ctx, rez.ListIncidentsParams{Resolved: new(true)})
	s.Require().NoError(resolvedErr)
	s.Require().Len(resolved.Data, 1)
	s.Equal(unrelated.ID, resolved.Data[0].ID)
	unresolved, unresolvedErr := f.service.ListIncidents(ctx, rez.ListIncidentsParams{Resolved: new(false)})
	s.Require().NoError(unresolvedErr)
	s.Equal(2, unresolved.Total)
}

func (s *IncidentDetailsServiceSuite) TestDoListQueryUsesSameArchiveContextForTotalAndPage() {
	ctx, tdb := s.SetupTestDatabase()
	client := tdb.Client(ctx)

	active := client.IncidentSeverity.Create().
		SetName("Active").
		SetRank(1).
		SaveX(ctx)
	archived := client.IncidentSeverity.Create().
		SetName("Archived").
		SetRank(2).
		SaveX(ctx)
	client.IncidentSeverity.DeleteOneID(archived.ID).ExecX(ctx)

	activeOnly, activeErr := ent.DoListQuery[ent.IncidentSeverity, *ent.IncidentSeverityQuery](
		ctx,
		client.IncidentSeverity.Query().Order(incidentseverity.ByID()),
		ent.ListParams{},
	)
	s.Require().NoError(activeErr)
	s.Equal(1, activeOnly.Total)
	s.Require().Len(activeOnly.Data, 1)
	s.Equal(active.ID, activeOnly.Data[0].ID)

	withArchived, archivedErr := ent.DoListQuery[ent.IncidentSeverity, *ent.IncidentSeverityQuery](
		ctx,
		client.IncidentSeverity.Query().Order(incidentseverity.ByID()),
		ent.ListParams{IncludeArchived: true},
	)
	s.Require().NoError(archivedErr)
	s.Equal(2, withArchived.Total)
	s.Require().Len(withArchived.Data, 2)
}

func (s *IncidentDetailsServiceSuite) TestAnObservedIncidentWithoutSituationsStaysUsable() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents := incs.details
	observedID := s.observedIncident(ctx, tdb, incidents).mustObserve(ctx, 1, nil)

	linked := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5)}})
	s.Require().NoError(incidents.LinkSituation(ctx, observedID, linked.ID))
	s.Require().NoError(incidents.UnlinkSituation(ctx, observedID, linked.ID), "an observed incident may have no situation")

	title := "Imported checkout outage"
	_, updateErr := incidents.UpdateIncident(ctx, observedID, rez.UpdateIncidentParams{Title: &title})
	s.ErrorIs(updateErr, errExternalIncident, "its details come from the external tool")
	declarerCtx, _ := f.declarer(ctx)
	resolution := rez.AddIncidentMilestoneParams{IncidentID: observedID, Kind: im.KindResolution, Source: "web"}
	_, resolveErr := incs.management.AddMilestone(declarerCtx, resolution)
	s.ErrorIs(resolveErr, errExternalIncident, "its response comes from the external tool")

	observed, getErr := incidents.GetIncident(ctx, incident.ID(observedID))
	s.Require().NoError(getErr)
	s.Equal("Search outage", observed.Title)
	s.Equal(incident.ResponseStateStarted, observed.ResponseState)
	s.Empty(observed.Edges.Situations)
}

func (s *IncidentDetailsServiceSuite) TestIncidentActionsAreListedOnceWithTheirSituations() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents, management := incs.details, incs.management
	declarerCtx, _ := f.declarer(ctx)
	target := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5)}})
	source := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-latency", 6)}})
	declared := incs.declare(ctx, target.ID, source.ID)

	reference := "slack:message:C1:1700000000.000100"
	params := rez.RecordIncidentActionParams{
		Reference:  &reference,
		Kind:       sae.ActionKindConfig,
		Title:      "Paused the checkout rollout",
		OccurredAt: situationTestStart.Add(20 * time.Minute),
	}
	recorded, recordErr := management.RecordIncidentAction(declarerCtx, declared.ID, params)
	s.Require().NoError(recordErr)
	s.Equal(declared.SystemAnalysisID, recorded.AnalysisID, "it is recorded in the incident's analysis")
	retried, retryErr := management.RecordIncidentAction(declarerCtx, declared.ID, params)
	s.Require().NoError(retryErr)
	s.Equal(recorded.ID, retried.ID, "a retry with the same reference records it once")
	_, systemErr := management.RecordIncidentAction(ctx, declared.ID, params)
	s.ErrorIs(systemErr, errs.ErrForbidden, "only a person records an action")

	onSource := rez.RecordSituationActionParams{
		Kind:       sae.ActionKindManual,
		Title:      "Restarted checkout",
		OccurredAt: situationTestStart.Add(10 * time.Minute),
	}
	f.incidentUpdates = nil
	situationAction, situationErr := f.situations.RecordSituationAction(declarerCtx, source.ID, onSource)
	s.Require().NoError(situationErr)
	s.Equal([]uuid.UUID{declared.ID}, f.incidentUpdates, "the incident's brief lists the new action")
	// The merged source's action is also the target's, and it is listed once.
	_, mergeErr := f.situations.MergeSituations(declarerCtx, rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID})
	s.Require().NoError(mergeErr)

	listed, listErr := incidents.ListIncidentActions(ctx, declared.ID)
	s.Require().NoError(listErr)
	ids := make([]uuid.UUID, len(listed))
	for index, action := range listed {
		ids[index] = action.ID
	}
	s.Equal([]uuid.UUID{situationAction.ID, recorded.ID}, ids, "each action once, by when it was taken")
}

func (s *IncidentDetailsServiceSuite) TestAChangeIsLinkedToAnIncidentOnce() {
	ctx, tdb := s.SetupTestDatabase()
	o := s.newOutcomeVerificationServiceFixture(ctx, tdb)
	incs := o.situation.newIncidentsFixture(ctx)
	incidents := incs.details
	rollback := o.rollBack(ctx)
	declared := incs.declare(ctx, o.observed.ID)

	fix, setErr := incidents.SetIncidentChange(o.responder(ctx), declared.ID, rez.SetIncidentChangeParams{ChangePointID: &rollback.ID, Role: ic.RoleFix})
	s.Require().NoError(setErr)
	relinked, relinkErr := incidents.SetIncidentChange(o.responder(ctx), declared.ID, rez.SetIncidentChangeParams{ChangePointID: &rollback.ID, Role: ic.RoleContributing})
	s.Require().NoError(relinkErr)
	s.Equal(fix.ID, relinked.ID, "a change is linked to an incident once")
	s.Equal(ic.RoleContributing, relinked.Role)

	s.Require().NoError(incidents.RemoveIncidentChange(o.responder(ctx), declared.ID, fix.ID))
	listed, listErr := incidents.ListIncidentChanges(ctx, declared.ID)
	s.Require().NoError(listErr)
	s.Empty(listed)
}
