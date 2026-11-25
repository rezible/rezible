package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	at "github.com/rezible/rezible/ent/agentturn"
	rezai "github.com/rezible/rezible/pkg/ai"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
)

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
	situation, situationErr := introducedSituation(request)
	if situationErr != nil {
		return nil, situationErr
	}
	if situation == nil || !slices.ContainsFunc(situation.Entities, func(entity rezai.InvestigationEntity) bool {
		return entity.Name == investigationEntityName
	}) {
		return nil, fmt.Errorf("introduction situation=%+v, want one with the %s entity", situation, investigationEntityName)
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
