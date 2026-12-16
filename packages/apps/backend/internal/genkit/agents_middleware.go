package genkit

import (
	"context"
	"errors"
	"fmt"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/ai/tool"
	"github.com/firebase/genkit/go/core/status"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
)

type (
	AgentMiddlewareConstructorFn = func(agentName string) ai.Middleware
)

type wrapGenerateFn = func(context.Context, *ai.GenerateParams, ai.GenerateNext) (*ai.ModelResponse, error)

func makeSystemTextInjectorFn(marker, text string) wrapGenerateFn {
	markedPart := ai.NewTextPart(text)
	markedPart.Metadata = map[string]any{marker: true}

	injectRequest := func(req *ai.ModelRequest) *ai.ModelRequest {
		newReq := *req
		newReq.Messages = append([]*ai.Message(nil), req.Messages...)
		reqPart := markedPart.Clone()
		for i, message := range newReq.Messages {
			if message == nil {
				continue
			}
			for j, part := range message.Content {
				if part == nil || !part.IsText() || part.Metadata == nil || part.Metadata[marker] != true {
					continue
				}
				if part.Text == text {
					return &newReq
				}
				msgCopy := message.Clone()
				msgCopy.Content[j] = reqPart
				newReq.Messages[i] = msgCopy
				return &newReq
			}
		}
		for i, message := range newReq.Messages {
			if message == nil || message.Role != ai.RoleSystem {
				continue
			}
			msgCopy := message.Clone()
			msgCopy.Content = append(msgCopy.Content, reqPart)
			newReq.Messages[i] = msgCopy
			return &newReq
		}
		newReq.Messages = append([]*ai.Message{ai.NewSystemMessage(reqPart)}, newReq.Messages...)
		return &newReq
	}
	return func(ctx context.Context, params *ai.GenerateParams, next ai.GenerateNext) (*ai.ModelResponse, error) {
		p := *params
		p.Request = injectRequest(params.Request)
		return next(ctx, &p)
	}
}

// turnAttemptMiddleware has the turn's attempt admit each model call before it is sent: a call is refused once
// the attempt lost its claim, so a stopped attempt makes no further call even when it missed its stop signal, or
// once the turn used its budget.
type turnAttemptMiddleware struct{}

func (m *turnAttemptMiddleware) Name() string {
	return "turn_attempt"
}

func (m *turnAttemptMiddleware) New(context.Context) (*ai.Hooks, error) {
	return &ai.Hooks{
		WrapModel: func(ctx context.Context, params *ai.ModelParams, next ai.ModelNext) (*ai.ModelResponse, error) {
			if admitErr := rezai.AdmitModelCall(ctx); admitErr != nil {
				return nil, fmt.Errorf("model call refused: %w", admitErr)
			}
			return next(ctx, params)
		},
	}, nil
}

type agentDebugMiddleware struct{}

func (m *agentDebugMiddleware) Name() string {
	return "agent_debug"
}

func (m *agentDebugMiddleware) New(ctx context.Context) (*ai.Hooks, error) {
	return &ai.Hooks{
		WrapTool: func(ctx context.Context, params *ai.ToolParams, next ai.ToolNext) (*ai.MultipartToolResponse, error) {
			//pretty.Println("tool request", params.Request)
			resp, respErr := next(ctx, params)
			//pretty.Println("tool response", resp, "error", respErr)
			return resp, respErr
		},
		WrapGenerate: func(ctx context.Context, params *ai.GenerateParams, next ai.GenerateNext) (*ai.ModelResponse, error) {
			//pretty.Println("model request", params.Request)
			resp, respErr := next(ctx, params)
			//pretty.Println("model response", resp, "error", respErr)
			return resp, respErr
		},
	}, nil
}

// toolErrorResultMiddleware returns invalid input, missing records and refused calls to the agent as a tool error
// (tool.Fail), so the agent can correct the call or move on. It wraps Genkit's input schema validation too. Other
// errors are Rezible's own failures and fail the turn.
type toolErrorResultMiddleware struct{}

func (m *toolErrorResultMiddleware) Name() string {
	return "tool_error_result"
}

func (m *toolErrorResultMiddleware) New(ctx context.Context) (*ai.Hooks, error) {
	return &ai.Hooks{
		WrapTool: func(ctx context.Context, params *ai.ToolParams, next ai.ToolNext) (*ai.MultipartToolResponse, error) {
			resp, toolErr := next(ctx, params)
			if toolErr != nil && m.isAgentError(toolErr) {
				return nil, tool.Fail(ctx, m.withoutCallPrefix(params, toolErr))
			}
			return resp, toolErr
		},
	}, nil
}

// withoutCallPrefix drops the "error calling tool <name>: " prefix Genkit puts on a tool's error, as Genkit's tool
// loop does for an error it answers itself: the model's tool response already names the call, so the agent reads
// the tool's own words.
func (m *toolErrorResultMiddleware) withoutCallPrefix(params *ai.ToolParams, toolErr error) error {
	inner := errors.Unwrap(toolErr)
	if inner != nil && toolErr.Error() == fmt.Sprintf("error calling tool %v: %v", params.Request.Name, inner) {
		return inner
	}
	return toolErr
}

func (m *toolErrorResultMiddleware) isAgentError(toolErr error) bool {
	return errors.Is(toolErr, status.ErrInvalidInput) ||
		errors.Is(toolErr, errs.ErrInvalidInput) ||
		errors.Is(toolErr, errs.ErrNotFound) ||
		errors.Is(toolErr, rezai.ErrToolRefused) ||
		ent.IsNotFound(toolErr)
}

type toolCallDisplayLabelMiddleware struct{}

func (m *toolCallDisplayLabelMiddleware) Name() string {
	return "toolcall_display_label"
}

func (m *toolCallDisplayLabelMiddleware) New(ctx context.Context) (*ai.Hooks, error) {
	return &ai.Hooks{
		WrapTool: func(ctx context.Context, params *ai.ToolParams, next ai.ToolNext) (*ai.MultipartToolResponse, error) {
			// TODO: wrap tool call params to add user-facing display text field
			return next(ctx, params)
		},
	}, nil
}

func WithIntegrationToolsAgentMiddleware(integrations rez.IntegrationService) AgentMiddlewareConstructorFn {
	return func(agentName string) ai.Middleware {
		return newIntegrationToolsMiddleware(agentName, integrations)
	}
}

type integrationToolsMiddleware struct {
	agentName    string
	integrations rez.IntegrationService
}

func newIntegrationToolsMiddleware(agentName string, integrations rez.IntegrationService) *integrationToolsMiddleware {
	return &integrationToolsMiddleware{agentName: agentName, integrations: integrations}
}

func (m *integrationToolsMiddleware) Name() string {
	return "integration_tools"
}

func (m *integrationToolsMiddleware) New(ctx context.Context) (*ai.Hooks, error) {
	params := rez.GetAvailableAiAgentToolsParams{AgentName: m.agentName}
	tools, toolsErr := m.integrations.GetAvailableAgentTools(ctx, params)
	if toolsErr != nil {
		return nil, fmt.Errorf("get available integration agent tools: %w", toolsErr)
	}
	return &ai.Hooks{Tools: tools}, nil
}
