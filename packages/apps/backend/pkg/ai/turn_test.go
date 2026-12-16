package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/stretchr/testify/require"
)

func TestAddModelUsage(t *testing.T) {
	// Calls outside a turn have no tally.
	AddModelUsage(context.Background(), "test/model", 100, 60, 10)
	ctx, totals := WithTurnUsage(t.Context())
	AddModelUsage(ctx, "test/model", 100, 60, 10)
	AddModelUsage(ctx, "test/model", 200, 120, 20)
	AddModelUsage(ctx, "test/model", 150, 0, 5)
	require.Equal(t, TurnUsage{Model: "test/model", InputTokens: 450, CachedInputTokens: 180, OutputTokens: 35, ModelCalls: 3, PeakInputTokens: 200}, totals())
}

func TestCompactPriorTurnMessages(t *testing.T) {
	large := map[string]any{
		"provider_read_ref": "read-1",
		"service_ref":       "service-1",
		"ref":               "other-1",
		"count_ref":         7,
		"lines":             strings.Repeat("upstream timeout ", 100),
	}
	small := map[string]any{"ref": "small-1", "text": "entity small-1 payments-api"}
	largeResponse := &ai.Part{
		Kind:         ai.PartToolResponse,
		ToolResponse: &ai.ToolResponse{Name: "search_logs", Ref: "call-1", Output: large, Content: []*ai.Part{ai.NewTextPart("detail")}},
		Metadata:     map[string]any{"kept": true},
	}
	smallResponse := ai.NewToolResponsePart(&ai.ToolResponse{Name: "list_services", Ref: "call-2", Output: small})
	request := ai.NewToolRequestPart(&ai.ToolRequest{Name: "search_logs", Ref: "call-1", Input: map[string]any{"contains": "timeout"}})
	text := ai.NewTextPart("Looking at the logs.")
	text.Metadata = map[string]any{"signature": "abc"}
	notObject := ai.NewToolResponsePart(&ai.ToolResponse{Name: "list", Ref: "call-3", Output: []any{strings.Repeat("x", PriorTurnToolResultLimit)}})

	modelMessage := ai.NewModelMessage(text, request)
	toolMessage := &ai.Message{Role: ai.RoleTool, Content: []*ai.Part{largeResponse, smallResponse, notObject}}
	messages := []*ai.Message{modelMessage, toolMessage}

	compacted := CompactPriorTurnMessages(messages)

	require.Len(t, compacted, 2)
	require.Same(t, modelMessage, compacted[0], "a message without large results is kept as it is")
	require.NotSame(t, toolMessage, compacted[1])

	note := compacted[1].Content[0]
	require.Equal(t, "search_logs", note.ToolResponse.Name)
	require.Equal(t, "call-1", note.ToolResponse.Ref)
	require.Empty(t, note.ToolResponse.Content)
	require.Equal(t, map[string]any{
		"omitted":           priorTurnToolResultNote,
		"provider_read_ref": "read-1",
		"service_ref":       "service-1",
		"ref":               "other-1",
	}, note.ToolResponse.Output)
	require.Equal(t, map[string]any{"kept": true}, note.Metadata)

	require.Same(t, smallResponse, compacted[1].Content[1], "a result at or under the limit is kept whole")
	require.Equal(t, map[string]any{"omitted": priorTurnToolResultNote}, compacted[1].Content[2].ToolResponse.Output,
		"an output that is not an object keeps no fields")

	require.Same(t, largeResponse, toolMessage.Content[0], "the input message is not mutated")
	require.Equal(t, large, largeResponse.ToolResponse.Output, "the input part is not mutated")
	require.Len(t, largeResponse.ToolResponse.Content, 1)
}

func TestCompactPriorTurnMessagesKeepsResultAtTheLimit(t *testing.T) {
	// {"text":"…"} is 11 bytes around the text.
	atLimit := ai.NewToolResponsePart(&ai.ToolResponse{Name: "read", Ref: "call-1", Output: map[string]any{"text": strings.Repeat("x", PriorTurnToolResultLimit-11)}})
	message := &ai.Message{Role: ai.RoleTool, Content: []*ai.Part{atLimit}}
	require.Same(t, message, CompactPriorTurnMessages([]*ai.Message{message})[0])
}

func TestInterruptUnmatchedToolRequests(t *testing.T) {
	request := func(ref string) *ai.Part {
		return ai.NewToolRequestPart(&ai.ToolRequest{Name: "search_logs", Ref: ref, Input: map[string]any{}})
	}
	response := func(ref string) *ai.Part {
		return ai.NewToolResponsePart(&ai.ToolResponse{Name: "search_logs", Ref: ref, Output: "lines"})
	}
	interrupted := func(ref string) *ai.Part {
		return ai.NewToolResponsePart(&ai.ToolResponse{Name: "search_logs", Ref: ref, Output: map[string]any{"interrupted": interruptedToolCallNote}})
	}
	awaitingPerson := request("ask-1")
	awaitingPerson.Metadata = map[string]any{"interrupt": map[string]any{"question": "Restart the service?"}}
	input := ai.NewUserTextMessage("Why is checkout failing?")

	tests := []struct {
		name     string
		messages []*ai.Message
		want     []*ai.Message
	}{
		{
			name:     "every request answered",
			messages: []*ai.Message{input, ai.NewModelMessage(request("call-1")), ai.NewMessage(ai.RoleTool, nil, response("call-1"))},
			want:     []*ai.Message{input, ai.NewModelMessage(request("call-1")), ai.NewMessage(ai.RoleTool, nil, response("call-1"))},
		},
		{
			name:     "the last requests have no responses",
			messages: []*ai.Message{input, ai.NewModelMessage(request("call-1"), request("call-2"))},
			want: []*ai.Message{input, ai.NewModelMessage(request("call-1"), request("call-2")),
				ai.NewMessage(ai.RoleTool, nil, interrupted("call-1"), interrupted("call-2"))},
		},
		{
			name:     "one of parallel requests has no response",
			messages: []*ai.Message{input, ai.NewModelMessage(request("call-1"), request("call-2")), ai.NewMessage(ai.RoleTool, nil, response("call-1"))},
			want: []*ai.Message{input, ai.NewModelMessage(request("call-1"), request("call-2")),
				ai.NewMessage(ai.RoleTool, nil, response("call-1"), interrupted("call-2"))},
		},
		{
			name:     "a request awaiting a person's answer is left for it",
			messages: []*ai.Message{input, ai.NewModelMessage(awaitingPerson)},
			want:     []*ai.Message{input, ai.NewModelMessage(awaitingPerson)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := make([]int, len(tt.messages))
			for i, message := range tt.messages {
				original[i] = len(message.Content)
			}
			require.Equal(t, tt.want, InterruptUnmatchedToolRequests(tt.messages))
			for i, message := range tt.messages {
				require.Len(t, message.Content, original[i], "the input is not mutated")
			}
		})
	}
}
