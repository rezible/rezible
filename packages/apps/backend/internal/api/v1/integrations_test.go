package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type installedWithoutHealthCheck struct{}

func (installedWithoutHealthCheck) Integration() *ent.Integration {
	return &ent.Integration{Name: "without_health_check"}
}

func (installedWithoutHealthCheck) Config() rez.IntegrationInstallationConfig {
	return nil
}

func (installedWithoutHealthCheck) Capabilities() []string {
	return nil
}

type installedWithHealthCheck struct {
	installedWithoutHealthCheck
	healthErr error
}

func (i installedWithHealthCheck) CheckHealth(context.Context) error {
	return i.healthErr
}

type IntegrationsHandlerSuite struct {
	test.Suite
}

func TestIntegrationsHandlerSuite(t *testing.T) {
	suite.Run(t, &IntegrationsHandlerSuite{Suite: test.NewSuite()})
}

func (s *IntegrationsHandlerSuite) TestCheckIntegrationHealth() {
	for _, tc := range []struct {
		name      string
		installed rez.InstalledIntegration
		expected  oapi.IntegrationHealthCheck
	}{
		{
			name:      "a passing check is ok",
			installed: installedWithHealthCheck{},
			expected:  oapi.IntegrationHealthCheck{Ok: true},
		},
		{
			name:      "a failed check is ok false with the error text",
			installed: installedWithHealthCheck{healthErr: errors.New("logs: no logs data source configured")},
			expected:  oapi.IntegrationHealthCheck{Ok: false, Error: "logs: no logs data source configured"},
		},
	} {
		s.Run(tc.name, func() {
			ctx := s.T().Context()
			id := uuid.New()
			service := mocks.NewMockIntegrationService(s.T())
			service.EXPECT().GetInstalledIntegration(ctx, id).Return(tc.installed, nil)
			handler := newIntegrationsHandler(service)

			response, checkErr := handler.CheckIntegrationHealth(ctx, &oapi.CheckIntegrationHealthRequest{Id: id})

			s.Require().NoError(checkErr)
			s.Equal(tc.expected, response.Body.Data)
		})
	}

	s.Run("an integration without the capability is not supported", func() {
		ctx := s.T().Context()
		id := uuid.New()
		service := mocks.NewMockIntegrationService(s.T())
		service.EXPECT().GetInstalledIntegration(ctx, id).Return(installedWithoutHealthCheck{}, nil)
		handler := newIntegrationsHandler(service)

		response, checkErr := handler.CheckIntegrationHealth(ctx, &oapi.CheckIntegrationHealthRequest{Id: id})

		s.Nil(response)
		var statusErr huma.StatusError
		s.Require().ErrorAs(checkErr, &statusErr)
		s.Equal(http.StatusUnprocessableEntity, statusErr.GetStatus())
	})
}

func (s *IntegrationsHandlerSuite) TestInstallationWithoutCapabilitiesEncodesAnEmptyList() {
	ctx := s.T().Context()
	id := uuid.New()
	service := mocks.NewMockIntegrationService(s.T())
	service.EXPECT().GetInstalledIntegration(ctx, id).Return(installedWithoutHealthCheck{}, nil)
	handler := newIntegrationsHandler(service)

	response, getErr := handler.GetIntegrationInstallation(ctx, &oapi.GetIntegrationInstallationRequest{Id: id})

	s.Require().NoError(getErr)
	encoded, encodeErr := json.Marshal(response.Body.Data.Attributes)
	s.Require().NoError(encodeErr)
	s.Contains(string(encoded), `"capabilities":[]`)
}
