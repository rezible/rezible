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
	test.Suite
}

func TestIncidentManagementServiceSuite(t *testing.T) {
	suite.Run(t, &IncidentManagementServiceSuite{Suite: test.NewSuite()})
}

func (s *IncidentManagementServiceSuite) newService(tdb rez.Database) *IncidentManagementService {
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
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().Insert(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	retrospectives, retrospectivesErr := NewRetrospectiveService(tdb, nil)
	s.Require().NoError(retrospectivesErr)
	details, detailsErr := NewIncidentDetailsService(tdb, msgs, jobService, situations)
	s.Require().NoError(detailsErr)
	orgs, orgsErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	knowledge, knowledgeErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(knowledgeErr)
	analyses, analysesErr := NewSystemAnalysisService(tdb, knowledge)
	s.Require().NoError(analysesErr)
	svc, svcErr := NewIncidentManagementService(tdb, msgs, orgs, situations, retrospectives, details, analyses)
	s.Require().NoError(svcErr)
	return svc
}

func (s *IncidentManagementServiceSuite) enable(ctx context.Context, tdb rez.Database) {
	organizationID, organizationErr := tdb.Client(ctx).Organization.Query().OnlyID(ctx)
	s.Require().NoError(organizationErr)
	orgs, orgsErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	_, enableErr := orgs.SetPreferences(ctx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(true)
	})
	s.Require().NoError(enableErr)
}

func (s *IncidentManagementServiceSuite) declare(ctx context.Context, tdb rez.Database, svc *IncidentManagementService) *ent.Incident {
	declarerID, declarerErr := tdb.Client(ctx).User.Query().FirstID(ctx)
	s.Require().NoError(declarerErr)
	declared, declareErr := svc.Declare(ctx, rez.DeclareIncidentParams{Title: "Checkout outage", DeclaredByID: declarerID})
	s.Require().NoError(declareErr)
	return declared
}

func (s *IncidentManagementServiceSuite) TestDeclareNeedsIncidentManagement() {
	ctx, tdb := s.SetupTestDatabase()
	svc := s.newService(tdb)
	declarerID, declarerErr := tdb.Client(ctx).User.Query().FirstID(ctx)
	s.Require().NoError(declarerErr)

	_, declareErr := svc.Declare(ctx, rez.DeclareIncidentParams{Title: "Checkout outage", DeclaredByID: declarerID})
	s.Equal(errs.CodeConflict, errs.CodeOf(declareErr))
	s.Equal("Incident management is off for this organization.", errs.PublicMessage(declareErr))
	s.Zero(tdb.Client(ctx).Incident.Query().CountX(ctx))
}

func (s *IncidentManagementServiceSuite) TestDeclareRecordsDetailsAndDeclarer() {
	ctx, tdb := s.SetupTestDatabase()
	s.enable(ctx, tdb)
	svc := s.newService(tdb)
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
	declared, declareErr := svc.Declare(ctx, params)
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
	s.enable(ctx, tdb)
	svc := s.newService(tdb)
	client := tdb.Client(ctx)

	s.Equal("INC-1", s.declare(ctx, tdb, svc).Reference())
	s.Equal("INC-2", s.declare(ctx, tdb, svc).Reference())

	params := rez.RecordObservedIncidentParams{
		ProviderResourceRef: rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "incidents", ResourceRef: "incident-1"},
		Title:               "Search outage",
		SeverityID:          client.IncidentSeverity.Create().SetName("SEV-1").SetRank(1).SaveX(ctx).ID,
		TypeID:              client.IncidentType.Create().SetName("Customer Impact").SaveX(ctx).ID,
		OpenedAt:            time.Now(),
	}
	observedID, recordErr := svc.details.RecordObservedIncident(ctx, params)
	s.Require().NoError(recordErr)
	s.Equal("INC-3", client.Incident.GetX(ctx, observedID).Reference())
}

func (s *IncidentManagementServiceSuite) TestResponseState() {
	svc := &IncidentManagementService{}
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
			state, _ := svc.responseState(tc.milestones)
			s.Equal(tc.want, state)
		})
	}
}

func (s *IncidentManagementServiceSuite) TestImpactAfterMitigationStoresStarted() {
	ctx, tdb := s.SetupTestDatabase()
	s.enable(ctx, tdb)
	svc := s.newService(tdb)
	declared := s.declare(ctx, tdb, svc)
	add := func(kind im.Kind, minutes int) {
		params := rez.AddIncidentMilestoneParams{IncidentID: declared.ID, Kind: kind, Timestamp: declared.OpenedAt.Add(time.Duration(minutes) * time.Minute), Source: "web"}
		_, addErr := svc.AddMilestone(ctx, params)
		s.Require().NoError(addErr)
	}

	add(im.KindMitigation, 10)
	s.Equal(incident.ResponseStateMitigated, tdb.Client(ctx).Incident.GetX(ctx, declared.ID).ResponseState)
	add(im.KindImpact, 20)
	s.Equal(incident.ResponseStateStarted, tdb.Client(ctx).Incident.GetX(ctx, declared.ID).ResponseState)
}

func (s *IncidentManagementServiceSuite) TestOnlyAnImpactAfterTheResolutionReopens() {
	ctx, tdb := s.SetupTestDatabase()
	s.enable(ctx, tdb)
	svc := s.newService(tdb)
	declared := s.declare(ctx, tdb, svc)
	openedAt := declared.OpenedAt

	add := func(kind im.Kind, at time.Time) (*ent.IncidentMilestone, error) {
		return svc.AddMilestone(ctx, rez.AddIncidentMilestoneParams{IncidentID: declared.ID, Kind: kind, Timestamp: at, Source: "web"})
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
	_, moveErr := svc.UpdateMilestone(ctx, resolution.ID, rez.UpdateIncidentMilestoneParams{Timestamp: &later})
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

	again, getErr := svc.details.GetIncident(ctx, incident.ID(declared.ID))
	s.Require().NoError(getErr)
	s.Len(again.Edges.Milestones, 6, "reopening keeps every milestone")
	s.Equal(incident.ResponseStateResolved, again.ResponseState)
	s.True(again.ResolvedAt.Equal(openedAt.Add(50*time.Minute)), "the newest resolution's time")
	s.NotNil(again.Edges.Retrospective)
}

func (s *IncidentManagementServiceSuite) TestRoleLimit() {
	ctx, tdb := s.SetupTestDatabase()
	s.enable(ctx, tdb)
	svc := s.newService(tdb)
	client := tdb.Client(ctx)
	declared := s.declare(ctx, tdb, svc)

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

	assigned, assignErr := svc.SetRoleAssignment(ctx, declared.ID, commander.ID, first)
	s.Require().NoError(assignErr)
	again, againErr := svc.SetRoleAssignment(ctx, declared.ID, commander.ID, first)
	s.Require().NoError(againErr)
	s.Equal(assigned.ID, again.ID, "assigning a held role changes nothing")
	_, responderAssignErr := svc.SetRoleAssignment(ctx, declared.ID, responder.ID, first)
	s.Require().NoError(responderAssignErr, "a person can hold several roles")

	_, limitErr := svc.SetRoleAssignment(ctx, declared.ID, commander.ID, second.ID)
	s.Equal(errs.CodeConflict, errs.CodeOf(limitErr))
	s.Equal("Commander can be held by 1 person in an incident.", errs.PublicMessage(limitErr))
}

func (s *SituationServiceSuite) resolveIncident(ctx context.Context, management *IncidentManagementService, incidentID uuid.UUID) {
	resolution := rez.AddIncidentMilestoneParams{IncidentID: incidentID, Kind: im.KindResolution, Source: "web"}
	_, resolveErr := management.AddMilestone(ctx, resolution)
	s.Require().NoError(resolveErr)
}

// declaredSituation is the situation reported for the incident when it was declared.
func (s *SituationServiceSuite) declaredSituation(ctx context.Context, tdb rez.Database, incidentID uuid.UUID) *ent.Situation {
	declared, queryErr := tdb.Client(ctx).Situation.Query().
		Where(sit.DeclaredIncidentID(incidentID)).
		WithObservations().
		Only(ctx)
	s.Require().NoError(queryErr)
	return declared
}

func (s *SituationServiceSuite) TestDeclaringWithoutASituationReportsOne() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	incidents, management, declare := s.newIncidents(ctx, tdb, h)
	declarerCtx, declarerID := s.declarer(ctx, tdb)
	stagingID := s.stagingEnvironment(ctx, tdb)
	checkoutID := s.knownEntity(ctx, tdb, h, s.serviceRef("checkout"))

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
	reported := s.declaredSituation(ctx, tdb, declared.ID)
	s.Equal(reported.ID, declared.Edges.Situations[0].ID)
	s.Equal("Checkout is down", reported.Title)
	s.Equal(stagingID, reported.EnvironmentID)
	s.NotNil(reported.RaisedAt)
	s.NotNil(reported.InvestigationID, "its investigation starts")
	s.Require().Len(reported.Edges.Observations, 1)
	s.NotNil(reported.Edges.Observations[0].HumanReportID, "it observes the declarer's report")
	s.True(s.entities(ctx, h, reported)[checkoutID], "the report is about its service")

	unlinkErr := incidents.UnlinkSituation(ctx, declared.ID, reported.ID)
	s.Equal(errs.CodeConflict, errs.CodeOf(unlinkErr), "a declared incident keeps its only situation")

	s.Run("a declaration linking a situation reports none", func() {
		episode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
		linked := declare(s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {episode}}).ID)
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

func (s *SituationServiceSuite) TestResolvingClosesTheDeclaredSituationOnlyWhileItHoldsJustTheReport() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	_, management, declare := s.newIncidents(ctx, tdb, h)
	declarerCtx, _ := s.declarer(ctx, tdb)

	s.Run("a situation holding only the report closes", func() {
		declared := declare()
		s.resolveIncident(declarerCtx, management, declared.ID)
		closed := s.declaredSituation(ctx, tdb, declared.ID)
		s.Require().NotNil(closed.ClosedAt)
		s.Equal(sit.CloseReasonClosed, *closed.CloseReason)
	})

	s.Run("a situation another was merged into stays open", func() {
		declared := declare()
		reported := s.declaredSituation(ctx, tdb, declared.ID)
		alerting := s.create(ctx, h, map[string][]uuid.UUID{"Payments": {s.alertEpisode(ctx, tdb, h, "payment-errors", 5)}})
		_, mergeErr := h.situations.MergeSituations(declarerCtx, rez.MergeSituationsParams{SourceID: alerting.ID, TargetID: reported.ID})
		s.Require().NoError(mergeErr)

		s.resolveIncident(declarerCtx, management, declared.ID)
		s.Nil(s.declaredSituation(ctx, tdb, declared.ID).ClosedAt, "its alert may still need attention")
	})

	s.Run("merging the declared situation away moves the incident's link", func() {
		declared := declare()
		reported := s.declaredSituation(ctx, tdb, declared.ID)
		target := s.create(ctx, h, map[string][]uuid.UUID{"Search": {s.alertEpisode(ctx, tdb, h, "search-errors", 5)}})
		_, mergeErr := h.situations.MergeSituations(declarerCtx, rez.MergeSituationsParams{SourceID: reported.ID, TargetID: target.ID})
		s.Require().NoError(mergeErr)

		linked, linkedErr := tdb.Client(ctx).Situation.Query().
			Where(sit.HasIncidentsWith(incident.ID(declared.ID))).
			IDs(ctx)
		s.Require().NoError(linkedErr)
		s.Equal([]uuid.UUID{target.ID}, linked)
		s.resolveIncident(declarerCtx, management, declared.ID)
		merged, getErr := h.situations.GetSituation(ctx, sit.ID(target.ID))
		s.Require().NoError(getErr)
		s.Nil(merged.ClosedAt, "resolving closes no situation it was not declared with")
	})
}

func (s *SituationServiceSuite) TestReopeningAllowsActionsWhileTheReviewStaysClosed() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	_, management, declare := s.newIncidents(ctx, tdb, h)
	declarerCtx, _ := s.declarer(ctx, tdb)
	client := tdb.Client(ctx)
	declared := declare()
	refreshed := rez.EventOnSituationUpdated{SituationID: s.declaredSituation(ctx, tdb, declared.ID).ID}
	h.situationUpdates = nil
	s.resolveIncident(declarerCtx, management, declared.ID)
	s.Contains(h.situationUpdates, refreshed, "resolving refreshes the declared situation")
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
	h.situationUpdates = nil
	_, reopenErr := management.AddMilestone(declarerCtx, reopen)
	s.Require().NoError(reopenErr)
	s.Contains(h.situationUpdates, refreshed, "reopening refreshes the closed declared situation")
	reopened := client.Incident.GetX(ctx, declared.ID)
	s.Equal(incident.ResponseStateStarted, reopened.ResponseState)
	s.Nil(reopened.ResolvedAt)
	recorded, recordErr := record()
	s.Require().NoError(recordErr, "the reopened response records actions")
	s.Equal(declared.SystemAnalysisID, recorded.AnalysisID, "in the incident's analysis")

	h.situationUpdates = nil
	s.resolveIncident(declarerCtx, management, declared.ID)
	s.Contains(h.situationUpdates, refreshed, "resolving again refreshes the declared situation")
	reviews := client.Retrospective.Query().Where(retrospective.IncidentID(declared.ID)).AllX(ctx)
	s.Require().Len(reviews, 1, "resolving again starts no second review")
	s.Equal(retrospective.StateClosed, reviews[0].State)
	s.Equal(incident.ResponseStateResolved, client.Incident.GetX(ctx, declared.ID).ResponseState)
	s.Len(client.IncidentMilestone.Query().Where(im.IncidentID(declared.ID)).AllX(ctx), 3, "every milestone is kept")
}
