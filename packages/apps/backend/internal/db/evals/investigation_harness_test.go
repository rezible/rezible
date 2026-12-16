package evals

import (
	"encoding/json"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/ent"
	at "github.com/rezible/rezible/ent/agentturn"
	provread "github.com/rezible/rezible/ent/providerread"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/test"
)

type InvestigationHarnessSuite struct {
	test.Suite
}

func TestInvestigationHarnessSuite(t *testing.T) {
	suite.Run(t, &InvestigationHarnessSuite{Suite: test.NewSuite()})
}

func (s *InvestigationHarnessSuite) TestRecordsResolveEveryVersionsCitations() {
	ctx, tdb := s.SetupTestDatabase()
	client := tdb.Client(ctx)
	analysis, analysisErr := client.SystemAnalysis.Create().Save(ctx)
	s.Require().NoError(analysisErr)
	session, sessionErr := client.AgentSession.Create().SetAgentName(rezai.InvestigationAgent.Name).Save(ctx)
	s.Require().NoError(sessionErr)
	turn := func(sequence int) *ent.AgentTurn {
		createTurn := client.AgentTurn.Create().
			SetAgentSessionID(session.ID).
			SetSequence(sequence).
			SetRiverJobID(int64(sequence)).
			SetStatus(at.StatusCompleted)
		created, createErr := createTurn.Save(ctx)
		s.Require().NoError(createErr)
		return created
	}
	first, second := turn(1), turn(2)
	createInvestigation := client.Investigation.Create().
		SetAgentSessionID(session.ID).
		SetSystemAnalysisID(analysis.ID)
	investigation, investigationErr := createInvestigation.Save(ctx)
	s.Require().NoError(investigationErr)
	createSituation := client.Situation.Create().
		SetNumber(1).
		SetEnvironmentID(s.ProductionEnvironmentID(ctx, tdb)).
		SetTitle("Checkout errors").
		SetOpenedAt(time.Now()).
		SetInvestigationID(investigation.ID)
	s.Require().NoError(createSituation.Exec(ctx))

	read := func(sessionTurn *ent.AgentTurn, tool string, record string) *ent.ProviderRead {
		createRead := client.ProviderRead.Create().
			SetToolName(tool).
			SetInput(json.RawMessage(`{}`)).
			SetRead(json.RawMessage(record)).
			SetStatus(provread.StatusSucceeded)
		if sessionTurn != nil {
			createRead.SetAgentSessionID(session.ID).
				SetAgentTurnID(sessionTurn.ID).
				SetAgentTurnAttemptID(uuid.New())
		}
		created, createErr := createRead.Save(ctx)
		s.Require().NoError(createErr)
		return created
	}
	sessionRead := read(first, rezai.SearchLogsTool.Name(),
		`{"query":"{service=\"checkout-api\"} |= \"timeout\"","start":"2026-11-25T10:00:00Z","end":"2026-11-25T11:00:00Z","limits":[]}`)
	// A watch's scheduled range read, as the watch records it: the request and error queries it sent.
	watchRecord := `{
		"requests": {"DataSourceUID": "prometheus", "Query": "sum(increase(http_requests_total{service=\"checkout-api\"}[5m]))",
			"Start": "2026-11-25T10:00:00Z", "End": "2026-11-25T10:30:00Z", "Step": 300000000000,
			"RanAt": "2026-11-25T10:32:00Z", "Limits": null, "ExploreURL": "https://grafana.example/explore?left=requests"},
		"errors": {"DataSourceUID": "prometheus", "Query": "sum(increase(http_requests_total{service=\"checkout-api\",code=~\"5..\"}[5m]))",
			"Start": "2026-11-25T10:00:00Z", "End": "2026-11-25T10:30:00Z", "Step": 300000000000,
			"RanAt": "2026-11-25T10:32:00Z", "Limits": null, "ExploreURL": "https://grafana.example/explore?left=errors"}
	}`
	scheduledRead := read(nil, "watch_check", watchRecord)

	finding, findingErr := client.InvestigationFinding.Create().SetInvestigationID(investigation.ID).SetKey("pool").Save(ctx)
	s.Require().NoError(findingErr)
	version := func(versionTurn *ent.AgentTurn, title string, cites *ent.ProviderRead) {
		createVersion := client.InvestigationFindingVersion.Create().
			SetFindingID(finding.ID).
			SetAgentTurnID(versionTurn.ID).
			SetTitle(title).
			SetBody("Connections ran out.").
			SetFingerprint(strings.Repeat("a", 64))
		created, createErr := createVersion.Save(ctx)
		s.Require().NoError(createErr)
		createReference := client.InvestigationOutputReference.Create().
			SetFindingVersionID(created.ID).
			SetProviderReadID(cites.ID)
		s.Require().NoError(createReference.Exec(ctx))
	}
	version(first, "The pool ran out", sessionRead)
	version(second, "The pool ran out after the deploy", scheduledRead)

	records, recordsErr := newInvestigationHarness(&agentHarnessDeps{db: tdb}).Records(ctx, session.ID)
	s.Require().NoError(recordsErr)

	s.Require().Len(records.Reads, 1, "the session's reads are the ones it made")
	s.Equal(sessionRead.ID.String(), records.Reads[0].Ref)
	s.Require().Len(records.Investigation.Findings, 1)
	latest := records.Investigation.Findings[0]
	s.Equal("The pool ran out after the deploy", latest.Title, "checks read the latest version")
	s.Require().Len(latest.Reads, 1)
	s.Equal(scheduledRead.ID.String(), latest.Reads[0].Ref, "a cited read the session did not make resolves")

	citations := records.Investigation.Outputs().Citations
	s.Require().Len(citations, 2, "every version's citations are recorded")
	s.Equal(1, citations[0].TurnSequence)
	s.Equal([]string{sessionRead.ID.String()}, []string{citations[0].Reads[0].Ref})
	s.Equal(2, citations[1].TurnSequence)
	s.Equal("watch_check", citations[1].Reads[0].Tool)

	encoded, encodeErr := json.Marshal(citations[1].Reads[0])
	s.Require().NoError(encodeErr)
	var exported struct {
		Read json.RawMessage `json:"read"`
	}
	s.Require().NoError(json.Unmarshal(encoded, &exported))
	s.JSONEq(watchRecord, string(exported.Read), "the result keeps the watch's request and error provenance as stored")
}
