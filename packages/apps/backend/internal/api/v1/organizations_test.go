package apiv1

import (
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/internal/db"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
)

type OrganizationsHandlerSuite struct {
	test.Suite
}

func TestOrganizationsHandlerSuite(t *testing.T) {
	suite.Run(t, &OrganizationsHandlerSuite{Suite: test.NewSuite()})
}

func (s *OrganizationsHandlerSuite) TestGetInvestigationBudgetOfOwnOrganizationOnly() {
	_, tdb := s.SetupTestDatabase()
	_, member := s.NewIdentity(tdb, "member")
	_, other := s.NewIdentity(tdb, "other")
	orgs, orgsErr := db.NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	agents, agentsErr := db.NewAiAgentSessionService(tdb, nil, nil)
	s.Require().NoError(agentsErr)

	api := newUserAPI(s.T(), member.Session)
	huma.Register(api, oapi.GetInvestigationBudget, newOrganizationsHandler(orgs, agents).GetInvestigationBudget)

	own := api.Get("/organizations/" + member.Session.OrganizationID.String() + "/investigation-budget")
	s.Require().Equal(http.StatusOK, own.Code, own.Body.String())
	s.Contains(own.Body.String(), `"usedTokens":0`)
	s.Contains(own.Body.String(), `"exhausted":false`)

	foreign := api.Get("/organizations/" + other.Session.OrganizationID.String() + "/investigation-budget")
	s.Equal(http.StatusNotFound, foreign.Code, foreign.Body.String())
}
