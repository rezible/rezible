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
	"github.com/rezible/rezible/ent/incidentseverity"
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
	svc, svcErr := NewIncidentDetailsService(tdb, mocks.NewMockMessageQueue(s.T()), mocks.NewMockSituationService(s.T()))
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
	record := func(ref rez.ProviderResourceRef, title string) uuid.UUID {
		params := rez.RecordObservedIncidentParams{
			ProviderResourceRef: ref,
			Title:               title,
			SeverityID:          severityID,
			TypeID:              typeID,
			OpenedAt:            time.Now(),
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
	client := tdb.Client(ctx)
	createObserved := client.Incident.Create().
		SetNumber(1).
		SetTitle("Imported outage").
		SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(ctx)).
		SetOpenedAt(f.clock.Now())
	observed := createObserved.SaveX(ctx)

	title := "Imported checkout outage"
	_, updateErr := incidents.UpdateIncident(ctx, observed.ID, rez.UpdateIncidentParams{Title: &title})
	s.Require().NoError(updateErr)
	incs.resolve(ctx, observed.ID)
	resolved, getErr := incidents.GetIncident(ctx, incident.ID(observed.ID))
	s.Require().NoError(getErr)
	s.Equal(incident.ResponseStateResolved, resolved.ResponseState)
	s.Empty(resolved.Edges.Situations)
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
