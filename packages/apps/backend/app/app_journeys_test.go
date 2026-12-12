package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	at "github.com/rezible/rezible/ent/agentturn"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/situation"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	usr "github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/ent/userauthsession"
	wch "github.com/rezible/rezible/ent/watch"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/internal/db/evals"
	demoprovider "github.com/rezible/rezible/internal/integrations/demo"
	"github.com/rezible/rezible/internal/mcp"
	"github.com/rezible/rezible/internal/postgres/migrations"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
	"github.com/rezible/rezible/pkg/watches"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// TestAgentAccessTokenReachesOnlyMCP creates a token through the session API, uses it over MCP, and revokes it.
func (s *BackendSuite) TestAgentAccessTokenReachesOnlyMCP() {
	ah := s.newAppHarness(appTestOptions{})
	_, coder := ah.NewIdentity("Coder")
	requestCtx := s.T().Context()
	endpoints := ah.agentEndpoints()
	created := ah.agentToken(coder)
	unused := ah.agentToken(coder)
	secret := created.Secret

	s.Equal(http.StatusForbidden, endpoints.get(requestCtx, secret, oapiv1.VersionPrefix+"/user_session"), "a token reaches no session operation")
	result, callErr := endpoints.callTool(requestCtx, secret, mcp.ToolSearchOperationalMemory, map[string]any{"query": "cache"})
	s.Require().NoError(callErr)
	s.False(result.IsError, "%+v", result.Content)
	unknown, unknownErr := endpoints.callTool(requestCtx, secret, mcp.ToolSearchOperationalMemory, map[string]any{"services": []string{"nothing-api"}})
	s.Require().NoError(unknownErr)
	s.True(unknown.IsError, "an unknown service is a tool error")
	s.Equal(map[string]any{"code": "not_found", "message": unknown.Content[0].(*sdkmcp.TextContent).Text}, unknown.StructuredContent, "a tool error carries its code")

	summary, summaryErr := endpoints.callTool(requestCtx, secret, mcp.ToolGetSituationSummary, map[string]any{"situation_ref_or_service": "SIT-999999"})
	s.Require().NoError(summaryErr)
	s.True(summary.IsError, "an unknown situation is a tool error")
	s.Equal("not_found", summary.StructuredContent.(map[string]any)["code"], "the token reaches the situation summary tool")

	list := ah.API(coder).Operation[oapiv1.ListAgentAccessTokensRequest, oapiv1.ListAgentAccessTokensResponse](oapiv1.ListAgentAccessTokens)
	lastUsed := map[uuid.UUID]*time.Time{}
	for _, token := range list.Call(requestCtx, oapiv1.ListAgentAccessTokensRequest{}).Body.Data {
		lastUsed[token.Id] = token.Attributes.LastUsedAt
	}
	s.NotNil(lastUsed[created.Token.Id], "the token used is marked used")
	s.Nil(lastUsed[unused.Token.Id], "another token of the user is not")

	missing, missingErr := endpoints.callTool(requestCtx, secret, mcp.ToolGetSituationSummary, map[string]any{})
	if missingErr == nil { // TODO: this might not be nil depending on the mcp server
		s.True(missing.IsError, "the situation is required")
	}

	invalid, invalidErr := endpoints.callTool(requestCtx, secret, mcp.ToolSearchOperationalMemory, map[string]any{"services": 5})
	if invalidErr == nil { // TODO: this might not be nil depending on the mcp server
		s.True(invalid.IsError, "arguments of the wrong type are rejected")
	}

	revoke := ah.API(coder).Operation[oapiv1.RevokeAgentAccessTokenRequest, oapiv1.RevokeAgentAccessTokenResponse](oapiv1.RevokeAgentAccessToken)
	revoke.Call(requestCtx, oapiv1.RevokeAgentAccessTokenRequest{Id: created.Token.Id})

	_, revokedErr := endpoints.callTool(requestCtx, secret, mcp.ToolSearchOperationalMemory, map[string]any{"query": "cache"})
	s.Error(revokedErr, "MCP rejects the revoked token")
}

// TestLearningExtractorScenarioRunsWithoutAProvider runs a learning extractor scenario through the evaluation
// harness against a model that records one decision from the evidence it is given: the setup, the run's start,
// the recording and the checks all run as the evals command runs them.
func (s *BackendSuite) TestLearningExtractorScenarioRunsWithoutAProvider() {
	ah := s.newAppHarness(appTestOptions{ModelAction: learningExtractorModel, Evaluation: true})
	service, serviceErr := ah.app.invoke[*evals.AgentEvalService]()
	s.Require().NoError(serviceErr)

	result, runErr := service.Run(s.T().Context(), "learning-new", 1)
	s.Require().NoError(runErr)
	s.Require().Len(result.Repetitions, 1)
	repetition := result.Repetitions[0]
	s.Require().Nil(repetition.Error, "the scenario runs to its checks")
	for _, check := range repetition.Checks {
		s.True(check.Passed, "%s: %s", check.ID, check.Summary)
	}
	outputs, isExtraction := repetition.Outputs.(evals.LearningExtractionRecords)
	s.Require().True(isExtraction)
	s.Require().Len(outputs.Decisions, 1)
	s.Len(outputs.Decisions[0].Citations, 1, "the repetition keeps what the decision cites")
}

// learningExtractorModel records a verified resolution about checkout-api citing the situation, the observation
// of the scenario's stated outcome, then stops.
func learningExtractorModel(_ context.Context, request *ai.ModelRequest, _ any, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
	call := &ai.ToolRequest{Name: rezai.RecordLearningDecisionsTool.Name(), Ref: "decisions-1"}
	if hasToolResponse(request, call) {
		return &ai.ModelResponse{Message: ai.NewModelTextMessage("Recorded."), FinishReason: ai.FinishReasonStop}, nil
	}
	introduction, introErr := taggedIntroduction[rezai.LearningExtractionIntroduction](request, "learning-extraction")
	if introErr != nil {
		return nil, introErr
	}
	if introduction == nil || len(introduction.Situations) != 1 {
		return nil, fmt.Errorf("introduction %+v, want one situation", introduction)
	}
	sit := introduction.Situations[0]
	entity := slices.IndexFunc(sit.Entities, func(entity rezai.LearningExtractionEntity) bool { return entity.Name == "checkout-api" })
	if entity < 0 {
		return nil, fmt.Errorf("situation entities %+v, want checkout-api", sit.Entities)
	}
	call.Input = rezai.RecordLearningDecisionsArgs{Decisions: []rezai.LearningDecisionInput{{
		Action:       "new",
		Kind:         "verified_resolution",
		Origin:       "inferred",
		Body:         "Rolling checkout-api back to its previous release ended the error spike that followed its deployment.",
		Subjects:     []string{sit.Entities[entity].Ref},
		EvidenceRefs: []string{sit.Ref},
	}}}
	if !slices.ContainsFunc(request.Tools, func(tool *ai.ToolDefinition) bool { return tool.Name == call.Name }) {
		return nil, fmt.Errorf("tool %s is not offered", call.Name)
	}
	return &ai.ModelResponse{Message: ai.NewModelMessage(ai.NewToolRequestPart(call))}, nil
}

func (s *BackendSuite) TestIngestAndQuery() {
	ah := s.newAppHarness(appTestOptions{})
	ctx, owner := ah.NewIdentity("Provider owner")

	eventUser := projections.UserEventAttributes{
		Name:     "Alice",
		Email:    "alice@example.com",
		ChatId:   "UALICE",
		Timezone: "Australia/Perth",
	}
	event, eventErr := demoprovider.MakeUserProviderEvent(eventUser)
	s.Require().NoError(eventErr, "make demo user event")

	pipeline, pipelineErr := ah.app.invoke[rez.ProviderEventPipelineService]()
	s.Require().NoError(pipelineErr, "resolve provider pipeline")

	// Queue the delivery and settle the real process and projection workers.
	s.Require().NoError(pipeline.Ingest(ctx, event), "ingest demo user delivery")
	ah.Settle(ctx)

	queryUser := ah.Client(ctx).User.Query().Where(usr.Email(eventUser.Email))
	projectedUser, userErr := queryUser.Only(ctx)
	s.Require().NoError(userErr, "read projected event user")

	// Query the projected user through the registered, authenticated v1 operation.
	getUser := ah.API(owner).Operation[oapiv1.GetUserRequest, oapiv1.GetUserResponse](oapiv1.GetUser)
	userRequest := oapiv1.GetUserRequest{Id: projectedUser.ID}
	userResponse := getUser.Call(s.T().Context(), userRequest)
	s.Equal("Alice", userResponse.Body.Data.Attributes.Name)
	s.Equal("alice@example.com", userResponse.Body.Data.Attributes.Email)

	// The same endpoint requires a session when called through the full server.
	anonymousGetUser := ah.api.Operation[oapiv1.GetUserRequest, oapiv1.GetUserResponse](oapiv1.GetUser)
	anonymousGetUser.ExpectStatus(s.T().Context(), userRequest, http.StatusUnauthorized)
}

const (
	investigationEntityName  = "Checkout"
	investigationReportText  = "Checkout errors need investigation."
	investigationQuestion    = "What should we check next?"
	investigationAnswerTitle = "Next check"
	investigationAnswerBody  = "Check the checkout error rate."
)

// TestInvestigation raises the situation an ingested alert started, lets its first turn publish a report through
// the real tool, then asks a follow-up question whose turn publishes the answer.
func (s *BackendSuite) TestInvestigation() {
	// The application reads the global tracer provider as it is built.
	spans := tracetest.NewSpanRecorder()
	previousProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	s.T().Cleanup(func() { otel.SetTracerProvider(previousProvider) })
	ah := s.newAppHarness(appTestOptions{ModelAction: investigationModel})
	ctx, alice := ah.NewIdentity("Alice")
	api := ah.API(alice)
	requestCtx := s.T().Context()

	// The firing alert starts a candidate about the Checkout service.
	ah.IngestNow(ctx, s.demoAlertEvent(ctx, ah, "checkout-errors", ah.clock.Now(), ah.clock.Now(), false))
	listSituations := api.Operation[oapiv1.ListSituationsRequest, oapiv1.ListSituationsResponse](oapiv1.ListSituations)
	candidates := listSituations.Call(requestCtx, oapiv1.ListSituationsRequest{}).Body.Data
	s.Require().Len(candidates, 1)
	situationID := candidates[0].Id

	// Raising starts the investigation, whose first turn publishes the report.
	raise := api.Operation[oapiv1.RaiseSituationRequest, oapiv1.RaiseSituationResponse](oapiv1.RaiseSituation)
	raised := raise.Call(requestCtx, oapiv1.RaiseSituationRequest{Id: situationID})
	s.Require().NotNil(raised.Body.Data.Attributes.InvestigationId)
	investigationID := *raised.Body.Data.Attributes.InvestigationId
	ah.Settle(ctx)

	getReport := api.Operation[
		oapiv1.GetInvestigationReportRequest,
		oapiv1.GetInvestigationReportResponse,
	](oapiv1.GetInvestigationReport)
	reportRequest := oapiv1.GetInvestigationReportRequest{Id: investigationID, Selection: "completed"}
	reportResponse := getReport.Call(requestCtx, reportRequest)
	s.Require().NotNil(reportResponse.Body.Data)
	report := reportResponse.Body.Data.Attributes
	s.Equal(investigationReportText, report.Text)
	s.Equal(string(at.StatusCompleted), report.TurnStatus)

	// A follow-up question gets its own turn, which publishes the answer to it.
	submitInput := api.Operation[
		oapiv1.SubmitInvestigationUserInputRequest,
		oapiv1.SubmitInvestigationUserInputResponse,
	](oapiv1.SubmitInvestigationUserInput)
	questionRequest := oapiv1.SubmitInvestigationUserInputRequest{Id: investigationID}
	questionRequest.Body.Text = investigationQuestion
	questionRequest.Body.SubmissionKey = "follow-up-1"
	inputID := submitInput.Call(requestCtx, questionRequest).Body.Data.Id
	ah.Settle(ctx)

	listFindings := api.Operation[
		oapiv1.ListInvestigationFindingsRequest,
		oapiv1.ListInvestigationFindingsResponse,
	](oapiv1.ListInvestigationFindings)
	findings := listFindings.Call(requestCtx, oapiv1.ListInvestigationFindingsRequest{Id: investigationID}).Body.Data
	s.Require().Len(findings, 1)
	answer := findings[0]
	s.Equal(investigationAnswerTitle, answer.Attributes.Title)
	s.Equal(investigationAnswerBody, answer.Attributes.Body)
	s.Equal(&inputID, answer.Attributes.UserInputId)

	listInputs := api.Operation[
		oapiv1.ListInvestigationUserInputsRequest,
		oapiv1.ListInvestigationUserInputsResponse,
	](oapiv1.ListInvestigationUserInputs)
	inputs := listInputs.Call(requestCtx, oapiv1.ListInvestigationUserInputsRequest{Id: investigationID}).Body.Data
	s.Require().Len(inputs, 1)
	s.Equal(&answer.Id, inputs[0].Attributes.AnswerVersionId)

	s.requireTurnTraced(spans, answer.Attributes.AgentTurnId, situationID)
}

// requireTurnTraced requires the turn's agent.turn span to name the situation and Genkit's spans to nest
// beneath it.
func (s *BackendSuite) requireTurnTraced(spans *tracetest.SpanRecorder, turnID, situationID uuid.UUID) {
	s.T().Helper()
	var turn sdktrace.ReadOnlySpan
	byID := make(map[trace.SpanID]sdktrace.ReadOnlySpan)
	for _, span := range spans.Ended() {
		byID[span.SpanContext().SpanID()] = span
		if span.Name() == "agent.turn" && slices.Contains(span.Attributes(), attribute.String("agent_turn_id", turnID.String())) {
			turn = span
		}
	}
	s.Require().NotNil(turn, "agent.turn span")
	s.Subset(turn.Attributes(), []attribute.KeyValue{
		attribute.String("situation_id", situationID.String()),
		attribute.String("outcome", "completed"),
	})

	// ancestors returns span's recorded ancestors within its trace, nearest first.
	ancestors := func(span sdktrace.ReadOnlySpan) []sdktrace.ReadOnlySpan {
		var found []sdktrace.ReadOnlySpan
		for parent, known := byID[span.Parent().SpanID()]; known && span.Parent().IsValid(); parent, known = byID[span.Parent().SpanID()] {
			found = append(found, parent)
			span = parent
		}
		return found
	}

	hasGenkitChild := false
	for _, span := range spans.Ended() {
		if span.InstrumentationScope().Name == "genkit-genai" && slices.Contains(ancestors(span), turn) {
			hasGenkitChild = true
			break
		}
	}
	s.True(hasGenkitChild, "Genkit's spans nest beneath the turn")
	// A job's work span linking to the span that inserted it is the job service's: see its
	// TestWorkSpanLinksToInsertingTrace.
}

// investigationModel answers each request from its contents. It requires the introduction to name the ingested
// alert's service. A turn with the follow-up question publishes the answer; any other turn publishes the report.
// Once the turn's tool result is in the request, it stops.
func investigationModel(_ context.Context, request *ai.ModelRequest, _ any, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
	sit, situationErr := introducedSituation(request)
	if situationErr != nil {
		return nil, situationErr
	}
	if sit == nil || !slices.ContainsFunc(sit.Entities, func(entity rezai.InvestigationEntity) bool {
		return entity.Name == investigationEntityName
	}) {
		return nil, fmt.Errorf("introduction situation=%+v, want one with the %s entity", sit, investigationEntityName)
	}

	call := &ai.ToolRequest{
		Name: rezai.PublishInvestigationReportTool.Name(),
		Ref:  "report-1",
		Input: rezai.PublishInvestigationReportToolInput{
			Text:         investigationReportText,
			EvidenceRefs: []string{},
			NextChecks:   []rezai.InvestigationNextCheck{},
		},
	}
	if hasUserQuestion(request, investigationQuestion) {
		call = &ai.ToolRequest{
			Name: rezai.PublishInvestigationAnswerTool.Name(),
			Ref:  "answer-1",
			Input: rezai.PublishInvestigationAnswerToolInput{
				Title:        investigationAnswerTitle,
				Body:         investigationAnswerBody,
				EvidenceRefs: []string{},
			},
		}
	}
	if hasToolResponse(request, call) {
		return &ai.ModelResponse{
			Message:      ai.NewModelTextMessage("Recorded."),
			FinishReason: ai.FinishReasonStop,
		}, nil
	}
	if !slices.ContainsFunc(request.Tools, func(tool *ai.ToolDefinition) bool { return tool.Name == call.Name }) {
		return nil, fmt.Errorf("tool %s is not offered", call.Name)
	}
	return &ai.ModelResponse{Message: ai.NewModelMessage(ai.NewToolRequestPart(call))}, nil
}

// introducedSituation reads the situation from the introduction the agent injects into the system message.
func introducedSituation(request *ai.ModelRequest) (*rezai.InvestigationSituation, error) {
	for _, message := range request.Messages {
		for _, part := range message.Content {
			if marked, _ := part.Metadata["investigation-introduction"].(bool); !marked {
				continue
			}
			encoded := strings.TrimSuffix(strings.TrimPrefix(part.Text, "<investigation-introduction>\n"), "\n</investigation-introduction>")
			var introduction rezai.InvestigationAgentIntroduction
			if decodeErr := json.Unmarshal([]byte(encoded), &introduction); decodeErr != nil {
				return nil, fmt.Errorf("decode introduction: %w", decodeErr)
			}
			return introduction.Situation, nil
		}
	}
	return nil, fmt.Errorf("introduction absent from model request")
}

func hasUserQuestion(request *ai.ModelRequest, question string) bool {
	return slices.ContainsFunc(request.Messages, func(message *ai.Message) bool {
		return message.Role == ai.RoleUser && strings.Contains(message.Text(), question)
	})
}

func hasToolResponse(request *ai.ModelRequest, call *ai.ToolRequest) bool {
	return slices.ContainsFunc(request.Messages, func(message *ai.Message) bool {
		return slices.ContainsFunc(message.Content, func(part *ai.Part) bool {
			return part.ToolResponse != nil && part.ToolResponse.Name == call.Name && part.ToolResponse.Ref == call.Ref
		})
	})
}

// deploymentRegressionIntegrationName names the stub installation that reads the scenario's watch metrics and posts
// its notices.
const deploymentRegressionIntegrationName = "release-gate"

// deploymentRegressionIntegration is a metrics and chat provider: its installation reads scripted watch buckets and
// accepts the notices it is asked to post.
type deploymentRegressionIntegration struct {
	stubIntegration
	installation *deploymentRegressionInstallation
}

func (i *deploymentRegressionIntegration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	i.installation.setIntegration(intg)
	return i.installation, nil
}

// deploymentRegressionInstallation answers bucket reads from rate and accepts every notice.
type deploymentRegressionInstallation struct {
	// rate is the error rate of the bucket starting at the time, over 1000 requests.
	rate func(start time.Time) float64

	mu   sync.Mutex
	intg *ent.Integration
}

var (
	_ integrations.WatchMetricReader     = (*deploymentRegressionInstallation)(nil)
	_ integrations.SituationNoticeSender = (*deploymentRegressionInstallation)(nil)
)

func (r *deploymentRegressionInstallation) setIntegration(intg *ent.Integration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.intg = intg
}

func (r *deploymentRegressionInstallation) Integration() *ent.Integration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.intg
}

func (r *deploymentRegressionInstallation) Config() rez.IntegrationInstallationConfig { return nil }
func (r *deploymentRegressionInstallation) Capabilities() []string {
	return []string{integrations.CapabilityWatchMetrics}
}

func (r *deploymentRegressionInstallation) WatchDatasource() (string, error) {
	return "scripted:metrics", nil
}

func (r *deploymentRegressionInstallation) VerifyWatchMetric(_ context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	result := schematypes.WatchVerification{CheckedAt: params.End, Datasource: "scripted:metrics", SeriesCount: 1, Requests: 12000, Errors: 120}
	return &integrations.WatchMetricVerification{Result: result}, nil
}

func (r *deploymentRegressionInstallation) ReadWatchBuckets(_ context.Context, params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	result := &integrations.WatchBucketReadResult{
		RequestRead: &integrations.ReadRecord{Query: "requests", Start: params.Start, End: params.End},
		ErrorRead:   &integrations.ReadRecord{Query: "errors", Start: params.Start, End: params.End},
	}
	for start := params.Start; start.Before(params.End); start = start.Add(watches.BucketSize) {
		result.Buckets = append(result.Buckets, integrations.WatchBucketCounts{
			Start: start, End: start.Add(watches.BucketSize), Requests: 1000, Errors: 1000 * r.rate(start),
		})
	}
	return result, nil
}

func (r *deploymentRegressionInstallation) SituationNoticeChannel() string { return "C-releases" }

func (r *deploymentRegressionInstallation) PostSituationNotice(context.Context, string, *integrations.SituationNoticeContent) (string, error) {
	return "message-" + uuid.NewString(), nil
}

func (r *deploymentRegressionInstallation) UpdateSituationNotice(context.Context, string, string, *integrations.SituationNoticeContent) error {
	return nil
}

// SituationNoticeDigest is empty, so every refresh edits the message and shows its current recovery.
func (r *deploymentRegressionInstallation) SituationNoticeDigest(*integrations.SituationNoticeContent) string {
	return ""
}

func (r *deploymentRegressionInstallation) SituationNoticeLink(_ context.Context, _, messageRef string) (string, error) {
	return "https://chat.test/" + messageRef, nil
}

func (r *deploymentRegressionInstallation) ChatChannelName(context.Context, string) (string, error) {
	return "releases", nil
}

// deploymentRegressionModel answers investigation turns with text, and the first learning extraction with a new
// learning about the checkout flags path the rollout changed.
type deploymentRegressionModel struct {
	recorded atomic.Bool
}

const deploymentRegressionLearning = "Checkout flag rollouts raise checkout-api errors until the flag cache refills; the errors ease before they end."

func (m *deploymentRegressionModel) generate(_ context.Context, request *ai.ModelRequest, _ any, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
	stop := &ai.ModelResponse{Message: ai.NewModelTextMessage("Recorded."), FinishReason: ai.FinishReasonStop}
	introduction, introErr := taggedIntroduction[rezai.LearningExtractionIntroduction](request, "learning-extraction")
	if introErr != nil || introduction == nil {
		return stop, introErr
	}
	call := &ai.ToolRequest{Name: rezai.RecordLearningDecisionsTool.Name(), Ref: "release-gate-decisions"}
	if hasToolResponse(request, call) || m.recorded.Load() {
		return stop, nil
	}
	decision, decisionErr := deploymentRegressionDecision(introduction)
	if decisionErr != nil {
		return nil, decisionErr
	}
	call.Input = rezai.RecordLearningDecisionsArgs{Decisions: []rezai.LearningDecisionInput{*decision}}
	m.recorded.Store(true)
	return &ai.ModelResponse{Message: ai.NewModelMessage(ai.NewToolRequestPart(call))}, nil
}

// deploymentRegressionDecision is a new failure pattern about checkout-api, citing the measured outcome's reads.
func deploymentRegressionDecision(introduction *rezai.LearningExtractionIntroduction) (*rezai.LearningDecisionInput, error) {
	var subject string
	for _, entity := range introduction.WatchedScope {
		if entity.Name == "checkout-api" {
			subject = entity.Ref
		}
	}
	for _, sit := range introduction.Situations {
		for _, entity := range sit.Entities {
			if subject == "" && entity.Name == "checkout-api" {
				subject = entity.Ref
			}
		}
	}
	// The outcome's bucket reads and the situation are citable; the outcome itself is not.
	var evidence []string
	for _, outcome := range introduction.Outcomes {
		for _, bucket := range outcome.Buckets {
			if bucket.ProviderReadRef != "" && !slices.Contains(evidence, bucket.ProviderReadRef) {
				evidence = append(evidence, bucket.ProviderReadRef)
			}
		}
	}
	for _, sit := range introduction.Situations {
		evidence = append(evidence, sit.Ref)
	}
	if subject == "" || len(evidence) == 0 {
		return nil, fmt.Errorf("introduction %+v names no checkout-api or evidence", introduction)
	}
	return &rezai.LearningDecisionInput{
		Action:                  "new",
		Kind:                    "failure_pattern",
		Origin:                  "observed",
		Body:                    deploymentRegressionLearning,
		ApplicabilityConditions: "a change touches services/checkout/flags",
		Subjects:                []string{subject},
		EvidenceRefs:            evidence,
	}, nil
}

// deploymentRegression drives the scenario's provider deliveries.
type deploymentRegression struct {
	s       *BackendSuite
	ah      *appHarness
	ctx     context.Context
	webhook string
}

// deliverDeployment posts a succeeded deployment of checkout-api, started four minutes before it finished, to the
// deployment webhook, as a CI system does.
func (g *deploymentRegression) deliverDeployment(id, sha string, finishedAt time.Time) {
	report := map[string]any{
		"id":          id,
		"service":     "checkout-api",
		"environment": "production",
		"status":      projections.DeploymentStatusSucceeded,
		"repository":  "acme/monorepo",
		"sha":         sha,
		"version":     id,
		"started_at":  finishedAt.Add(-4 * time.Minute).Format(time.RFC3339),
		"finished_at": finishedAt.Format(time.RFC3339),
	}
	body, encodeErr := json.Marshal(report)
	g.s.Require().NoError(encodeErr)
	request, requestErr := http.NewRequestWithContext(g.s.T().Context(), http.MethodPost, g.webhook, bytes.NewReader(body))
	g.s.Require().NoError(requestErr)
	request.Header.Set("Content-Type", "application/json")
	response, responseErr := http.DefaultClient.Do(request)
	g.s.Require().NoError(responseErr)
	defer response.Body.Close()
	g.s.Require().Equal(http.StatusNoContent, response.StatusCode, "deployment %s", id)
	g.ah.Settle(g.ctx)
}

// advance moves the clock in bucket-sized steps to the time, settling the work each step makes due.
func (g *deploymentRegression) advance(until time.Time) {
	for g.ah.clock.Now().Before(until) {
		step := min(watches.BucketSize, until.Sub(g.ah.clock.Now()))
		g.ah.clock.Advance(step)
		g.ah.Settle(g.ctx)
	}
}

// TestDeploymentRegressionToLearning replays a deployment regression: a deployment is ingested, its watch finds
// a regression that opens a situation, the situation recovers, and the outcome produces a learning. Metrics, chat and the model are stubs; deliveries and every step after them run through
// the application.
func (s *BackendSuite) TestDeploymentRegressionToLearning() {
	base := time.Now().UTC().Truncate(time.Minute)
	// The watched deployment finishes after the shadow review below; its errors rise from its start to the end of
	// the evaluation window.
	var deployedAt time.Time
	installation := &deploymentRegressionInstallation{rate: func(start time.Time) float64 {
		if !deployedAt.IsZero() && !start.Before(deployedAt.Add(-4*time.Minute)) && start.Before(deployedAt.Add(watches.EvaluationWindow)) {
			return 0.08
		}
		return 0.01
	}}
	model := &deploymentRegressionModel{}
	gateDefinition := &deploymentRegressionIntegration{
		stubIntegration: stubIntegration{
			name:         deploymentRegressionIntegrationName,
			displayName:  "Release gate",
			capabilities: []string{integrations.CapabilityWatchMetrics},
		},
		installation: installation,
	}
	ah := s.newAppHarness(appTestOptions{
		ModelAction:  model.generate,
		Integrations: []rez.IntegrationDefinition{gateDefinition},
	})
	ah.clock.Set(base)
	ctx, coder := ah.NewIdentity("Coder")
	client := ah.Client(ctx)
	endpoints := ah.agentEndpoints()
	tenantID, _ := execution.GetContext(ctx).TenantID()
	admin := execution.NewUserContext(s.T().Context(), &ent.UserAuthSession{UserID: coder.Session.UserID, TenantID: tenantID, Role: userauthsession.RoleAdmin})

	createStub := client.Integration.Create().
		SetProvider(deploymentRegressionIntegrationName).
		SetName(deploymentRegressionIntegrationName).
		SetDisplayName("Release gate").
		SetProviderInstallationRef(uuid.NewString()).
		SetInstallationConfig([]byte(`{}`))
	stub, stubErr := createStub.Save(ctx)
	s.Require().NoError(stubErr)
	token, tokenHash, tokenErr := integrations.NewWebhookToken()
	s.Require().NoError(tokenErr)
	createWebhook := client.Integration.Create().
		SetProvider("webhook").
		SetName("webhook").
		SetDisplayName("Deployments").
		SetProviderInstallationRef(uuid.NewString()).
		SetInstallationConfig([]byte(`{"preset":"deployment"}`)).
		SetWebhookTokenHash(tokenHash)
	s.Require().NoError(createWebhook.Exec(ctx))
	gate := &deploymentRegression{s: s, ah: ah, ctx: ctx, webhook: endpoints.base + "/webhooks/webhook/" + token}

	// An earlier deployment makes checkout-api known, and its watch definition is created in shadow mode.
	setupAt := base.Add(-3 * time.Hour)
	gate.deliverDeployment("checkout-api-100", fmt.Sprintf("%040x", 100), setupAt)
	checkout, checkoutErr := client.KnowledgeEntity.Query().
		Where(kne.Kind("service")).
		All(ctx)
	s.Require().NoError(checkoutErr)
	checkoutID := uuid.Nil
	for _, entity := range checkout {
		if entity.State.DisplayName == "checkout-api" {
			checkoutID = entity.ID
		}
	}
	s.Require().NotEqual(uuid.Nil, checkoutID, "the deployment recorded checkout-api")
	definitionService, definitionServiceErr := ah.app.invoke[rez.AutoWatchDefinitionService]()
	s.Require().NoError(definitionServiceErr)
	productionID := s.ProductionEnvironmentID(ctx, ah.database)
	definitionParams := rez.CreateAutoWatchDefinitionParams{
		Title: "Checkout API error rate",
		Scope: rez.WatchScopeParams{EnvironmentID: &productionID, EntityID: &checkoutID},
		Check: schematypes.WatchCheckConfig{
			Kind: schematypes.WatchCheckProviderRead,
			ProviderRead: &schematypes.WatchProviderReadCheck{
				IntegrationID: stub.ID,
				Read:          schematypes.WatchReadErrorRatio,
				ErrorRatio: &schematypes.WatchErrorRatioRead{
					RequestMetric:   "http_requests_total",
					ServiceMatchers: []schematypes.WatchLabelMatcher{{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: "checkout-api"}},
					Errors: schematypes.WatchErrorDefinition{
						Kind:          schematypes.WatchErrorLabelMatch,
						ErrorMatchers: []schematypes.WatchLabelMatcher{{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."}},
					},
				},
			},
		},
	}
	definition, definitionErr := definitionService.CreateAutoWatchDefinition(admin, definitionParams)
	s.Require().NoError(definitionErr)

	// A shadow watch of the next deployment is reviewed before notices are enabled.
	gate.deliverDeployment("checkout-api-101", fmt.Sprintf("%040x", 101), base)
	gate.advance(watches.BucketDue(base.Add(watches.EvaluationWindow - watches.BucketSize)))
	_, modeErr := definitionService.SetAutoWatchDefinitionMode(admin, definition.ID, awd.ModeNoticesEnabled)
	s.Require().NoError(modeErr)

	// A pull request changing the checkout flags merges before the watched deployment.
	ah.ingestPullRequest(ctx, "release-gate-github", pullRequestState{
		Number:   31,
		Title:    "Checkout change 31",
		MergedAt: ah.clock.Now().Add(-3 * time.Minute),
		Files:    []string{"services/checkout/flags/rollout.go"},
	})
	deployedAt = ah.clock.Now()
	gate.deliverDeployment("checkout-api-102", fmt.Sprintf("%040x", 102), deployedAt)
	details, detailsErr := client.DeploymentChangeDetails.Query().
		Where(dcd.RevisionSha(fmt.Sprintf("%040x", 102))).
		Only(ctx)
	s.Require().NoError(detailsErr)
	watch, watchErr := client.Watch.Query().
		Where(wch.ChangePointID(details.ChangePointID)).
		Only(ctx)
	s.Require().NoError(watchErr)

	// The regression opens a situation.
	gate.advance(watches.BucketDue(deployedAt.Add(watches.EvaluationWindow - watches.BucketSize)))
	finding, findingErr := client.WatchFinding.Query().Where(wfd.WatchID(watch.ID)).Only(ctx)
	s.Require().NoError(findingErr)
	situationExists, situationErr := client.Situation.Query().
		Where(situation.HasObservationsWith(sitobs.WatchFindingID(finding.ID))).
		Exist(ctx)
	s.Require().NoError(situationErr)
	s.Require().True(situationExists, "the finding opens a situation")

	// The error rate returns to its baseline after the evaluation, and the situation recovers.
	gate.advance(watches.BucketDue(deployedAt.Add(watches.EvaluationWindow + 2*watches.BucketSize)))
	gate.advance(ah.clock.Now().Add(2 * watches.BucketSize))
	watch, watchErr = client.Watch.Get(ctx, watch.ID)
	s.Require().NoError(watchErr)
	s.Equal(schematypes.WatchStatusRecovered, watch.Status)
	recovered, recoveredErr := client.OutcomeVerification.Query().
		Where(ov.WatchID(watch.ID), ov.RecoveryVerdictEQ(ov.RecoveryVerdictRecovered)).
		Exist(ctx)
	s.Require().NoError(recoveredErr)
	s.True(recovered, "the recovery is recorded as the outcome")

	_, learningErr := client.OperationalLearning.Query().Only(ctx)
	s.Require().NoError(learningErr, "the outcome produced a learning")
}

func (s *BackendSuite) TestSituationDetection() {
	ah := s.newAppHarness(appTestOptions{ModelAction: incidentalInvestigationModel})
	ctx, owner := ah.NewIdentity("Responder")
	requestCtx := s.T().Context()
	api := ah.API(owner)
	listSituations := api.Operation[oapiv1.ListSituationsRequest, oapiv1.ListSituationsResponse](oapiv1.ListSituations)
	sitFn := func() oapiv1.SituationSummary {
		response := listSituations.Call(requestCtx, oapiv1.ListSituationsRequest{})
		s.Require().Len(response.Body.Data, 1)
		return response.Body.Data[0]
	}
	firedAt := ah.clock.Now()
	// deliver ingests a notification of the definition's alert about the checkout service and settles the work
	// it triggers.
	deliver := func(definition string, resolved bool) {
		ah.IngestNow(ctx, s.demoAlertEvent(ctx, ah, definition, firedAt, ah.clock.Now(), resolved))
	}

	// A firing alert about a service starts a candidate.
	deliver("checkout-errors", false)
	candidate := sitFn()
	s.Equal("candidate", candidate.Attributes.Stage)
	s.Equal(1, candidate.Attributes.ObservationCount)

	// A firing alert from a second definition on the same service joins it.
	deliver("checkout-latency", false)
	joined := sitFn()
	s.Equal(candidate.Id, joined.Id)
	s.Equal("candidate", joined.Attributes.Stage)
	s.Equal(2, joined.Attributes.ObservationCount)

	// Once the collection window has passed, its deadline evaluation raises it on breadth.
	ah.clock.Advance(situations.CollectionWindow)
	ah.Settle(ctx)
	raised := sitFn()
	s.Equal("raised", raised.Attributes.Stage)
	getSituation := api.Operation[oapiv1.GetSituationRequest, oapiv1.GetSituationResponse](oapiv1.GetSituation)
	detail := getSituation.Call(requestCtx, oapiv1.GetSituationRequest{PathId: raised.Id.String()}).Body.Data
	s.Require().NotNil(detail.Attributes.LatestJudgment)
	s.Equal([]string{"breadth"}, detail.Attributes.LatestJudgment.CitedReasons)

	// Raising starts an investigation. Settling ran its turns, and any failed attempt would have failed it.
	s.NotNil(raised.Attributes.InvestigationId)

	// Both alerts resolve. Their episodes close after the flap grace, and the situation after the quiet period.
	deliver("checkout-errors", true)
	deliver("checkout-latency", true)
	ah.clock.Advance(s.Config().Alerts.FlapGrace)
	ah.Settle(ctx)
	s.Equal("raised", sitFn().Attributes.Stage, "the quiet period has not passed")

	ah.clock.Advance(situations.SituationQuietPeriod)
	ah.Settle(ctx)
	closed := sitFn()
	s.Equal("closed", closed.Attributes.Stage)
	s.Require().NotNil(closed.Attributes.CloseReason)
	s.Equal("stabilized", *closed.Attributes.CloseReason)
}

// demoAlertEvent is a demo provider notification of the definition's alert about the checkout service, in the
// tenant's production environment. The alert fired at firedAt; a resolved notification ends it when delivered.
func (s *BackendSuite) demoAlertEvent(ctx context.Context, ah *appHarness, definition string, firedAt, deliveredAt time.Time, resolved bool) rez.ProviderEvent {
	productionID := s.ProductionEnvironmentID(ctx, ah.database)
	envScope := rez.EventEnvironmentScope{
		Resolved: &rez.ResolvedEnvironmentScope{
			EnvironmentID: productionID,
			WatchMode:     environment.WatchModeWatched,
		},
	}
	return s.demoServiceAlertEvent("Checkout", definition, envScope, firedAt, deliveredAt, resolved)
}

// demoServiceAlertEvent is a demo provider notification of the definition's alert about the named service.
func (s *BackendSuite) demoServiceAlertEvent(service, definition string, envScope rez.EventEnvironmentScope, firedAt, deliveredAt time.Time, resolved bool) rez.ProviderEvent {
	serviceKey := strings.ToLower(service)
	observed := projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "demo",
			ProviderNamespace: "app-test",
			ResourceRef:       "demo:component:" + serviceKey,
		},
		Category:    kne.CategoryContainer,
		Kind:        "service",
		DisplayName: service,
	}
	state := projections.AlertStateFiring
	if resolved {
		state = projections.AlertStateResolved
	}
	ref := definition + "-" + state
	payload := map[string]any{
		"definition_ref":    definition,
		"title":             definition,
		"state":             state,
		"instance_id":       serviceKey,
		"severity":          "critical",
		"started_at":        firedAt,
		"occurred_at":       deliveredAt,
		"notification_ref":  ref,
		"observed_entities": []projections.EntityObservation{observed},
		"environment_scope": envScope,
	}
	if resolved {
		payload["ended_at"] = deliveredAt
	}
	attributes, encodeErr := json.Marshal(payload)
	s.Require().NoError(encodeErr, "encode demo alert")
	return rez.ProviderEvent{
		Provider:            "demo",
		ProviderNamespace:   "app-test",
		ProviderEventSource: "alerts",
		ProviderEventRef:    ref,
		ReceivedAt:          deliveredAt,
		Attributes:          attributes,
	}
}

// Detection permits incidental investigation turns without scripting investigation outputs.
func incidentalInvestigationModel(context.Context, *ai.ModelRequest, any, ai.ModelStreamCallback) (*ai.ModelResponse, error) {
	return &ai.ModelResponse{
		Message:      ai.NewModelTextMessage("Recorded."),
		FinishReason: ai.FinishReasonStop,
	}, nil
}

type tenantDeletionTestEvent struct{}

func (tenantDeletionTestEvent) MessageName() string { return "test.tenant-deletion.v1" }

// tenantRows counts the tenant's rows in every table with a tenant column, the message outbox among them, and
// its jobs.
func (ah *appHarness) tenantRows(ctx context.Context, tenantID int) map[string]int {
	ah.suite.T().Helper()
	require := ah.suite.Require()
	rows, queryErr := ah.pool.Query(ctx, `SELECT table_name FROM information_schema.columns
		WHERE column_name = 'tenant_id' AND table_schema = current_schema()`)
	require.NoError(queryErr)
	var tables []string
	for rows.Next() {
		var table string
		require.NoError(rows.Scan(&table))
		tables = append(tables, table)
	}
	require.NoError(rows.Err())
	require.NotEmpty(tables)

	counts := make(map[string]int)
	countRows := func(name, query string, arg any) {
		var count int
		require.NoError(ah.pool.QueryRow(ctx, query, arg).Scan(&count), name)
		counts[name] = count
	}
	for _, table := range tables {
		countRows(table, `SELECT count(*) FROM "`+table+`" WHERE tenant_id = $1`, tenantID)
	}
	countRows("jobs", "SELECT count(*) FROM river.river_job WHERE metadata @> $1::jsonb", execution.TenantMetadataFilter(tenantID))
	return counts
}

func (s *BackendSuite) TestTenantDeletionDeletesOnlyItsData() {
	ah := s.newAppHarness(appTestOptions{DebugMode: true, ModelAction: incidentalInvestigationModel})
	ctx := s.T().Context()
	keptCtx, kept := ah.NewIdentity("Kept")
	goneCtx, gone := ah.NewIdentity("Gone")
	s.Require().NoError(seedDemoData(keptCtx, ah.app), "seed the kept tenant")
	s.Require().NoError(seedDemoData(goneCtx, ah.app), "seed the deleted tenant")
	ah.Settle(ctx)

	// A job waiting to run and a message in the outbox. The message is acked, so the forwarder leaves it in
	// place for the deletion to find.
	jobOpts := &river.InsertOpts{ScheduledAt: time.Now().Add(24 * time.Hour)}
	_, insertErr := ah.app.mustInvoke[rez.JobService]().Insert(goneCtx, jobs.ReconcileInvestigation{InvestigationID: uuid.New()}, jobOpts)
	s.Require().NoError(insertErr)
	publishErr := ah.database.WithTx(goneCtx, func(ctx context.Context, _ *ent.Client) error {
		if publishErr := ah.app.mustInvoke[rez.MessageQueue]().Publish(ctx, tenantDeletionTestEvent{}); publishErr != nil {
			return publishErr
		}
		outboxTx, txErr := ent.ExtractPgxTx(ent.TxFromContext(ctx))
		if txErr != nil {
			return txErr
		}
		ackMessages := "UPDATE " + migrations.OutboxTableName + " SET acked = true WHERE " + migrations.OutboxTenantColumn + " = $1"
		_, ackErr := outboxTx.Exec(ctx, ackMessages, gone.Session.TenantID)
		return ackErr
	})
	s.Require().NoError(publishErr)

	// A question and an evidence revision each hold an agent turn by a key that refuses deleting the turn on
	// its own, so the deletion has to pass through them.
	goneClient := ah.Client(goneCtx)
	session, sessionErr := goneClient.AgentSession.Query().First(goneCtx)
	s.Require().NoError(sessionErr)
	investigation, investigationErr := goneClient.Investigation.Query().First(goneCtx)
	s.Require().NoError(investigationErr)
	newTurn := func(sequence int) uuid.UUID {
		createTurn := goneClient.AgentTurn.Create().
			SetAgentSessionID(session.ID).
			SetSequence(sequence).
			SetRiverJobID(0).
			SetStatus(at.StatusCompleted)
		turn, turnErr := createTurn.Save(goneCtx)
		s.Require().NoError(turnErr)
		return turn.ID
	}
	createQuestion := goneClient.InvestigationUserInput.Create().
		SetInvestigationID(investigation.ID).
		SetUserID(gone.Session.UserID).
		SetText("Why did checkout slow down?").
		SetKey("question").
		SetAgentTurnID(newTurn(1000))
	s.Require().NoError(createQuestion.Exec(goneCtx))
	createRevision := goneClient.InvestigationEvidenceRevision.Create().
		SetInvestigationID(investigation.ID).
		SetExplanation("New evidence.").
		SetKey("revision").
		SetAgentTurnID(newTurn(1001))
	s.Require().NoError(createRevision.Exec(goneCtx))

	// A default holds an environment by a key that refuses deleting the environment on its own.
	integration, integrationErr := goneClient.Integration.Query().First(goneCtx)
	s.Require().NoError(integrationErr)
	createEnvironment := goneClient.Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModePassive)
	staging, environmentErr := createEnvironment.Save(goneCtx)
	s.Require().NoError(environmentErr)
	createAlias := goneClient.EnvironmentAlias.Create().
		SetEnvironmentID(staging.ID).
		SetValue("stg")
	s.Require().NoError(createAlias.Exec(goneCtx))
	setDefault := goneClient.Integration.UpdateOneID(integration.ID).SetDefaultEnvironmentID(staging.ID)
	s.Require().NoError(setDefault.Exec(goneCtx))

	keptBefore := ah.tenantRows(ctx, kept.Session.TenantID)
	goneBefore := ah.tenantRows(ctx, gone.Session.TenantID)
	for _, name := range []string{"incidents", "situations", "investigations", "investigation_user_inputs",
		"investigation_evidence_revisions", "agent_turns", "alert_instances", "knowledge_entities",
		"normalized_events", "documents", "integrations", "environments", "environment_alias", "users", "jobs", migrations.OutboxTableName} {
		s.Positive(goneBefore[name], "the deleted tenant has %s", name)
	}

	goneOrg, orgErr := ah.Client(goneCtx).Organization.Query().Only(goneCtx)
	s.Require().NoError(orgErr)
	keptOrg, orgErr := ah.Client(keptCtx).Organization.Query().Only(keptCtx)
	s.Require().NoError(orgErr)

	_, forbiddenErr := ah.app.mustInvoke[rez.TenantService]().DescribeTenant(goneCtx, gone.Session.TenantID)
	s.ErrorIs(forbiddenErr, errs.ErrForbidden, "only the system can describe a tenant")
	_, forbiddenErr = ah.app.mustInvoke[rez.TenantService]().DeleteTenant(goneCtx, gone.Session.TenantID)
	s.ErrorIs(forbiddenErr, errs.ErrForbidden, "only the system can delete a tenant")
	for _, confirm := range []string{"", keptOrg.AuthProviderID} {
		outcome, confirmErr := deleteTenant(ctx, ah.app, gone.Session.TenantID, confirm)
		s.ErrorIs(confirmErr, ErrTenantDeletionUnconfirmed, "confirm %q", confirm)
		s.Require().NotNil(outcome)
		s.Require().NotNil(outcome.Summary)
		s.Equal(goneOrg.AuthProviderID, outcome.Summary.AuthProviderID, "the refusal names the accounts id to confirm with")
		s.Nil(outcome.Deletion)
	}
	s.Equal(goneBefore, ah.tenantRows(ctx, gone.Session.TenantID), "nothing is deleted without confirmation")

	outcome, deleteErr := deleteTenant(ctx, ah.app, gone.Session.TenantID, goneOrg.AuthProviderID)
	s.Require().NoError(deleteErr)
	s.Require().NotNil(outcome.Deletion)

	for name, count := range ah.tenantRows(ctx, gone.Session.TenantID) {
		s.Zero(count, "%s names the deleted tenant", name)
	}
	s.Equal(keptBefore, ah.tenantRows(ctx, kept.Session.TenantID), "the other tenant's data is unchanged")
}
