package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/internal/db"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
	aimocks "github.com/rezible/rezible/test/mocks/pkg/ai"
)

type SituationsHandlerSuite struct {
	test.Suite
}

func TestSituationsHandlerSuite(t *testing.T) {
	suite.Run(t, &SituationsHandlerSuite{Suite: test.NewSuite()})
}

func (s *SituationsHandlerSuite) TestGetSituationByReference() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "a")
	client := tdb.Client(ctx)
	productionID := s.ProductionEnvironmentID(ctx, tdb)
	for number, title := range map[int]string{1: "First", 2: "Second"} {
		createSituation := client.Situation.Create().
			SetNumber(number).
			SetEnvironmentID(productionID).
			SetTitle(title).
			SetOpenedAt(time.Now())
		createSituation.ExecX(ctx)
	}
	situations, situationsErr := db.NewSituationService(rez.SituationsConfig{}, tdb, test.NewClock(time.Now()), nil, nil, nil, nil, nil, nil, aimocks.NewMockAiWorkflow[rezai.SituationJudgeInput, rezai.SituationJudgeOutput](s.T()), nil)
	s.Require().NoError(situationsErr)

	api := newUserAPI(s.T(), identity.Session)
	huma.Register(api, oapi.GetSituation, newSituationsHandler(nil, situations, nil, nil, nil).GetSituation)

	for _, key := range []string{"SIT-2", "sit-2", "2"} {
		response := api.Get("/situations/" + key)
		s.Require().Equal(http.StatusOK, response.Code, "%s: %s", key, response.Body.String())
		s.Contains(response.Body.String(), `"reference":"SIT-2"`, key)
	}
	for _, key := range []string{"SIT-x", "SIT-3", "INC-2"} {
		s.Equal(http.StatusNotFound, api.Get("/situations/"+key).Code, key)
	}
}

func (s *SituationsHandlerSuite) TestRaiseSituationErrorMapping() {
	for _, tc := range []struct {
		name       string
		serviceErr error
		status     int
	}{
		{"closed", errs.ErrConflict, http.StatusConflict},
		{"absent", errs.ErrNotFound, http.StatusNotFound},
		{"invalid", errs.ErrInvalidInput, http.StatusBadRequest},
	} {
		s.Run(tc.name, func() {
			ctx := s.T().Context()
			id := uuid.New()
			service := mocks.NewMockSituationService(s.T())
			service.EXPECT().RaiseSituation(ctx, id, rez.RaiseSituationParams{StartInvestigation: true}).
				Return(nil, fmt.Errorf("raise: %w", tc.serviceErr))
			handler := newSituationsHandler(nil, service, nil, nil, nil)
			response, raiseErr := handler.RaiseSituation(ctx, &oapi.RaiseSituationRequest{Id: id})
			s.Nil(response)
			var statusErr huma.StatusError
			s.Require().ErrorAs(raiseErr, &statusErr)
			s.Equal(tc.status, statusErr.GetStatus())
		})
	}
}

func (s *SituationsHandlerSuite) TestListSituationsMutedQuery() {
	for _, tc := range []struct {
		name  string
		query string
		muted *bool
	}{
		{"omitted", "", nil},
		{"false", "?muted=false", new(false)},
		{"true", "?muted=true", new(true)},
	} {
		s.Run(tc.name, func() {
			service := mocks.NewMockSituationService(s.T())
			service.EXPECT().ListSituations(mock.Anything, mock.Anything).
				RunAndReturn(func(_ context.Context, params rez.ListSituationsParams) (*ent.ListResult[rez.ListedSituation], error) {
					s.Equal(tc.muted, params.Muted)
					return &ent.ListResult[rez.ListedSituation]{}, nil
				})
			_, api := humatest.New(s.T())
			huma.Register(api, oapi.ListSituations, newSituationsHandler(nil, service, nil, nil, nil).ListSituations)

			response := api.Get("/situations" + tc.query)
			s.Equal(http.StatusOK, response.Code, response.Body.String())
		})
	}

	s.Run("invalid", func() {
		service := mocks.NewMockSituationService(s.T())
		_, api := humatest.New(s.T())
		huma.Register(api, oapi.ListSituations, newSituationsHandler(nil, service, nil, nil, nil).ListSituations)

		response := api.Get("/situations?muted=sometimes")
		s.Equal(http.StatusUnprocessableEntity, response.Code, response.Body.String())
	})
}
