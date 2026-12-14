package apiv1

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/internal/db"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
)

type SystemAnalysisHandlerSuite struct {
	test.Suite
}

func TestSystemAnalysisHandlerSuite(t *testing.T) {
	suite.Run(t, &SystemAnalysisHandlerSuite{Suite: test.NewSuite()})
}

func (s *SystemAnalysisHandlerSuite) TestListEntriesFiltersSelectedEntries() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "a")
	client := tdb.Client(ctx)
	analysisService, serviceErr := db.NewSystemAnalysisService(tdb)
	s.Require().NoError(serviceErr)

	analysis := client.SystemAnalysis.Create().SaveX(ctx)
	otherAnalysis := client.SystemAnalysis.Create().SaveX(ctx)
	baseOccurredAt := time.Now()
	createEntry := func(analysisID uuid.UUID, kind sae.Kind, offset int) uuid.UUID {
		occurredAt := baseOccurredAt.Add(time.Duration(offset) * time.Second)
		params := rez.SetSystemAnalysisEntryParams{
			AnalysisID: analysisID,
			Kind:       kind,
			Title:      string(kind),
			OccurredAt: &occurredAt,
		}
		entry, entryErr := analysisService.SetSystemAnalysisEntry(ctx, uuid.Nil, params)
		s.Require().NoError(entryErr)
		return entry.ID
	}
	firstObservation := createEntry(analysis.ID, sae.KindObservation, 0)
	contextEntry := createEntry(analysis.ID, sae.KindContext, 1)
	decision := createEntry(analysis.ID, sae.KindDecision, 2)
	secondObservation := createEntry(analysis.ID, sae.KindObservation, 3)
	otherObservation := createEntry(otherAnalysis.ID, sae.KindObservation, 4)

	api := newUserAPI(s.T(), identity.Session)
	huma.Register(api, oapi.ListSystemAnalysisEntries, newSystemAnalysisHandler(analysisService).ListSystemAnalysisEntries)

	listEntryIDs := func(query string) []uuid.UUID {
		response := api.Get("/system_analysis/" + analysis.ID.String() + "/entries?" + query)
		s.Require().Equal(http.StatusOK, response.Code, response.Body.String())
		var body oapi.PaginatedResponseBody[oapi.SystemAnalysisEntry]
		s.Require().NoError(json.Unmarshal(response.Body.Bytes(), &body))
		ids := make([]uuid.UUID, len(body.Data))
		for i, entry := range body.Data {
			ids[i] = entry.Id
		}
		return ids
	}
	selected := func(ids ...uuid.UUID) string {
		values := make([]string, len(ids))
		for i, id := range ids {
			values[i] = id.String()
		}
		return "selectedEntryIds=" + strings.Join(values, ",")
	}

	s.Equal([]uuid.UUID{firstObservation, decision},
		listEntryIDs(selected(decision, otherObservation, firstObservation)),
		"selected entries are scoped to the analysis and returned in timeline order")
	s.Equal([]uuid.UUID{firstObservation, decision},
		listEntryIDs(selected(contextEntry, decision, firstObservation)+"&kind=observation,decision"),
		"selected entries are combined with the kind filter")
	s.Equal([]uuid.UUID{firstObservation, contextEntry},
		listEntryIDs(selected(firstObservation, contextEntry)+"&page=2&pageSize=1"),
		"a selection returns every selected entry on one page")
	s.Equal([]uuid.UUID{secondObservation},
		listEntryIDs("kind=observation&page=2&pageSize=1"),
		"without a selection the kind filter is paginated")
}
