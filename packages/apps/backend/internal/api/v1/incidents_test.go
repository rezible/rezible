package apiv1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	"github.com/rezible/rezible/ent/incidentroleassignment"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/internal/db"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/execution"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type IncidentsHandlerSuite struct {
	test.Suite
}

func TestIncidentsHandlerSuite(t *testing.T) {
	suite.Run(t, &IncidentsHandlerSuite{Suite: test.NewSuite()})
}

// noJudge fails the test if a situation is judged.
type noJudge struct{ t *testing.T }

func (j noJudge) Run(context.Context, rezai.SituationJudgeInput) (rezai.SituationJudgeOutput, error) {
	j.t.Error("unexpected situation judgment")
	return rezai.SituationJudgeOutput{}, nil
}

func (s *IncidentsHandlerSuite) createResolvedIncident(ctx context.Context, client *ent.Client) *ent.Incident {
	severity := client.IncidentSeverity.Create().SetName("SEV-1").SetRank(1).SaveX(ctx)
	return client.Incident.Create().
		SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(ctx)).
		SetNumber(1).
		SetTitle("API outage").
		SetSeverityID(severity.ID).
		SetResponseState(incident.ResponseStateResolved).
		SetResolvedAt(time.Now()).
		SaveX(ctx)
}

func (s *IncidentsHandlerSuite) TestGetIncidentByReference() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "a")
	client := tdb.Client(ctx)
	client.Incident.Create().SetNumber(1).SetTitle("First").SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(ctx)).ExecX(ctx)
	second := client.Incident.Create().SetNumber(2).SetTitle("Second").SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(ctx)).SaveX(ctx)
	details, detailsErr := db.NewIncidentDetailsService(tdb, mocks.NewMockMessageQueue(s.T()), mocks.NewMockSituationService(s.T()), nil)
	s.Require().NoError(detailsErr)

	api := newUserAPI(s.T(), identity.Session)
	huma.Register(api, oapi.GetIncident, newIncidentsHandler(nil, details, nil, nil).GetIncident)

	for _, key := range []string{"INC-2", "inc-2", "2", second.ID.String()} {
		response := api.Get("/incidents/" + key)
		s.Require().Equal(http.StatusOK, response.Code, "%s: %s", key, response.Body.String())
		s.Contains(response.Body.String(), second.ID.String(), key)
		s.Contains(response.Body.String(), `"reference":"INC-2"`, key)
	}
	for _, key := range []string{"INC-x", "INC-3", "SIT-2"} {
		s.Equal(http.StatusNotFound, api.Get("/incidents/"+key).Code, key)
	}
}

func (s *IncidentsHandlerSuite) TestReferencesToAnotherTenantAreNotFound() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "a")
	otherCtx, otherIdentity := s.NewIdentity(tdb, "b")
	client := tdb.Client(ctx)
	otherClient := tdb.Client(otherCtx)

	jobService := mocks.NewMockJobService(s.T())
	msgs := mocks.NewMockMessageQueue(s.T())
	orgs, orgsErr := db.NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	situations, situationsErr := db.NewSituationService(rez.SituationsConfig{}, tdb, test.NewClock(time.Now()), jobService, msgs, nil, nil, nil, nil, noJudge{t: s.T()}, nil)
	s.Require().NoError(situationsErr)
	retros, retrosErr := db.NewRetrospectiveService(tdb, jobService)
	s.Require().NoError(retrosErr)
	details, detailsErr := db.NewIncidentDetailsService(tdb, msgs, situations, retros)
	s.Require().NoError(detailsErr)
	management, managementErr := db.NewIncidentManagementService(tdb, msgs, orgs, situations, retros, details, nil)
	s.Require().NoError(managementErr)

	orgID := client.Organization.Query().OnlyIDX(ctx)
	_, enableErr := orgs.SetPreferences(ctx, orgID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(true)
	})
	s.Require().NoError(enableErr)
	inc := s.createResolvedIncident(ctx, client)
	role := client.IncidentRole.Create().SetName("Commander").SaveX(ctx)
	retro, retroErr := retros.CreateForIncident(ctx, inc.ID)
	s.Require().NoError(retroErr)
	_, ownerErr := retros.SetOwner(ctx, retro.ID, identity.Session.UserID)
	s.Require().NoError(ownerErr)

	otherInc := s.createResolvedIncident(otherCtx, otherClient)
	otherSeverity := otherClient.IncidentSeverity.Create().SetName("SEV-2").SetRank(2).SaveX(otherCtx)
	otherSituation := otherClient.Situation.Create().SetNumber(1).SetEnvironmentID(s.ProductionEnvironmentID(otherCtx, tdb)).SetTitle("errors").SetOpenedAt(time.Now()).SaveX(otherCtx)
	otherUserID := otherIdentity.Session.UserID

	api := newUserAPI(s.T(), identity.Session)
	incidents := newIncidentsHandler(nil, details, management, nil)
	huma.Register(api, oapi.GetIncident, incidents.GetIncident)
	huma.Register(api, oapi.UpdateIncident, incidents.UpdateIncident)
	huma.Register(api, oapi.CreateIncidentRoleAssignment, incidents.CreateIncidentRoleAssignment)
	huma.Register(api, oapi.LinkIncidentSituation, incidents.LinkIncidentSituation)
	huma.Register(api, oapi.SetRetrospectiveOwner, newRetrospectivesHandler(retros, nil).SetRetrospectiveOwner)

	attributes := func(attrs map[string]any) map[string]any { return map[string]any{"attributes": attrs} }
	for name, call := range map[string]func() *httptest.ResponseRecorder{
		"read other incident": func() *httptest.ResponseRecorder { return api.Get("/incidents/" + otherInc.ID.String()) },
		"link other situation": func() *httptest.ResponseRecorder {
			return api.Post("/incidents/"+inc.ID.String()+"/situations", attributes(map[string]any{"situationId": otherSituation.ID}))
		},
		"set other severity": func() *httptest.ResponseRecorder {
			return api.Patch("/incidents/"+inc.ID.String(), attributes(map[string]any{"severityId": otherSeverity.ID}))
		},
		"assign other user": func() *httptest.ResponseRecorder {
			return api.Post("/incidents/"+inc.ID.String()+"/role-assignments", attributes(map[string]any{"roleId": role.ID, "userId": otherUserID}))
		},
		"own with other user": func() *httptest.ResponseRecorder {
			return api.Put("/retrospectives/"+retro.ID.String()+"/owner", attributes(map[string]any{"userId": otherUserID}))
		},
	} {
		response := call()
		s.Equal(http.StatusNotFound, response.Code, "%s: %s", name, response.Body.String())
		s.NotContains(response.Body.String(), otherUserID.String(), name)
	}

	systemCtx := execution.NewSystemContext(s.T().Context())
	systemClient := tdb.Client(systemCtx)
	s.Equal(otherInc.SeverityID, systemClient.Incident.GetX(systemCtx, otherInc.ID).SeverityID)
	s.Zero(systemClient.Situation.QueryIncidents(otherSituation).CountX(systemCtx))
	s.Zero(systemClient.IncidentRoleAssignment.Query().Where(incidentroleassignment.UserID(otherUserID)).CountX(systemCtx))
	s.Equal(identity.Session.UserID, *client.Retrospective.GetX(ctx, retro.ID).OwnerID)
}

// archiveIncidentHandler serves only ArchiveIncident, behind the request security.
type archiveIncidentHandler struct {
	securedHandler
	incidents *incidentsHandler
}

func (h archiveIncidentHandler) ArchiveIncident(ctx context.Context, request *oapi.ArchiveIncidentRequest) (*oapi.ArchiveIncidentResponse, error) {
	return h.incidents.ArchiveIncident(ctx, request)
}

func (s *IncidentsHandlerSuite) TestOnlyAnAdminArchivesAResolvedIncidentWhileIncidentManagementIsOff() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "a")
	client := tdb.Client(ctx)
	orgID := client.Organization.Query().OnlyIDX(ctx)
	orgs, orgsErr := db.NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	_, offErr := orgs.SetPreferences(ctx, orgID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(false)
	})
	s.Require().NoError(offErr)
	resolved := s.createResolvedIncident(ctx, client)

	situations := mocks.NewMockSituationService(s.T())
	situations.EXPECT().SyncIncidentLinks(mock.Anything, resolved.ID, mock.Anything).Return(nil).Maybe()
	details, detailsErr := db.NewIncidentDetailsService(tdb, mocks.NewMockMessageQueue(s.T()), situations, nil)
	s.Require().NoError(detailsErr)
	session := func(role userauthsession.Role) *ent.UserAuthSession {
		roleSession := *identity.Session
		roleSession.ID = uuid.New()
		roleSession.Role = role
		return &roleSession
	}
	admin, member := session(userauthsession.RoleAdmin), session(userauthsession.RoleMember)
	sessions := storedSessions{sessions: map[uuid.UUID]*ent.UserAuthSession{admin.ID: admin, member.ID: member}}
	provider := NewRequestSecurityProvider(sessions, oapi.NewAppAuthSessionCookie("/api"))
	handler := archiveIncidentHandler{
		securedHandler: securedHandler{provider: provider},
		incidents:      newIncidentsHandler(nil, details, nil, nil),
	}
	api := oapi.MakeApi(handler, false)
	archive := func(as *ent.UserAuthSession) int {
		request := httptest.NewRequest(http.MethodDelete, oapi.VersionPrefix+"/incidents/"+resolved.ID.String(), nil)
		request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: as.ID.String()})
		recorder := httptest.NewRecorder()
		api.Adapter().ServeHTTP(recorder, request)
		return recorder.Code
	}

	s.Equal(http.StatusForbidden, archive(member), "a member can't archive")
	s.True(client.Incident.Query().Where(incident.ID(resolved.ID)).ExistX(ctx), "the incident stays")
	s.Equal(http.StatusNoContent, archive(admin), "an admin archives it")
	s.False(client.Incident.Query().Where(incident.ID(resolved.ID)).ExistX(ctx), "the incident is archived")
}
