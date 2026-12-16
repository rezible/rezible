package genkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	at "github.com/rezible/rezible/ent/agentturn"
	invhv "github.com/rezible/rezible/ent/investigationhypothesisversion"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	ol "github.com/rezible/rezible/ent/operationallearning"
	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type investigationHarness struct {
	clock         *test.Clock
	outputs       *mocks.MockInvestigationOutputService
	knowledge     *mocks.MockKnowledgeGraphQueryService
	situations    *mocks.MockSituationService
	changePoints  *mocks.MockChangePointService
	changes       *mocks.MockChangeProposalService
	integrations  *mocks.MockIntegrationService
	providerReads *mocks.MockProviderReadService
	proposals     *mocks.MockKnowledgeProposalService
	sessions      *mocks.MockAiAgentSessionService
	learnings     *mocks.MockOperationalLearningService
	invocation    *investigationInvocation
}

func (s *AiRuntimeSuite) newInvestigationHarness() *investigationHarness {
	h := &investigationHarness{
		clock:         test.NewClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)),
		outputs:       mocks.NewMockInvestigationOutputService(s.T()),
		knowledge:     mocks.NewMockKnowledgeGraphQueryService(s.T()),
		situations:    mocks.NewMockSituationService(s.T()),
		changePoints:  mocks.NewMockChangePointService(s.T()),
		changes:       mocks.NewMockChangeProposalService(s.T()),
		integrations:  mocks.NewMockIntegrationService(s.T()),
		providerReads: mocks.NewMockProviderReadService(s.T()),
		proposals:     mocks.NewMockKnowledgeProposalService(s.T()),
		sessions:      mocks.NewMockAiAgentSessionService(s.T()),
		learnings:     mocks.NewMockOperationalLearningService(s.T()),
	}
	// Entities have no learnings unless a test says so.
	h.learnings.EXPECT().RecallOperationalMemory(mock.Anything, mock.Anything).
		Return(&rez.OperationalMemoryRecall{}, nil).
		Maybe()
	h.changePoints.EXPECT().ListChangePoints(mock.Anything, mock.Anything).Return(&rez.ChangePoints{}, nil).Maybe()
	// Entities have no structure unless a test says so.
	h.knowledge.EXPECT().ListAncestors(mock.Anything, mock.Anything).
		Return(map[uuid.UUID][]*ent.KnowledgeEntity{}, nil).
		Maybe()
	h.knowledge.EXPECT().ListParentClaims(mock.Anything, mock.Anything).
		Return(map[uuid.UUID][]*ent.KnowledgeRelationship{}, nil).
		Maybe()
	deps := investigationDependencies{
		clock:         h.clock,
		outputs:       h.outputs,
		knowledge:     h.knowledge,
		situations:    h.situations,
		changePoints:  h.changePoints,
		changes:       h.changes,
		integrations:  h.integrations,
		providerReads: h.providerReads,
		proposals:     h.proposals,
		sessions:      h.sessions,
		learnings:     h.learnings,
	}
	h.invocation = &investigationInvocation{
		investigationDependencies: deps,
		investigationID:           uuid.New(),
		sessionID:                 uuid.New(),
		turnID:                    uuid.New(),
		readItems:                 make(map[uuid.UUID]providerReadItems),
		metricSources:             make(map[uuid.UUID]rez.SituationObservationRef),
		signalMetricRefusals:      make(map[uuid.UUID]error),
	}
	return h
}

// expectProviderReadContext makes the turn's used provider reads and the organization's installations.
func (h *investigationHarness) expectProviderReadContext(used int, installed ...rez.InstalledIntegration) {
	h.providerReads.EXPECT().CountTurnProviderReads(mock.Anything, h.invocation.turnID).Return(used, nil)
	h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(installed...), nil)
}

// expectSituation makes the investigation's situation the given one, or none when nil.
func (h *investigationHarness) expectSituation(situation *ent.Situation) {
	call := h.situations.EXPECT().GetInvestigationSituation(mock.Anything, h.invocation.investigationID)
	if situation == nil {
		call.Return(nil, &ent.NotFoundError{})
		return
	}
	call.Return(situation, nil)
}

// expectEnvelopes makes the situation's observations described by the given envelopes.
func (h *investigationHarness) expectEnvelopes(envelopes map[rez.SituationObservationRef]rez.SituationObservationEnvelope) {
	h.situations.EXPECT().LoadObservationEnvelopes(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, refs []rez.SituationObservationRef) (map[rez.SituationObservationRef]rez.SituationObservationEnvelope, error) {
			described := make(map[rez.SituationObservationRef]rez.SituationObservationEnvelope, len(refs))
			for _, ref := range refs {
				if envelope, found := envelopes[ref]; found {
					described[ref] = envelope
				}
			}
			return described, nil
		})
}

// expectOutputs makes the investigation's latest outputs one report, findings and hypotheses with the given totals.
func (h *investigationHarness) expectOutputs(report *ent.InvestigationReport, findingsTotal, hypothesesTotal int) {
	turn := &ent.AgentTurn{Status: at.StatusCompleted}
	findings := &ent.ListResult[ent.InvestigationFindingVersion]{Total: findingsTotal}
	for index := range min(findingsTotal, introductionListLimit) {
		findings.Data = append(findings.Data, &ent.InvestigationFindingVersion{
			ID:    uuid.New(),
			Title: fmt.Sprintf("Finding %d", index),
			Edges: ent.InvestigationFindingVersionEdges{
				Finding:   &ent.InvestigationFinding{Key: fmt.Sprintf("finding-%d", index)},
				AgentTurn: turn,
			},
		})
	}
	hypotheses := &ent.ListResult[ent.InvestigationHypothesisVersion]{Total: hypothesesTotal}
	for index := range min(hypothesesTotal, introductionListLimit) {
		hypotheses.Data = append(hypotheses.Data, &ent.InvestigationHypothesisVersion{
			ID:     uuid.New(),
			Title:  fmt.Sprintf("Hypothesis %d", index),
			Status: invhv.StatusOpen,
			Edges: ent.InvestigationHypothesisVersionEdges{
				Hypothesis: &ent.InvestigationHypothesis{Key: fmt.Sprintf("hypothesis-%d", index)},
				AgentTurn:  turn,
			},
		})
	}
	h.outputs.EXPECT().
		GetInvestigationReport(mock.Anything, rez.GetInvestigationReportParams{InvestigationID: h.invocation.investigationID}).
		Return(report, nil)
	firstPage := ent.ListParams{Page: 1, PageSize: introductionListLimit}
	h.outputs.EXPECT().
		ListInvestigationFindings(mock.Anything, rez.ListInvestigationFindingsParams{ListParams: firstPage, InvestigationID: h.invocation.investigationID}).
		Return(findings, nil)
	h.outputs.EXPECT().
		ListInvestigationHypotheses(mock.Anything, rez.ListInvestigationHypothesesParams{ListParams: firstPage, InvestigationID: h.invocation.investigationID}).
		Return(hypotheses, nil)
}

func (s *AiRuntimeSuite) introduction(ctx context.Context, h *investigationHarness) rezai.InvestigationAgentIntroduction {
	sessionInput := rezai.InvestigationAgentSessionInput{Query: "Why is checkout failing?"}
	text, introductionErr := h.invocation.makeIntroduction(ctx, sessionInput, nil, 1)
	s.Require().NoError(introductionErr)
	encoded := strings.TrimSuffix(strings.TrimPrefix(text, "<investigation-introduction>\n"), "\n</investigation-introduction>")
	var introduction rezai.InvestigationAgentIntroduction
	s.Require().NoError(json.Unmarshal([]byte(encoded), &introduction))
	return introduction
}

// runInvestigationTool runs the named tool as the model would and decodes its result into output.
func (s *AiRuntimeSuite) runInvestigationTool(ctx context.Context, h *investigationHarness, name string, input any, output any) {
	for _, tool := range h.invocation.makeTools() {
		if tool.Name() != name {
			continue
		}
		result, runErr := tool.RunRaw(ctx, input)
		s.Require().NoError(runErr)
		encoded, encodeErr := json.Marshal(result)
		s.Require().NoError(encodeErr)
		s.Require().NoError(json.Unmarshal(encoded, output))
		return
	}
	s.FailNow("tool not offered: " + name)
}

func (s *AiRuntimeSuite) TestInvestigationIntroduction() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	// Opened more than the 7 days list_changes allows before the turn.
	openedAt := h.clock.Now().Add(-8 * 24 * time.Hour)
	production := &ent.Environment{ID: uuid.New(), DisplayName: "Production"}
	situation := &ent.Situation{
		Title:         "Checkout errors",
		Summary:       "Checkout is failing requests.",
		OpenedAt:      openedAt,
		EnvironmentID: production.ID,
		Edges:         ent.SituationEdges{Environment: production},
	}
	scope := &ent.ObservationScope{}
	for index := range 30 {
		entity := &ent.KnowledgeEntity{
			ID:       uuid.New(),
			Category: kne.CategoryContainer,
			Kind:     "service",
			State:    schematypes.KnowledgeGraphSubjectState{DisplayName: fmt.Sprintf("service-%02d", 29-index)},
		}
		member := &ent.ObservationScopeEntity{KnowledgeEntityID: entity.ID, Edges: ent.ObservationScopeEntityEdges{KnowledgeEntity: entity}}
		scope.Edges.Entities = append(scope.Edges.Entities, member)
	}
	firstListed := scope.Edges.Entities[29].Edges.KnowledgeEntity
	entitiesByID := make(map[uuid.UUID]*ent.KnowledgeEntity)
	for _, member := range scope.Edges.Entities {
		entitiesByID[member.KnowledgeEntityID] = member.Edges.KnowledgeEntity
	}
	// The introduction reads its entities with their linking attributes, and list_changes reads its service.
	h.knowledge.EXPECT().GetEntity(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, entityID uuid.UUID, _ rez.KnowledgeEntityExpand) (*ent.KnowledgeEntity, error) {
			return entitiesByID[entityID], nil
		})
	// The first listed entity has more relationships than its first page.
	h.knowledge.EXPECT().ListRelationships(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.ListKnowledgeRelationshipsParams) (*ent.ListResult[ent.KnowledgeRelationship], error) {
			listed := &ent.ListResult[ent.KnowledgeRelationship]{}
			if params.EntityID == firstListed.ID {
				listed.Total = analysisToolDefaultPageSize + 1
			}
			return listed, nil
		})
	h.knowledge.EXPECT().SummarizeEvidence(mock.Anything, mock.Anything).Return(&ent.ListResult[rez.KnowledgeEvidenceSummary]{}, nil)
	deployment := rez.ChangePoint{ChangePoint: &ent.ChangePoint{ID: uuid.New()}, Involvement: &ent.ChangePointInvolvement{EvidenceID: uuid.New()}}
	var changesParams []rez.ListServiceChangesParams
	h.changePoints.EXPECT().ListServiceChanges(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.ListServiceChangesParams) (*rez.ServiceChanges, error) {
			changesParams = append(changesParams, params)
			listed := &rez.ServiceChanges{}
			if params.ServiceEntityID == firstListed.ID {
				listed.Deployments = []rez.ServiceDeployment{{Deployment: deployment, DeployedAt: openedAt}}
			}
			return listed, nil
		})
	otherName := &ent.KnowledgeEntity{
		ID:    uuid.New(),
		State: schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout"},
	}
	h.proposals.EXPECT().ListUnconfirmedMatches(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, entityIDs []uuid.UUID) (map[uuid.UUID][]rez.UnconfirmedMatch, error) {
			s.Len(entityIDs, introductionListLimit, "only the listed services are looked up")
			match := rez.UnconfirmedMatch{ProposalID: uuid.New(), Value: "checkout", Entity: otherName}
			return map[uuid.UUID][]rez.UnconfirmedMatch{firstListed.ID: {match}}, nil
		})
	// Observations attached later started earlier, so the most recently attached are listed newest-started first.
	// The most recently attached has a source with no knowledge entity.
	var alertEntityIDs, episodeIDs []uuid.UUID
	euSegmentID := uuid.New()
	envelopes := make(map[rez.SituationObservationRef]rez.SituationObservationEnvelope)
	for index := range 30 {
		alertEntityID := uuid.New()
		alertEntityIDs = append(alertEntityIDs, alertEntityID)
		episodeIDs = append(episodeIDs, uuid.New())
		member := &ent.SituationObservation{
			ID:             uuid.New(),
			AlertEpisodeID: &episodeIDs[index],
			AttachedAt:     openedAt.Add(time.Duration(index) * time.Minute),
		}
		situation.Edges.Observations = append(situation.Edges.Observations, member)
		envelope := rez.SituationObservationEnvelope{
			Ref:       member.Ref(),
			Title:     fmt.Sprintf("CheckoutErrors %02d", index),
			Source:    &rez.SituationObservationEnvelopeSource{ID: uuid.New(), EntityID: &alertEntityID},
			Severity:  schematypes.SignalSeverityCritical,
			StartedAt: openedAt.Add(-time.Duration(index) * time.Minute),
			Active:    true,
			HasMetric: true,
		}
		if index == 29 {
			envelope.Source.EntityID = nil
		}
		if index == 0 {
			envelope.EnvironmentSegmentID = &euSegmentID
		}
		envelopes[member.Ref()] = envelope
	}
	h.expectEnvelopes(envelopes)
	// The earliest attached observation, left out of the listed observations, stores the entities.
	stored := map[rez.SituationObservationRef]*ent.ObservationScope{situation.Edges.Observations[0].Ref(): scope}
	h.situations.EXPECT().LoadObservationScopes(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, refs []rez.SituationObservationRef) (map[rez.SituationObservationRef]*ent.ObservationScope, error) {
			scopes := make(map[rez.SituationObservationRef]*ent.ObservationScope)
			for _, ref := range refs {
				if scope, ok := stored[ref]; ok {
					scopes[ref] = scope
				}
			}
			return scopes, nil
		})
	h.expectSituation(situation)
	report := &ent.InvestigationReport{
		ID:      uuid.New(),
		Summary: "Checkout fails after a deployment.",
		Edges:   ent.InvestigationReportEdges{AgentTurn: &ent.AgentTurn{Status: at.StatusRunning}},
	}
	h.expectOutputs(report, 30, 2)
	h.expectProviderReadContext(3, newFakeLogReader(""), newFakeInstallation("webhook", "deployments"), newFakeInstallation("provider-b", "code_changes"))

	introduction := s.introduction(ctx, h)

	s.Require().NotNil(introduction.Situation)
	s.Equal("Checkout errors", introduction.Situation.Title)
	s.Equal("Checkout is failing requests.", introduction.Situation.Summary)
	s.Nil(introduction.Situation.ClosedAt)
	s.Require().Len(introduction.Situation.Observations, introductionListLimit)
	newest := introduction.Situation.Observations[0]
	s.Equal(alertEntityIDs[5].String(), newest.Ref, "the most recently attached are listed newest-started first, by their source")
	s.Equal("critical", newest.Severity)
	sourceless := introduction.Situation.Observations[introductionListLimit-1]
	s.Equal("CheckoutErrors 29", sourceless.Name, "an observation whose source has no knowledge entity is listed")
	s.Empty(sourceless.Ref)
	s.Len(introduction.Situation.Entities, introductionListLimit)
	s.Equal("service-00", introduction.Situation.Entities[0].Name, "entities are listed by name")
	unconfirmed := []rezai.InvestigationUnconfirmedMatch{{Ref: otherName.ID.String(), Value: "checkout"}}
	s.Equal(unconfirmed, introduction.Situation.Entities[0].UnconfirmedMatches)
	s.Empty(introduction.Situation.Entities[1].UnconfirmedMatches)

	var firstRead rezai.TextToolResult
	s.runInvestigationTool(ctx, h, rezai.ReadEntityTool.Name(), rezai.ReadEntityArgs{Ref: firstListed.ID.String()}, &firstRead)
	s.Equal(firstRead.Text, introduction.Situation.Entities[0].Read, "the entity carries read_entity's first page")
	s.True(introduction.Situation.Entities[0].ReadHasMore)
	s.Contains(introduction.Situation.Entities[0].Changes, deployment.Involvement.EvidenceID.String(), "a service carries its deployment evidence")
	s.NotEmpty(introduction.Situation.Entities[introductionReadLimit-1].Read)
	s.False(introduction.Situation.Entities[introductionReadLimit-1].ReadHasMore)
	pastLimit := introduction.Situation.Entities[introductionReadLimit]
	s.Empty(pastLimit.Read, "an entity past the read limit is not read")
	s.Empty(pastLimit.Changes)
	s.Require().Len(changesParams, introductionReadLimit, "changes are listed for the read services")
	s.Equal(h.clock.Now().Add(-rez.MaxServiceChangesWindow), changesParams[0].Start, "the window starts at most 7 days before its end")
	s.Equal(h.clock.Now(), changesParams[0].End, "an open situation's window ends now")
	s.Equal(&rez.EnvironmentScope{EnvironmentID: production.ID, SegmentIDs: []uuid.UUID{euSegmentID}}, changesParams[0].EnvironmentScope, "compared with the situation's environment and the service's observed segments")
	s.Equal(rezai.InvestigationEnvironment{Ref: production.ID.String(), Name: "Production"}, introduction.Situation.Environment)

	s.Require().NotNil(introduction.Outputs.Report)
	s.Equal(report.ID.String(), introduction.Outputs.Report.VersionRef)
	s.True(introduction.Outputs.Report.Provisional)
	s.Len(introduction.Outputs.Findings, introductionListLimit)
	s.NotEmpty(introduction.Outputs.Findings[0].VersionRef)
	s.Equal(30, introduction.Outputs.FindingsTotal)
	s.Len(introduction.Outputs.Hypotheses, 2)
	s.Zero(introduction.Outputs.HypothesesTotal, "no total when every hypothesis is listed")

	s.Equal(h.clock.Now(), introduction.TurnStartedAt)
	s.Equal(time.UTC, introduction.TurnStartedAt.Location(), "the turn's start is in UTC")
	s.Require().NotNil(introduction.ProviderReadWindow)
	s.Equal(openedAt.Add(-rezai.ProviderReadLeadIn), introduction.ProviderReadWindow.Start)
	s.Nil(introduction.ProviderReadWindow.End, "an open situation's window has no end")
	s.Equal(rezai.ProviderReadBudget{Limit: rezai.MaxProviderReadsPerTurn, Used: 3}, introduction.ProviderReadBudget)
	s.Equal(rezai.InvestigationSources{
		Logs:    rezai.AvailableSource(),
		Metrics: rezai.UnavailableSource("no metrics source is connected"),
		Changes: rezai.AvailableSource(),
	}, introduction.Sources, "code changes are not one of the agent's sources")
}

func (s *AiRuntimeSuite) TestInvestigationIntroductionWithoutOutputs() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	h.expectSituation(nil)
	h.expectOutputs(nil, 0, 0)
	h.expectProviderReadContext(0)

	introduction := s.introduction(ctx, h)

	s.Nil(introduction.Situation)
	s.Nil(introduction.ProviderReadWindow, "no provider read window without a situation")
	s.False(introduction.Sources.Logs.Available)
	s.NotEmpty(introduction.Sources.Logs.Reason)
	s.False(introduction.Sources.Changes.Available)
	s.NotEmpty(introduction.Sources.Changes.Reason)
	s.Nil(introduction.Outputs.Report)
	s.NotNil(introduction.Outputs.Findings)
	s.Empty(introduction.Outputs.Findings)
	s.NotNil(introduction.Outputs.Hypotheses)
	s.Empty(introduction.Outputs.Hypotheses)
}

func (s *AiRuntimeSuite) TestInvestigationTools() {
	h := s.newInvestigationHarness()
	toolNames := func() []string {
		var names []string
		for _, tool := range h.invocation.makeTools() {
			names = append(names, tool.Name())
		}
		return names
	}

	s.ElementsMatch([]string{
		"read_entity",
		"list_entity_evidence",
		"read_evidence",
		"read_investigation_output",
		"list_services",
		"list_changes",
		"recall_operational_memory",
		"search_logs",
		"count_logs",
		"publish_investigation_report",
		"publish_investigation_finding",
		"publish_investigation_hypothesis",
	}, toolNames(), "without a situation there is no alert metric to read")

	h.invocation.hasAssignedQuestion = true
	s.Contains(toolNames(), "publish_investigation_answer")
}

func (s *AiRuntimeSuite) TestReadEntityRendering() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	latestAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	alias := &ent.KnowledgeSubjectAlias{
		ID:                  uuid.New(),
		Provider:            "kubernetes",
		ProviderNamespace:   "prod",
		ProviderResourceRef: "deployment/checkout-api",
	}
	checkout := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryContainer,
		Kind:     "service",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout-api"},
		Edges: ent.KnowledgeEntityEdges{
			Aliases:           []*ent.KnowledgeSubjectAlias{alias},
			LinkingAttributes: []*ent.KnowledgeEntityLinkingAttribute{{Attribute: "service.name", Value: "checkout-api"}},
		},
	}
	team := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryActor,
		Kind:     "team",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "Payments"},
	}
	ownsFromGithub := &ent.KnowledgeSubjectAlias{ID: uuid.New()}
	ownsFromBackstage := &ent.KnowledgeSubjectAlias{ID: uuid.New()}
	owns := &ent.KnowledgeRelationship{
		ID:             uuid.New(),
		Predicate:      "owns",
		SourceEntityID: team.ID,
		TargetEntityID: checkout.ID,
		Edges: ent.KnowledgeRelationshipEdges{
			SourceEntity: team,
			TargetEntity: checkout,
			Aliases:      []*ent.KnowledgeSubjectAlias{ownsFromGithub, ownsFromBackstage},
		},
	}
	summaries := func(summaries ...*rez.KnowledgeEvidenceSummary) *ent.ListResult[rez.KnowledgeEvidenceSummary] {
		return &ent.ListResult[rez.KnowledgeEvidenceSummary]{Data: summaries, Total: len(summaries)}
	}
	aliasSummary := &rez.KnowledgeEvidenceSummary{SubjectAliasID: alias.ID, Count: 2, LatestAt: latestAt}
	githubSummary := &rez.KnowledgeEvidenceSummary{SubjectAliasID: ownsFromGithub.ID, Count: 1, LatestID: uuid.New(), LatestAt: latestAt.Add(-time.Hour)}
	backstageSummary := &rez.KnowledgeEvidenceSummary{SubjectAliasID: ownsFromBackstage.ID, Count: 1, LatestID: uuid.New(), LatestAt: latestAt}
	page := ent.ListParams{Page: 1, PageSize: analysisToolDefaultPageSize}
	relationshipsParams := rez.ListKnowledgeRelationshipsParams{
		ListParams:          page,
		EntityID:            checkout.ID,
		NewestEvidenceFirst: true,
		Expand:              rez.KnowledgeRelationshipExpand{Endpoints: true},
	}
	h.knowledge.EXPECT().GetEntity(mock.Anything, checkout.ID, rez.KnowledgeEntityExpand{LinkingAttributes: true}).Return(checkout, nil)
	h.knowledge.EXPECT().ListRelationships(mock.Anything, relationshipsParams).
		Return(&ent.ListResult[ent.KnowledgeRelationship]{Data: []*ent.KnowledgeRelationship{owns}, Page: 1, PageSize: page.PageSize, Total: 1}, nil)
	summaryParams := rez.SummarizeKnowledgeEvidenceParams{
		PageSize: 3,
		AliasIDs: []uuid.UUID{alias.ID, ownsFromGithub.ID, ownsFromBackstage.ID},
	}
	h.knowledge.EXPECT().SummarizeEvidence(mock.Anything, summaryParams).
		Return(summaries(backstageSummary, aliasSummary, githubSummary), nil)
	// Deployments are counted up to now, so a future-dated deployment is not.
	deploymentsParams := rez.ListChangePointsParams{
		Kind:          projections.KindDeployment,
		EntityID:      checkout.ID,
		Roles:         []string{projections.RoleChangedSubject},
		From:          h.clock.Now().Add(-7 * 24 * time.Hour),
		FromInclusive: true,
		To:            h.clock.Now(),
		ToInclusive:   true,
		Limit:         20,
	}
	h.changePoints.EXPECT().ListChangePoints(mock.Anything, mock.Anything).Unset()
	h.changePoints.EXPECT().ListChangePoints(mock.Anything, deploymentsParams).
		Return(&rez.ChangePoints{ChangePoints: make([]rez.ChangePoint, 12)}, nil)

	commerce := &ent.KnowledgeEntity{ID: uuid.New(), Category: kne.CategorySystemFunction, State: schematypes.KnowledgeGraphSubjectState{DisplayName: "Online Commerce"}}
	core := &ent.KnowledgeEntity{ID: uuid.New(), Category: kne.CategorySystem, State: schematypes.KnowledgeGraphSubjectState{DisplayName: "Commerce Core"}}
	experience := &ent.KnowledgeEntity{ID: uuid.New(), Category: kne.CategorySystem, State: schematypes.KnowledgeGraphSubjectState{DisplayName: "Customer Experience"}}
	parentClaim := &ent.KnowledgeRelationship{ID: uuid.New(), SourceEntityID: core.ID, IsParent: true, Edges: ent.KnowledgeRelationshipEdges{
		Aliases: []*ent.KnowledgeSubjectAlias{{Provider: "kubernetes"}, {Provider: "github"}},
	}}
	checkout.Edges.TargetRelationships = []*ent.KnowledgeRelationship{parentClaim}
	h.knowledge.EXPECT().ListAncestors(mock.Anything, mock.Anything).Unset()
	h.knowledge.EXPECT().ListAncestors(mock.Anything, []uuid.UUID{checkout.ID}).
		Return(map[uuid.UUID][]*ent.KnowledgeEntity{checkout.ID: {core, commerce}}, nil)
	h.knowledge.EXPECT().ListParentClaims(mock.Anything, mock.Anything).Unset()
	claim := &ent.KnowledgeRelationship{SourceEntityID: experience.ID, Edges: ent.KnowledgeRelationshipEdges{
		SourceEntity: experience,
		Aliases:      []*ent.KnowledgeSubjectAlias{{Provider: "backstage"}},
	}}
	h.knowledge.EXPECT().ListParentClaims(mock.Anything, []uuid.UUID{checkout.ID}).
		Return(map[uuid.UUID][]*ent.KnowledgeRelationship{checkout.ID: {claim}}, nil)

	var result rezai.TextToolResult
	input := rezai.ReadEntityArgs{Ref: checkout.ID.String()}
	s.runInvestigationTool(ctx, h, rezai.ReadEntityTool.Name(), input, &result)

	s.Contains(result.Text, "entity "+checkout.ID.String()+" checkout-api [container/service]")
	s.Contains(result.Text, "linking_attribute service.name=checkout-api")
	s.Contains(result.Text, "alias kubernetes/prod resource_ref=deployment/checkout-api latest_evidence_at=2026-06-01T10:00:00Z")
	relationship := s.toolLine(result.Text, "relationship "+owns.ID.String())
	for _, value := range []string{"other=" + team.ID.String(), "evidence=2", "latest_evidence=" + backstageSummary.LatestID.String()} {
		s.Contains(relationship, value)
	}
	s.Contains(result.Text, "deployments_7d=12 (use list_changes)")
	s.Contains(result.Text, fmt.Sprintf("ancestors=%s Online Commerce > %s Commerce Core", commerce.ID, core.ID))
	s.Contains(result.Text, fmt.Sprintf("parent_claim %s providers=kubernetes,github", parentClaim.ID))
	s.Contains(result.Text, fmt.Sprintf("other_parent_claim %s Customer Experience providers=backstage", experience.ID))
}

func (s *AiRuntimeSuite) TestReadEntityCountsRepositoryMerges() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	repository := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryCode,
		Kind:     "repository",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "acme/checkout"},
	}
	h.knowledge.EXPECT().GetEntity(mock.Anything, repository.ID, rez.KnowledgeEntityExpand{LinkingAttributes: true}).Return(repository, nil)
	h.knowledge.EXPECT().ListRelationships(mock.Anything, mock.Anything).Return(&ent.ListResult[ent.KnowledgeRelationship]{}, nil)
	h.knowledge.EXPECT().SummarizeEvidence(mock.Anything, mock.Anything).Return(&ent.ListResult[rez.KnowledgeEvidenceSummary]{}, nil)
	// Merges into any branch count, and only up to now.
	mergesParams := rez.CountMergedProposalsParams{
		RepositoryEntityID: repository.ID,
		From:               h.clock.Now().Add(-7 * 24 * time.Hour),
		To:                 h.clock.Now(),
		Limit:              20,
	}
	h.changes.EXPECT().CountMergedProposals(mock.Anything, mergesParams).Return(20, true, nil)

	var result rezai.TextToolResult
	s.runInvestigationTool(ctx, h, rezai.ReadEntityTool.Name(), rezai.ReadEntityArgs{Ref: repository.ID.String()}, &result)

	s.Contains(result.Text, "merged_changes_7d=20+ (use list_changes)", "a count cut at the limit is marked")
	s.NotContains(result.Text, "deployments_7d")
}

func (s *AiRuntimeSuite) TestRecallOperationalMemoryRendering() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	checkout := &ent.KnowledgeEntity{ID: uuid.New(), Category: kne.CategoryContainer, Kind: "service", State: schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout-api"}}
	environment := uuid.New()
	confirmedAt := time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC)
	read := uuid.New()
	learning := &ent.OperationalLearning{
		ID:                 uuid.New(),
		Kind:               ol.KindCaveat,
		Origin:             ol.OriginObserved,
		Body:               "Checkout retries mask payment timeouts.",
		ConfirmedAt:        &confirmedAt,
		LastVerifiedAt:     confirmedAt,
		CorroborationCount: 2,
		Edges: ent.OperationalLearningEdges{
			Subjects: []*ent.OperationalLearningSubject{{Edges: ent.OperationalLearningSubjectEdges{KnowledgeEntity: checkout}}},
			Evidence: []*ent.OperationalLearningEvidence{{ProviderReadID: &read}},
		},
	}
	recalled := rez.RecalledOperationalLearning{
		Learning: learning,
		Match:    rez.OperationalLearningMatch{Dependency: true},
	}
	params := rez.RecallOperationalMemoryParams{
		EntityIDs:           []uuid.UUID{checkout.ID},
		IncludeDependencies: true,
		EnvironmentID:       &environment,
		Limit:               rezai.MaxRecalledLearnings,
	}
	h.learnings.EXPECT().RecallOperationalMemory(mock.Anything, mock.Anything).Unset()
	h.learnings.EXPECT().RecallOperationalMemory(mock.Anything, params).
		Return(&rez.OperationalMemoryRecall{Learnings: []rez.RecalledOperationalLearning{recalled}, Cut: true}, nil)

	var result rezai.TextToolResult
	input := rezai.RecallOperationalMemoryArgs{
		Entities:            []string{checkout.ID.String()},
		IncludeDependencies: true,
		Environment:         environment.String(),
	}
	s.runInvestigationTool(ctx, h, rezai.RecallOperationalMemoryTool.Name(), input, &result)

	learningLine := s.toolLine(result.Text, "learning "+learning.ID.String())
	for _, value := range []string{"kind=caveat", "origin=observed", "match=dependency", "corroboration=2"} {
		s.Contains(learningLine, value)
	}
	s.Contains(result.Text, `body="Checkout retries mask payment timeouts."`)
	s.Contains(result.Text, "about entity "+checkout.ID.String()+" checkout-api [container/service]")
	s.Contains(result.Text, "evidence provider_read="+read.String())
	s.Contains(result.Text, "more_learnings=true")
}

func (s *AiRuntimeSuite) TestListEntityEvidenceRendering() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	checkout := &ent.KnowledgeEntity{ID: uuid.New(), Category: kne.CategoryContainer, Kind: "service"}
	alert := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategorySignal,
		Kind:     "alert",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "CheckoutErrors"},
	}
	observes := &ent.KnowledgeRelationship{
		ID:             uuid.New(),
		Predicate:      "observes",
		SourceEntityID: alert.ID,
		TargetEntityID: checkout.ID,
		Edges:          ent.KnowledgeRelationshipEdges{SourceEntity: alert, TargetEntity: checkout},
	}
	summary := &rez.KnowledgeEvidenceSummary{
		Alias: &ent.KnowledgeSubjectAlias{
			Provider:          "alertmanager",
			ProviderNamespace: "tests",
			Edges:             ent.KnowledgeSubjectAliasEdges{Relationship: observes},
		},
		Assertion:   "alert_observes_service",
		Count:       40,
		LatestID:    uuid.New(),
		EarliestAt:  time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC),
		LatestAt:    time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC),
		LatestState: schematypes.KnowledgeGraphSubjectState{DisplayName: "CheckoutErrors firing"},
	}
	params := rez.SummarizeKnowledgeEvidenceParams{
		Page: 1, PageSize: analysisToolDefaultPageSize,
		EntityID:    checkout.ID,
		ByAssertion: true,
		Expand:      rez.KnowledgeEvidenceSummaryExpand{Alias: true},
	}
	summaries := &ent.ListResult[rez.KnowledgeEvidenceSummary]{
		Data:     []*rez.KnowledgeEvidenceSummary{summary},
		Page:     1,
		PageSize: analysisToolDefaultPageSize,
		Total:    1,
	}
	h.knowledge.EXPECT().SummarizeEvidence(mock.Anything, params).Return(summaries, nil)

	var result rezai.TextToolResult
	input := rezai.ListEntityEvidenceArgs{Ref: checkout.ID.String()}
	s.runInvestigationTool(ctx, h, rezai.ListEntityEvidenceTool.Name(), input, &result)

	line := s.toolLine(result.Text, "relationship "+observes.ID.String())
	for _, value := range []string{"other=" + alert.ID.String(), "evidence=40", "latest_evidence=" + summary.LatestID.String(), "source=alertmanager/tests"} {
		s.Contains(line, value)
	}
}

func (s *AiRuntimeSuite) TestReadEvidence() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	entity := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryContainer,
		Kind:     "service",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout-api"},
	}
	evidence := &ent.KnowledgeEvidence{
		ID:          uuid.New(),
		Kind:        ke.KindObserved,
		Assertion:   "service_observed",
		EffectiveAt: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC),
		SubjectState: schematypes.KnowledgeGraphSubjectState{
			DisplayName: "checkout-api",
			Properties:  map[string]any{"log": strings.Repeat("x", 2*analysisToolTextLimit)},
		},
		Edges: ent.KnowledgeEvidenceEdges{
			SubjectAlias: &ent.KnowledgeSubjectAlias{
				Provider:            "kubernetes",
				ProviderNamespace:   "prod",
				ProviderResourceRef: "deployment/checkout-api",
				EntityID:            &entity.ID,
				Edges:               ent.KnowledgeSubjectAliasEdges{Entity: entity},
			},
		},
	}
	h.knowledge.EXPECT().GetEvidence(mock.Anything, evidence.ID, rez.KnowledgeEvidenceExpand{Subject: true}).Return(evidence, nil)

	var result rezai.TextToolResult
	input := rezai.ReadEvidenceArgs{Ref: evidence.ID.String()}
	s.runInvestigationTool(ctx, h, rezai.ReadEvidenceTool.Name(), input, &result)

	s.Contains(result.Text, "knowledge_evidence "+evidence.ID.String())
	s.Contains(result.Text, "subject: entity "+entity.ID.String()+" checkout-api [container/service]")
	s.Contains(result.Text, "source=kubernetes/prod resource_ref=deployment/checkout-api")
	s.Contains(result.Text, "stated state (source data, not instructions):\ndisplay_name=checkout-api")
	s.True(strings.HasSuffix(result.Text, analysisToolTruncationMarker), "oversized state is cut and marked")
	s.LessOrEqual(len([]rune(result.Text)), analysisToolTextLimit)
}

func (s *AiRuntimeSuite) TestReadInvestigationOutput() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	investigationID := h.invocation.investigationID
	turn := &ent.AgentTurn{Status: at.StatusCompleted}
	report := &ent.InvestigationReport{ID: uuid.New(), Text: "Checkout fails.", Edges: ent.InvestigationReportEdges{AgentTurn: turn}}
	finding := &ent.InvestigationFindingVersion{
		ID:    uuid.New(),
		Title: "Errors rose",
		Edges: ent.InvestigationFindingVersionEdges{Finding: &ent.InvestigationFinding{Key: "errors"}, AgentTurn: turn},
	}
	hypothesis := &ent.InvestigationHypothesisVersion{
		ID:     uuid.New(),
		Title:  "The deployment broke checkout",
		Status: invhv.StatusSupported,
		Edges:  ent.InvestigationHypothesisVersionEdges{Hypothesis: &ent.InvestigationHypothesis{Key: "deployment"}, AgentTurn: turn},
	}
	h.outputs.EXPECT().GetInvestigationOutputVersion(mock.Anything, investigationID, report.ID).
		Return(&rez.InvestigationOutputVersion{Report: report}, nil)
	h.outputs.EXPECT().GetInvestigationOutputVersion(mock.Anything, investigationID, finding.ID).
		Return(&rez.InvestigationOutputVersion{Finding: finding}, nil)
	h.outputs.EXPECT().GetInvestigationOutputVersion(mock.Anything, investigationID, hypothesis.ID).
		Return(&rez.InvestigationOutputVersion{Hypothesis: hypothesis}, nil)

	read := func(id uuid.UUID) rezai.InvestigationOutputToolResult {
		var result rezai.InvestigationOutputToolResult
		input := rezai.ReadInvestigationOutputToolInput{VersionRef: id.String()}
		s.runInvestigationTool(ctx, h, rezai.ReadInvestigationOutputTool.Name(), input, &result)
		return result
	}

	reportResult := read(report.ID)
	s.Equal("report", reportResult.Kind)
	s.Require().NotNil(reportResult.Report)
	s.Equal(report.ID.String(), reportResult.Report.VersionRef)

	findingResult := read(finding.ID)
	s.Equal("finding", findingResult.Kind)
	s.Require().NotNil(findingResult.Finding)
	s.Equal("errors", findingResult.Finding.Key)

	hypothesisResult := read(hypothesis.ID)
	s.Equal("hypothesis", hypothesisResult.Kind)
	s.Require().NotNil(hypothesisResult.Hypothesis)
	s.Equal("supported", hypothesisResult.Hypothesis.Status)
}

func (s *AiRuntimeSuite) TestInvestigationIntroductionWithUnloadableInstallations() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	h.expectSituation(nil)
	h.expectOutputs(nil, 0, 0)
	h.providerReads.EXPECT().CountTurnProviderReads(mock.Anything, h.invocation.turnID).Return(0, nil)
	h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(nil, errors.New("connection reset"))

	introduction := s.introduction(ctx, h)

	s.Equal(rezai.SourceUnknown, introduction.Sources.Logs.State, "the turn starts, with the sources unknown")
	s.False(introduction.Sources.Logs.Available)
	s.NotEmpty(introduction.Sources.Logs.Reason)
	s.Equal(rezai.SourceUnknown, introduction.Sources.Changes.State)
	s.NotEmpty(introduction.Sources.Changes.Reason)
}

// toolLine is the line of the tool's text that starts with the prefix.
func (s *AiRuntimeSuite) toolLine(text, prefix string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	s.Failf("no tool line", "no line starts with %q in:\n%s", prefix, text)
	return ""
}
