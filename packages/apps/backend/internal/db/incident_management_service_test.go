package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	ifo "github.com/rezible/rezible/ent/incidentfieldoption"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	"github.com/rezible/rezible/ent/retrospective"
	sit "github.com/rezible/rezible/ent/situation"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type IncidentManagementServiceSuite struct {
	dbTestSuite
}

func TestIncidentManagementServiceSuite(t *testing.T) {
	suite.Run(t, &IncidentManagementServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// incidentManagementServiceFixture holds the database and the incident management service the
// IncidentManagementServiceSuite tests use.
type incidentManagementServiceFixture struct {
	s       *IncidentManagementServiceSuite
	tdb     rez.Database
	service *IncidentManagementService
}

func (s *IncidentManagementServiceSuite) newIncidentManagementServiceFixture(ctx context.Context, tdb rez.Database) *incidentManagementServiceFixture {
	msgs := mocks.NewMockMessageQueue(s.T())
	msgs.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	situations := mocks.NewMockSituationService(s.T())
	situations.EXPECT().SyncIncidentLinks(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	situations.EXPECT().
		ReportSituation(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, rez.ReportSituationParams) (*ent.Situation, error) {
			return &ent.Situation{ID: uuid.New()}, nil
		}).
		Maybe()
	situations.EXPECT().CloseDeclaredSituation(mock.Anything, mock.Anything).Return(nil).Maybe()
	retrospectives, retrospectivesErr := NewRetrospectiveService(tdb, nil)
	s.Require().NoError(retrospectivesErr)
	details, detailsErr := NewIncidentDetailsService(tdb, msgs, situations, retrospectives)
	s.Require().NoError(detailsErr)
	orgs, orgsErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	analyses, analysesErr := NewSystemAnalysisService(tdb)
	s.Require().NoError(analysesErr)
	svc, svcErr := NewIncidentManagementService(tdb, msgs, orgs, situations, retrospectives, details, analyses)
	s.Require().NoError(svcErr)
	return &incidentManagementServiceFixture{s: s, tdb: tdb, service: svc}
}

func (f *incidentManagementServiceFixture) enable(ctx context.Context) {
	organizationID, organizationErr := f.tdb.Client(ctx).Organization.Query().OnlyID(ctx)
	f.s.Require().NoError(organizationErr)
	orgs, orgsErr := NewOrganizationService(f.tdb, nil)
	f.s.Require().NoError(orgsErr)
	_, enableErr := orgs.SetPreferences(ctx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(true)
	})
	f.s.Require().NoError(enableErr)
}

func (f *incidentManagementServiceFixture) declare(ctx context.Context) *ent.Incident {
	declarerID, declarerErr := f.tdb.Client(ctx).User.Query().FirstID(ctx)
	f.s.Require().NoError(declarerErr)
	declared, declareErr := f.service.Declare(ctx, rez.DeclareIncidentParams{Title: "Checkout outage", DeclaredByID: declarerID})
	f.s.Require().NoError(declareErr)
	return declared
}

func (s *IncidentManagementServiceSuite) TestDeclareNeedsIncidentManagement() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentManagementServiceFixture(ctx, tdb)
	declarerID, declarerErr := tdb.Client(ctx).User.Query().FirstID(ctx)
	s.Require().NoError(declarerErr)

	_, declareErr := f.service.Declare(ctx, rez.DeclareIncidentParams{Title: "Checkout outage", DeclaredByID: declarerID})
	s.Equal(errs.CodeConflict, errs.CodeOf(declareErr))
	s.Equal("Incident management is off for this organization.", errs.PublicMessage(declareErr))
	s.Zero(tdb.Client(ctx).Incident.Query().CountX(ctx))
}

func (s *IncidentManagementServiceSuite) TestDeclareRecordsDetailsAndDeclarer() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentManagementServiceFixture(ctx, tdb)
	f.enable(ctx)
	client := tdb.Client(ctx)

	createTag := client.IncidentTag.Create().
		SetKey("service").
		SetValue("api")
	tag, tagErr := createTag.Save(ctx)
	s.Require().NoError(tagErr)
	field, fieldErr := client.IncidentField.Create().SetName("Environment").Save(ctx)
	s.Require().NoError(fieldErr)
	createOption := client.IncidentFieldOption.Create().
		SetIncidentFieldID(field.ID).
		SetType(ifo.TypeCustom).
		SetValue("production")
	option, optionErr := createOption.Save(ctx)
	s.Require().NoError(optionErr)
	declarerID, declarerErr := client.User.Query().FirstID(ctx)
	s.Require().NoError(declarerErr)

	params := rez.DeclareIncidentParams{
		Title:          "API outage",
		Summary:        "Customer requests are failing",
		TagIDs:         []uuid.UUID{tag.ID},
		FieldOptionIDs: []uuid.UUID{option.ID},
		DeclaredByID:   declarerID,
	}
	declared, declareErr := f.service.Declare(ctx, params)
	s.Require().NoError(declareErr)

	s.Equal("API outage", declared.Title)
	s.Nil(declared.SeverityID, "severity is optional")
	s.Nil(declared.TypeID, "type is optional")
	s.Require().NotNil(declared.DeclaredByID)
	s.Equal(declarerID, *declared.DeclaredByID)
	s.Require().Len(declared.Edges.TagAssignments, 1)
	s.Equal(tag.ID, declared.Edges.TagAssignments[0].ID)
	s.Require().Len(declared.Edges.FieldSelections, 1)
	s.Equal(option.ID, declared.Edges.FieldSelections[0].ID)
	s.Equal(incident.ResponseStateStarted, declared.ResponseState)
}

func (s *IncidentManagementServiceSuite) TestDeclaredAndObservedIncidentsShareOneSequence() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentManagementServiceFixture(ctx, tdb)
	f.enable(ctx)
	client := tdb.Client(ctx)

	s.Equal("INC-1", f.declare(ctx).Reference())
	s.Equal("INC-2", f.declare(ctx).Reference())

	params := rez.RecordObservedIncidentParams{
		ProviderResourceRef: rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "incidents", ResourceRef: "incident-1"},
		Title:               "Search outage",
		SeverityID:          client.IncidentSeverity.Create().SetName("SEV-1").SetRank(1).SaveX(ctx).ID,
		TypeID:              client.IncidentType.Create().SetName("Customer Impact").SaveX(ctx).ID,
		OpenedAt:            time.Now(),
		ObservedAt:          time.Now(),
	}
	observedID, recordErr := f.service.details.RecordObservedIncident(ctx, params)
	s.Require().NoError(recordErr)
	s.Equal("INC-3", client.Incident.GetX(ctx, observedID).Reference())
}

func (s *IncidentManagementServiceSuite) TestResponseState() {
	lifecycle := &incidentMilestoneLifecycle{}
	at := func(minutes int) time.Time {
		return time.Date(2026, 10, 23, 9, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute)
	}
	milestone := func(id string, kind im.Kind, minutes int) *ent.IncidentMilestone {
		return &ent.IncidentMilestone{ID: uuid.MustParse(id), Kind: kind, Timestamp: at(minutes)}
	}
	const (
		lowID  = "00000000-0000-0000-0000-000000000001"
		highID = "00000000-0000-0000-0000-000000000002"
	)
	for _, tc := range []struct {
		name       string
		milestones ent.IncidentMilestones
		want       incident.ResponseState
	}{
		{"none", nil, incident.ResponseStateStarted},
		{"only detection", ent.IncidentMilestones{milestone(lowID, im.KindDetection, 0)}, incident.ResponseStateStarted},
		{"impact", ent.IncidentMilestones{milestone(lowID, im.KindImpact, 0)}, incident.ResponseStateStarted},
		{"mitigation", ent.IncidentMilestones{
			milestone(lowID, im.KindImpact, 0),
			milestone(highID, im.KindMitigation, 10),
		}, incident.ResponseStateMitigated},
		{"an impact after a mitigation", ent.IncidentMilestones{
			milestone(highID, im.KindImpact, 20),
			milestone(lowID, im.KindMitigation, 10),
		}, incident.ResponseStateStarted},
		{"an impact and a mitigation at the same time, by id", ent.IncidentMilestones{
			milestone(highID, im.KindMitigation, 10),
			milestone(lowID, im.KindImpact, 10),
		}, incident.ResponseStateMitigated},
		{"a resolution", ent.IncidentMilestones{
			milestone(lowID, im.KindMitigation, 10),
			milestone(highID, im.KindResolution, 20),
		}, incident.ResponseStateResolved},
		{"an impact at the resolution's time", ent.IncidentMilestones{
			milestone(highID, im.KindImpact, 20),
			milestone(lowID, im.KindResolution, 20),
		}, incident.ResponseStateResolved},
		{"an impact after a resolution reopens", ent.IncidentMilestones{
			milestone(lowID, im.KindResolution, 20),
			milestone(highID, im.KindImpact, 30),
		}, incident.ResponseStateStarted},
	} {
		s.Run(tc.name, func() {
			state, _ := lifecycle.responseState(tc.milestones)
			s.Equal(tc.want, state)
		})
	}
}

func (s *IncidentManagementServiceSuite) TestImpactAfterMitigationStoresStarted() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentManagementServiceFixture(ctx, tdb)
	f.enable(ctx)
	declared := f.declare(ctx)
	add := func(kind im.Kind, minutes int) {
		params := rez.AddIncidentMilestoneParams{IncidentID: declared.ID, Kind: kind, Timestamp: declared.OpenedAt.Add(time.Duration(minutes) * time.Minute), Source: "web"}
		_, addErr := f.service.AddMilestone(ctx, params)
		s.Require().NoError(addErr)
	}

	add(im.KindMitigation, 10)
	s.Equal(incident.ResponseStateMitigated, tdb.Client(ctx).Incident.GetX(ctx, declared.ID).ResponseState)
	add(im.KindImpact, 20)
	s.Equal(incident.ResponseStateStarted, tdb.Client(ctx).Incident.GetX(ctx, declared.ID).ResponseState)
}

func (s *IncidentManagementServiceSuite) TestOnlyAnImpactAfterTheResolutionReopens() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentManagementServiceFixture(ctx, tdb)
	f.enable(ctx)
	declared := f.declare(ctx)
	openedAt := declared.OpenedAt

	add := func(kind im.Kind, at time.Time) (*ent.IncidentMilestone, error) {
		return f.service.AddMilestone(ctx, rez.AddIncidentMilestoneParams{IncidentID: declared.ID, Kind: kind, Timestamp: at, Source: "web"})
	}
	_, impactErr := add(im.KindImpact, openedAt)
	s.Require().NoError(impactErr)
	_, mitigationErr := add(im.KindMitigation, openedAt.Add(10*time.Minute))
	s.Require().NoError(mitigationErr)
	resolution, resolveErr := add(im.KindResolution, openedAt.Add(20*time.Minute))
	s.Require().NoError(resolveErr)
	_, sameTimeErr := add(im.KindImpact, openedAt.Add(20*time.Minute))
	s.Require().NoError(sameTimeErr, "an impact at the resolution's time keeps it resolved")

	_, secondResolutionErr := add(im.KindResolution, openedAt.Add(30*time.Minute))
	s.Equal("This incident is resolved. Its response can't change.", errs.PublicMessage(secondResolutionErr))
	_, laterMitigationErr := add(im.KindMitigation, openedAt.Add(30*time.Minute))
	s.Equal(errs.CodeConflict, errs.CodeOf(laterMitigationErr), "a mitigation does not reopen")
	later := openedAt.Add(40 * time.Minute)
	_, moveErr := f.service.UpdateMilestone(ctx, resolution.ID, rez.UpdateIncidentMilestoneParams{Timestamp: &later})
	s.Equal("A recorded resolution can't be moved.", errs.PublicMessage(moveErr))
	resolved := tdb.Client(ctx).Incident.GetX(ctx, declared.ID)
	s.Equal(incident.ResponseStateResolved, resolved.ResponseState)
	s.True(resolved.ResolvedAt.Equal(openedAt.Add(20*time.Minute)), "the resolution's time")

	_, reopenErr := add(im.KindImpact, openedAt.Add(30*time.Minute))
	s.Require().NoError(reopenErr)
	reopened := tdb.Client(ctx).Incident.GetX(ctx, declared.ID)
	s.Equal(incident.ResponseStateStarted, reopened.ResponseState)
	s.Nil(reopened.ResolvedAt)
	_, earlyResolutionErr := add(im.KindResolution, openedAt.Add(25*time.Minute))
	s.Equal("The resolution can't be before an impact or mitigation.", errs.PublicMessage(earlyResolutionErr))
	_, resolveAgainErr := add(im.KindResolution, openedAt.Add(50*time.Minute))
	s.Require().NoError(resolveAgainErr)

	again, getErr := f.service.details.GetIncident(ctx, incident.ID(declared.ID))
	s.Require().NoError(getErr)
	s.Len(again.Edges.Milestones, 6, "reopening keeps every milestone")
	s.Equal(incident.ResponseStateResolved, again.ResponseState)
	s.True(again.ResolvedAt.Equal(openedAt.Add(50*time.Minute)), "the newest resolution's time")
	s.NotNil(again.Edges.Retrospective)
}

func (s *IncidentManagementServiceSuite) TestRoleLimit() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newIncidentManagementServiceFixture(ctx, tdb)
	f.enable(ctx)
	client := tdb.Client(ctx)
	declared := f.declare(ctx)

	createCommander := client.IncidentRole.Create().
		SetName("Commander").
		SetMaxAssignees(1)
	commander, commanderErr := createCommander.Save(ctx)
	s.Require().NoError(commanderErr)
	responder, responderErr := client.IncidentRole.Create().SetName("Responder").Save(ctx)
	s.Require().NoError(responderErr)
	first, firstErr := client.User.Query().FirstID(ctx)
	s.Require().NoError(firstErr)
	createSecond := client.User.Create().
		SetEmail("second+" + uuid.NewString() + "@example.com").
		SetName("Second Responder")
	second, secondErr := createSecond.Save(ctx)
	s.Require().NoError(secondErr)

	assigned, assignErr := f.service.SetRoleAssignment(ctx, declared.ID, commander.ID, first)
	s.Require().NoError(assignErr)
	again, againErr := f.service.SetRoleAssignment(ctx, declared.ID, commander.ID, first)
	s.Require().NoError(againErr)
	s.Equal(assigned.ID, again.ID, "assigning a held role changes nothing")
	_, responderAssignErr := f.service.SetRoleAssignment(ctx, declared.ID, responder.ID, first)
	s.Require().NoError(responderAssignErr, "a person can hold several roles")

	_, limitErr := f.service.SetRoleAssignment(ctx, declared.ID, commander.ID, second.ID)
	s.Equal(errs.CodeConflict, errs.CodeOf(limitErr))
	s.Equal("Commander can be held by 1 person in an incident.", errs.PublicMessage(limitErr))
}

// declaredSituation is the situation reported for the incident when it was declared.
func (f *situationServiceFixture) declaredSituation(ctx context.Context, incidentID uuid.UUID) *ent.Situation {
	declared, queryErr := f.tdb.Client(ctx).Situation.Query().
		Where(sit.DeclaredIncidentID(incidentID)).
		WithObservations().
		Only(ctx)
	f.s.Require().NoError(queryErr)
	return declared
}

func (s *IncidentManagementServiceSuite) TestDeclaringWithoutASituationReportsOne() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents, management := incs.details, incs.management
	declarerCtx, declarerID := f.declarer(ctx)
	stagingID := f.stagingEnvironment(ctx)
	checkoutID := f.knownEntity(ctx, f.serviceRef("checkout"))

	params := rez.DeclareIncidentParams{
		Title:           "Checkout is down",
		Summary:         "Customers cannot pay",
		EnvironmentID:   &stagingID,
		ServiceEntityID: &checkoutID,
		DeclaredByID:    declarerID,
	}
	declared, declareErr := management.Declare(declarerCtx, params)
	s.Require().NoError(declareErr)
	s.Require().Len(declared.Edges.Situations, 1, "the declaration links the situation reported for it")
	reported := f.declaredSituation(ctx, declared.ID)
	s.Equal(reported.ID, declared.Edges.Situations[0].ID)
	s.Equal("Checkout is down", reported.Title)
	s.Equal(stagingID, reported.EnvironmentID)
	s.NotNil(reported.RaisedAt)
	s.NotNil(reported.InvestigationID, "its investigation starts")
	s.Require().Len(reported.Edges.Observations, 1)
	s.NotNil(reported.Edges.Observations[0].HumanReportID, "it observes the declarer's report")
	s.True(f.entities(ctx, reported)[checkoutID], "the report is about its service")

	unlinkErr := incidents.UnlinkSituation(ctx, declared.ID, reported.ID)
	s.Equal(errs.CodeConflict, errs.CodeOf(unlinkErr), "a declared incident keeps its only situation")

	s.Run("a declaration linking a situation reports none", func() {
		episode := f.alertEpisode(ctx, "checkout-errors", 5)
		linked := incs.declare(ctx, f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}}).ID)
		count, countErr := tdb.Client(ctx).Situation.Query().Where(sit.DeclaredIncidentID(linked.ID)).Count(ctx)
		s.Require().NoError(countErr)
		s.Zero(count)
	})

	s.Run("an invalid environment declares nothing", func() {
		before := tdb.Client(ctx).Incident.Query().CountX(ctx)
		missing := uuid.New()
		invalid := params
		invalid.EnvironmentID = &missing
		_, invalidErr := management.Declare(declarerCtx, invalid)
		s.Error(invalidErr)
		s.Equal(before, tdb.Client(ctx).Incident.Query().CountX(ctx))
	})
}

func (s *IncidentManagementServiceSuite) TestResolvingClosesTheDeclaredSituationOnlyWhileItHoldsJustTheReport() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	declarerCtx, _ := f.declarer(ctx)

	s.Run("a situation holding only the report closes", func() {
		declared := incs.declare(ctx)
		incs.resolve(ctx, declared.ID)
		closed := f.declaredSituation(ctx, declared.ID)
		s.Require().NotNil(closed.ClosedAt)
		s.Equal(sit.CloseReasonClosed, *closed.CloseReason)
	})

	s.Run("a situation another was merged into stays open", func() {
		declared := incs.declare(ctx)
		reported := f.declaredSituation(ctx, declared.ID)
		alerting := f.create(ctx, map[string][]uuid.UUID{"Payments": {f.alertEpisode(ctx, "payment-errors", 5)}})
		_, mergeErr := f.situations.MergeSituations(declarerCtx, rez.MergeSituationsParams{SourceID: alerting.ID, TargetID: reported.ID})
		s.Require().NoError(mergeErr)

		incs.resolve(ctx, declared.ID)
		s.Nil(f.declaredSituation(ctx, declared.ID).ClosedAt, "its alert may still need attention")
	})

	s.Run("merging the declared situation away moves the incident's link", func() {
		declared := incs.declare(ctx)
		reported := f.declaredSituation(ctx, declared.ID)
		target := f.create(ctx, map[string][]uuid.UUID{"Search": {f.alertEpisode(ctx, "search-errors", 5)}})
		_, mergeErr := f.situations.MergeSituations(declarerCtx, rez.MergeSituationsParams{SourceID: reported.ID, TargetID: target.ID})
		s.Require().NoError(mergeErr)

		linked, linkedErr := tdb.Client(ctx).Situation.Query().
			Where(sit.HasIncidentsWith(incident.ID(declared.ID))).
			IDs(ctx)
		s.Require().NoError(linkedErr)
		s.Equal([]uuid.UUID{target.ID}, linked)
		incs.resolve(ctx, declared.ID)
		merged, getErr := f.situations.GetSituation(ctx, sit.ID(target.ID))
		s.Require().NoError(getErr)
		s.Nil(merged.ClosedAt, "resolving closes no situation it was not declared with")
	})
}

func (s *IncidentManagementServiceSuite) TestReopeningAllowsActionsWhileTheReviewStaysClosed() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	management := incs.management
	declarerCtx, _ := f.declarer(ctx)
	client := tdb.Client(ctx)
	declared := incs.declare(ctx)
	refreshed := rez.EventOnSituationUpdated{SituationID: f.declaredSituation(ctx, declared.ID).ID}
	f.situationUpdates = nil
	incs.resolve(ctx, declared.ID)
	s.Contains(f.situationUpdates, refreshed, "resolving refreshes the declared situation")
	retros, retrosErr := NewRetrospectiveService(tdb, nil)
	s.Require().NoError(retrosErr)
	retro := client.Retrospective.Query().Where(retrospective.IncidentID(declared.ID)).OnlyX(ctx)
	_, skipErr := retros.SkipReview(declarerCtx, retro.ID, "A minor blip")
	s.Require().NoError(skipErr)
	// The review closed before its grace period, as if long ago.
	closedAt := client.Retrospective.GetX(ctx, retro.ID).ClosedAt.Add(-2 * ClosedReviewGracePeriod)
	s.Require().NoError(client.Retrospective.UpdateOneID(retro.ID).SetClosedAt(closedAt).Exec(ctx))

	record := func() (*ent.SystemAnalysisEntry, error) {
		params := rez.RecordIncidentActionParams{Kind: sae.ActionKindManual, Title: "Restarted checkout", OccurredAt: time.Now()}
		return management.RecordIncidentAction(declarerCtx, declared.ID, params)
	}
	_, frozenErr := record()
	s.Equal(errs.CodeConflict, errs.CodeOf(frozenErr), "a resolved incident's closed review freezes its analysis")

	reopen := rez.AddIncidentMilestoneParams{IncidentID: declared.ID, Kind: im.KindImpact, Source: "web"}
	f.situationUpdates = nil
	_, reopenErr := management.AddMilestone(declarerCtx, reopen)
	s.Require().NoError(reopenErr)
	s.Contains(f.situationUpdates, refreshed, "reopening refreshes the closed declared situation")
	reopened := client.Incident.GetX(ctx, declared.ID)
	s.Equal(incident.ResponseStateStarted, reopened.ResponseState)
	s.Nil(reopened.ResolvedAt)
	recorded, recordErr := record()
	s.Require().NoError(recordErr, "the reopened response records actions")
	s.Equal(declared.SystemAnalysisID, recorded.AnalysisID, "in the incident's analysis")

	f.situationUpdates = nil
	incs.resolve(ctx, declared.ID)
	s.Contains(f.situationUpdates, refreshed, "resolving again refreshes the declared situation")
	reviews := client.Retrospective.Query().Where(retrospective.IncidentID(declared.ID)).AllX(ctx)
	s.Require().Len(reviews, 1, "resolving again starts no second review")
	s.Equal(retrospective.StateClosed, reviews[0].State)
	s.Equal(incident.ResponseStateResolved, client.Incident.GetX(ctx, declared.ID).ResponseState)
	s.Len(client.IncidentMilestone.Query().Where(im.IncidentID(declared.ID)).AllX(ctx), 3, "every milestone is kept")
}

func (s *IncidentManagementServiceSuite) TestExternalIncidentsRejectIncidentManagementWrites() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	management, details := incs.management, incs.details
	declarerCtx, declarerID := f.declarer(ctx)
	client := tdb.Client(ctx)
	observed := s.observedIncident(ctx, tdb, details)
	resolvedMinute := 2
	observedID := observed.mustObserve(ctx, 1, &resolvedMinute)
	resolution := client.IncidentMilestone.Query().Where(im.IncidentID(observedID)).OnlyX(ctx)
	role := client.IncidentRole.Create().SetName("Commander").SaveX(ctx)
	createAssignment := client.IncidentRoleAssignment.Create().
		SetIncidentID(observedID).
		SetRoleID(role.ID).
		SetUserID(declarerID)
	assignment := createAssignment.SaveX(ctx)

	title := "Search outage, all regions"
	_, updateErr := details.UpdateIncident(declarerCtx, observedID, rez.UpdateIncidentParams{Title: &title})
	s.ErrorIs(updateErr, errExternalIncident, "editing details")
	s.ErrorIs(details.ArchiveIncident(declarerCtx, observedID), errExternalIncident, "archiving")
	reopen := rez.AddIncidentMilestoneParams{IncidentID: observedID, Kind: im.KindImpact, Source: "web"}
	_, addErr := management.AddMilestone(declarerCtx, reopen)
	s.ErrorIs(addErr, errExternalIncident, "adding a milestone")
	description := "Corrected"
	_, editErr := management.UpdateMilestone(declarerCtx, resolution.ID, rez.UpdateIncidentMilestoneParams{Description: &description})
	s.ErrorIs(editErr, errExternalIncident, "editing a milestone")
	_, assignErr := management.SetRoleAssignment(declarerCtx, observedID, role.ID, declarerID)
	s.ErrorIs(assignErr, errExternalIncident, "assigning a role")
	s.ErrorIs(management.RemoveRoleAssignment(declarerCtx, assignment.ID), errExternalIncident, "removing a role")

	action := rez.RecordIncidentActionParams{Kind: sae.ActionKindManual, Title: "Restarted search", OccurredAt: time.Now()}
	_, recordErr := management.RecordIncidentAction(declarerCtx, observedID, action)
	s.Require().NoError(recordErr, "recording an action belongs to the investigation")
	s.NotEqual(title, client.Incident.GetX(ctx, observedID).Title)
	s.Len(client.IncidentMilestone.Query().Where(im.IncidentID(observedID)).AllX(ctx), 1, "only the observed resolution")
}

func (s *IncidentManagementServiceSuite) TestTurnedOffIncidentManagementLetsManagedIncidentsWindDown() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	management, details := incs.management, incs.details
	declarerCtx, declarerID := f.declarer(ctx)
	client := tdb.Client(ctx)
	declared := incs.declare(ctx)
	role := client.IncidentRole.Create().SetName("Commander").SaveX(ctx)

	orgs, orgsErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	organizationID := client.Organization.Query().OnlyIDX(ctx)
	_, turnOffErr := orgs.SetPreferences(ctx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(false)
	})
	s.Require().NoError(turnOffErr, "turning it off leaves the open incident")

	_, declareErr := management.Declare(declarerCtx, rez.DeclareIncidentParams{Title: "Payments outage", DeclaredByID: declarerID})
	s.ErrorIs(declareErr, errIncidentManagementOff, "declaring")

	title := "Checkout outage, all regions"
	update := func() error {
		_, updateErr := details.UpdateIncident(declarerCtx, declared.ID, rez.UpdateIncidentParams{Title: &title})
		return updateErr
	}
	reassign := func() error {
		assignment, assignErr := management.SetRoleAssignment(declarerCtx, declared.ID, role.ID, declarerID)
		if assignErr != nil {
			return assignErr
		}
		return management.RemoveRoleAssignment(declarerCtx, assignment.ID)
	}
	add := func(kind im.Kind, at time.Time) (*ent.IncidentMilestone, error) {
		params := rez.AddIncidentMilestoneParams{IncidentID: declared.ID, Kind: kind, Timestamp: at, Source: "web"}
		return management.AddMilestone(declarerCtx, params)
	}
	describe := func(milestone *ent.IncidentMilestone) error {
		description := "Corrected"
		_, editErr := management.UpdateMilestone(declarerCtx, milestone.ID, rez.UpdateIncidentMilestoneParams{Description: &description})
		return editErr
	}

	action := rez.RecordIncidentActionParams{Kind: sae.ActionKindManual, Title: "Restarted checkout", OccurredAt: time.Now()}
	_, recordErr := management.RecordIncidentAction(declarerCtx, declared.ID, action)
	s.Require().NoError(recordErr, "actions can be recorded")
	s.Require().NoError(update(), "the open incident's details can be edited")
	s.Require().NoError(reassign(), "the open incident's roles can be changed")
	mitigation, mitigateErr := add(im.KindMitigation, time.Now().Add(-time.Minute))
	s.Require().NoError(mitigateErr, "the open incident can be mitigated")
	s.Require().NoError(describe(mitigation), "the open incident's milestones can be edited")
	resolution, resolveErr := add(im.KindResolution, time.Now())
	s.Require().NoError(resolveErr, "the open incident can be resolved")

	s.Require().NoError(update(), "the resolved incident's details can be corrected")
	s.Require().NoError(reassign(), "the resolved incident's roles can be corrected")
	s.Require().NoError(describe(mitigation), "the resolved incident's milestones can be corrected")
	moved := time.Now().Add(time.Hour)
	_, moveErr := management.UpdateMilestone(declarerCtx, resolution.ID, rez.UpdateIncidentMilestoneParams{Timestamp: &moved})
	s.ErrorIs(moveErr, errResolutionMoved, "the resolution stays where it is")
	_, reopenErr := add(im.KindImpact, time.Now().Add(time.Minute))
	s.ErrorIs(reopenErr, errIncidentManagementOff, "reopening")
	s.Equal(incident.ResponseStateResolved, client.Incident.GetX(ctx, declared.ID).ResponseState)
}
