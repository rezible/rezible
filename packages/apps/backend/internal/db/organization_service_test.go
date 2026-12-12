package db

import (
	"testing"
	"time"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	"github.com/rezible/rezible/ent/organization"
	"github.com/rezible/rezible/test"
	"github.com/stretchr/testify/suite"
)

type OrganizationsServiceSuite struct {
	dbTestSuite
}

func TestOrganizationsServiceSuite(t *testing.T) {
	suite.Run(t, &OrganizationsServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

func (s *OrganizationsServiceSuite) TestSetPreferencesSetsTimestamp() {
	tenantCtx, tdb := s.SetupTestDatabase()
	organizationID, organizationErr := tdb.Client(tenantCtx).Organization.Query().OnlyID(tenantCtx)
	s.Require().NoError(organizationErr)

	orgs, serviceErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(serviceErr)
	setupAt := time.Date(2026, 6, 4, 9, 30, 0, 0, time.UTC)

	prefs, setErr := orgs.SetPreferences(tenantCtx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetInitialSetupAt(setupAt)
	})
	s.Require().NoError(setErr)

	s.Equal(setupAt, prefs.InitialSetupAt.UTC())
	s.Equal(organizationID, prefs.OrganizationID)

	loaded, queryErr := orgs.Get(tenantCtx, organization.ID(organizationID))
	s.Require().NoError(queryErr)
	s.Require().NotNil(loaded.Edges.Preferences)
	s.Equal(prefs.ID, loaded.Edges.Preferences.ID)
	s.Equal(setupAt, loaded.Edges.Preferences.InitialSetupAt.UTC())
	s.Equal(loaded.ID, loaded.Edges.Preferences.OrganizationID)
}

func (s *OrganizationsServiceSuite) TestTurningOffIncidentManagementLeavesUnresolvedIncidents() {
	tenantCtx, tdb := s.SetupTestDatabase()
	client := tdb.Client(tenantCtx)
	organizationID, organizationErr := client.Organization.Query().OnlyID(tenantCtx)
	s.Require().NoError(organizationErr)
	orgs, serviceErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(serviceErr)

	_, enableErr := orgs.SetPreferences(tenantCtx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(true)
	})
	s.Require().NoError(enableErr)

	createManaged := client.Incident.Create().
		SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(tenantCtx)).
		SetNumber(1).
		SetTitle("Checkout errors")
	s.Require().NoError(createManaged.Exec(tenantCtx))
	createExternal := client.Incident.Create().
		SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(tenantCtx)).
		SetNumber(2).
		SetTitle("Search outage").
		SetProvider("provider-a").
		SetProviderNamespace("incidents").
		SetProviderResourceRef("incident-1")
	s.Require().NoError(createExternal.Exec(tenantCtx))

	turnOff := func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(false)
	}
	turnedOff, turnOffErr := orgs.SetPreferences(tenantCtx, organizationID, turnOff)
	s.Require().NoError(turnOffErr)
	s.False(turnedOff.EnableIncidentManagement)
	s.Equal(2, client.Incident.Query().Where(incident.ResponseStateNEQ(incident.ResponseStateResolved)).CountX(tenantCtx))
}
