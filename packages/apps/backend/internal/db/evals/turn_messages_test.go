package evals

import (
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/stretchr/testify/require"
)

func TestTurnMessagesPairToolCallsWithTheirResponses(t *testing.T) {
	request := func(name, ref string, input map[string]any) *ai.Part {
		return ai.NewToolRequestPart(&ai.ToolRequest{Name: name, Ref: ref, Input: input})
	}
	response := func(name, ref string, output any, content ...*ai.Part) *ai.Part {
		return ai.NewToolResponsePart(&ai.ToolResponse{Name: name, Ref: ref, Output: output, Content: content})
	}
	messages := turnMessages{
		ai.NewUserTextMessage("Why is checkout failing?"),
		ai.NewModelMessage(
			request("search_logs", "call-1", map[string]any{"contains": "timeout"}),
			request("search_logs", "call-2", map[string]any{"contains": "refused"}),
			request("read_entity", "", map[string]any{"ref": "entity-1"}),
		),
		{Role: ai.RoleTool, Content: []*ai.Part{
			response("search_logs", "call-2", map[string]any{"lines": 0}),
			response("read_entity", "", nil, ai.NewTextPart("entity-1 was not found")),
			response("search_logs", "call-1", map[string]any{"lines": 3}),
		}},
		ai.NewModelMessage(request("publish_investigation_report", "call-4", map[string]any{"text": "Timeouts."})),
	}

	require.Equal(t, []ToolCall{
		{Tool: "search_logs", Ref: "call-1", Input: map[string]any{"contains": "timeout"}, Output: map[string]any{"lines": 3}, Answered: true},
		{Tool: "search_logs", Ref: "call-2", Input: map[string]any{"contains": "refused"}, Output: map[string]any{"lines": 0}, Answered: true},
		{Tool: "read_entity", Input: map[string]any{"ref": "entity-1"}, Content: []string{"entity-1 was not found"}, Answered: true},
		{Tool: "publish_investigation_report", Ref: "call-4", Input: map[string]any{"text": "Timeouts."}},
	}, messages.toolCalls(), "responses answer their own request, by ref or else by name, and a call left unanswered stays unanswered")
}
