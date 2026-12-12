package evals

import (
	"github.com/firebase/genkit/go/ai"
)

// turnMessages are a turn's stored messages, in sequence.
type turnMessages []*ai.Message

// toolCalls pairs each tool request with its response: by ref, or by tool name and order when the model gave no
// ref.
func (m turnMessages) toolCalls() []ToolCall {
	calls := []ToolCall{}
	for _, message := range m {
		for _, part := range message.Content {
			switch {
			case part.IsToolRequest():
				request := part.ToolRequest
				calls = append(calls, ToolCall{Tool: request.Name, Ref: request.Ref, Input: request.Input})
			case part.IsToolResponse():
				response := part.ToolResponse
				index := m.unansweredCall(calls, response)
				if index < 0 {
					continue
				}
				calls[index].Output = response.Output
				calls[index].Answered = true
				for _, content := range response.Content {
					if content.IsText() {
						calls[index].Content = append(calls[index].Content, content.Text)
					}
				}
			}
		}
	}
	return calls
}

// unansweredCall is the index of the earliest unanswered call the response answers, or -1.
func (m turnMessages) unansweredCall(calls []ToolCall, response *ai.ToolResponse) int {
	for index, call := range calls {
		if call.Answered || call.Tool != response.Name {
			continue
		}
		if response.Ref == "" || call.Ref == response.Ref {
			return index
		}
	}
	return -1
}
