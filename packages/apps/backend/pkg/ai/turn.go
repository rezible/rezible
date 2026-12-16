package ai

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/firebase/genkit/go/ai"
	aix "github.com/firebase/genkit/go/ai/exp"
	"github.com/firebase/genkit/go/core/tracing"
)

// TurnUsage is what one attempt of an agent turn used.
type TurnUsage struct {
	Model             string
	InputTokens       int
	CachedInputTokens int
	OutputTokens      int
	Reads             int
	// ModelCalls is how many model calls the attempt made; PeakInputTokens is the largest input of any one.
	ModelCalls      int
	PeakInputTokens int
	// OfferedTools are the names of the tools the attempt's model calls were offered, sorted.
	OfferedTools []string
}

// ModelCallUsage is what one model call used.
type ModelCallUsage struct {
	Model             string
	InputTokens       int
	CachedInputTokens int
	OutputTokens      int
}

// TurnAttempt is the claimed attempt of an agent turn that model calls are made for, as its worker records it.
type TurnAttempt interface {
	// AdmitModelCall refuses a model call unless the attempt holds its turn's claim and the turn's budget admits
	// another call. It is checked before every model call the agent makes.
	AdmitModelCall(ctx context.Context) error
	// RecordModelCall records one model call's usage on the turn, durably, as the call returns.
	RecordModelCall(ctx context.Context, usage ModelCallUsage)
}

// turnTally collects one attempt's usage. Tool calls run concurrently, so it is locked.
type turnTally struct {
	mu    sync.Mutex
	usage TurnUsage
	// attempt, when set, admits and records each model call of the tally.
	attempt TurnAttempt
}

type turnTallyKey struct{}

// WithTurnUsage starts a tally for one attempt. totals returns what has been added so far. Every model call made
// under the returned context is added to it; thinking tokens are billed as output.
func WithTurnUsage(ctx context.Context) (_ context.Context, totals func() TurnUsage) {
	return withTurnTally(ctx, &turnTally{})
}

// WithTurnAttempt starts a tally for the claimed attempt, as WithTurnUsage does, whose model calls the attempt
// admits and records: each call is recorded once, when it returns, so what a stopped attempt used is kept.
func WithTurnAttempt(ctx context.Context, attempt TurnAttempt) (_ context.Context, totals func() TurnUsage) {
	return withTurnTally(ctx, &turnTally{attempt: attempt})
}

// AdmitModelCall asks the attempt of the innermost tally in ctx to admit a model call. Calls outside an attempt
// are admitted.
func AdmitModelCall(ctx context.Context) error {
	tally, ok := ctx.Value(turnTallyKey{}).(*turnTally)
	if !ok || tally.attempt == nil {
		return nil
	}
	return tally.attempt.AdmitModelCall(ctx)
}

func withTurnTally(ctx context.Context, tally *turnTally) (_ context.Context, totals func() TurnUsage) {
	totals = func() TurnUsage {
		tally.mu.Lock()
		defer tally.mu.Unlock()
		return tally.usage
	}
	countModelCall := func(callCtx context.Context, call *aix.ModelCall) {
		// An enclosing tally's observer sees this tally's calls too, since scoped observers can't be removed. Only
		// the innermost tally counts a call, as AddModelUsage does.
		if inner, _ := callCtx.Value(turnTallyKey{}).(*turnTally); inner != tally {
			return
		}
		if usage := call.Response.Usage; usage != nil {
			AddModelUsage(callCtx, call.Model, usage.InputTokens, usage.CachedContentTokens, usage.OutputTokens+usage.ThoughtsTokens)
		}
		if request := call.Response.Request; request != nil {
			addOfferedTools(callCtx, request.Tools)
		}
	}
	ctx = tracing.WithInstrumentation(ctx, aix.Observer{ModelDone: countModelCall})
	return context.WithValue(ctx, turnTallyKey{}, tally), totals
}

func addTurnUsage(ctx context.Context, add func(*TurnUsage)) *turnTally {
	tally, ok := ctx.Value(turnTallyKey{}).(*turnTally)
	if !ok {
		return nil
	}
	tally.mu.Lock()
	defer tally.mu.Unlock()
	add(&tally.usage)
	return tally
}

// AddModelUsage adds one model response to the tally in ctx, and records it with the tally's attempt.
// cachedInputTokens is the part of inputTokens the provider served from its cache, as the model plugin reports it.
// It does nothing outside a turn.
func AddModelUsage(ctx context.Context, model string, inputTokens, cachedInputTokens, outputTokens int) {
	tally := addTurnUsage(ctx, func(u *TurnUsage) {
		u.Model = model
		u.InputTokens += inputTokens
		u.CachedInputTokens += cachedInputTokens
		u.OutputTokens += outputTokens
		u.ModelCalls++
		u.PeakInputTokens = max(u.PeakInputTokens, inputTokens)
	})
	if tally != nil && tally.attempt != nil {
		usage := ModelCallUsage{Model: model, InputTokens: inputTokens, CachedInputTokens: cachedInputTokens, OutputTokens: outputTokens}
		tally.attempt.RecordModelCall(ctx, usage)
	}
}

// addOfferedTools adds the names of the tools a model call was offered to the tally in ctx.
func addOfferedTools(ctx context.Context, tools []*ai.ToolDefinition) {
	if len(tools) == 0 {
		return
	}
	addTurnUsage(ctx, func(u *TurnUsage) {
		for _, definition := range tools {
			if !slices.Contains(u.OfferedTools, definition.Name) {
				u.OfferedTools = append(u.OfferedTools, definition.Name)
			}
		}
		slices.Sort(u.OfferedTools)
	})
}

// AddRead counts one provider read in the tally in ctx. It does nothing outside a turn.
func AddRead(ctx context.Context) {
	addTurnUsage(ctx, func(u *TurnUsage) {
		u.Reads++
	})
}

// PriorTurnToolResultLimit is the serialized size above which a tool result from an earlier turn is replaced
// by a note.
const PriorTurnToolResultLimit = 1000

// priorTurnToolResultNote is what the model reads in place of a large result from an earlier turn.
const priorTurnToolResultNote = "Result of a tool call in an earlier turn, removed to save space. Call the tool again if you need it."

// CompactPriorTurnMessages returns the messages of earlier turns as the model sees them: each tool response
// whose output serializes to more than PriorTurnToolResultLimit bytes is replaced by a note keeping its refs.
// It returns new messages and parts where it changes them and never mutates its input.
func CompactPriorTurnMessages(messages []*ai.Message) []*ai.Message {
	compacted := make([]*ai.Message, len(messages))
	for index, message := range messages {
		compacted[index] = compactPriorTurnMessage(message)
	}
	return compacted
}

func compactPriorTurnMessage(message *ai.Message) *ai.Message {
	if message == nil {
		return nil
	}
	var content []*ai.Part
	for index, part := range message.Content {
		note, replaced := priorTurnToolResultNoteFor(part)
		if !replaced {
			if content != nil {
				content = append(content, part)
			}
			continue
		}
		if content == nil {
			content = append(make([]*ai.Part, 0, len(message.Content)), message.Content[:index]...)
		}
		content = append(content, note)
	}
	if content == nil {
		return message
	}
	copied := *message
	copied.Content = content
	return &copied
}

// priorTurnToolResultNoteFor returns the note replacing the part, when it is a tool response too large to keep.
func priorTurnToolResultNoteFor(part *ai.Part) (*ai.Part, bool) {
	if !part.IsToolResponse() || part.ToolResponse == nil {
		return nil, false
	}
	encoded, encodeErr := json.Marshal(part.ToolResponse.Output)
	if encodeErr != nil || len(encoded) <= PriorTurnToolResultLimit {
		return nil, false
	}
	output := map[string]any{"omitted": priorTurnToolResultNote}
	var fields map[string]any
	if json.Unmarshal(encoded, &fields) == nil {
		for key, value := range fields {
			if text, isText := value.(string); isText && (key == "ref" || strings.HasSuffix(key, "_ref")) {
				output[key] = text
			}
		}
	}
	copied := *part
	copied.ToolResponse = &ai.ToolResponse{Name: part.ToolResponse.Name, Ref: part.ToolResponse.Ref, Output: output}
	return &copied, true
}

// interruptedToolCallNote is what the model reads for a tool call an earlier attempt of the turn left without an
// outcome.
const interruptedToolCallNote = "This call was interrupted when an earlier attempt of the turn stopped; its outcome is unknown and it was not repeated. Call the tool again only if you still need it."

// InterruptUnmatchedToolRequests returns the messages with a response marking each tool request that has none as
// interrupted, placed in the tool message that follows its request. A resumed attempt then continues past calls an
// earlier attempt left without an outcome instead of running them again. A request awaiting a person's answer is
// left for that answer. It returns new messages where it changes them and never mutates its input.
func InterruptUnmatchedToolRequests(messages []*ai.Message) []*ai.Message {
	type callKey struct{ name, ref string }
	answered := make(map[callKey]bool)
	for _, message := range messages {
		for _, part := range message.Content {
			if part.IsToolResponse() && part.ToolResponse != nil {
				answered[callKey{part.ToolResponse.Name, part.ToolResponse.Ref}] = true
			}
		}
	}
	result := make([]*ai.Message, 0, len(messages))
	for index := 0; index < len(messages); index++ {
		message := messages[index]
		result = append(result, message)
		if message == nil || message.Role != ai.RoleModel {
			continue
		}
		var interrupted []*ai.Part
		for _, part := range message.Content {
			if !part.IsToolRequest() || part.ToolRequest == nil || part.IsInterrupt() {
				continue
			}
			request := part.ToolRequest
			if answered[callKey{request.Name, request.Ref}] {
				continue
			}
			response := &ai.ToolResponse{Name: request.Name, Ref: request.Ref, Output: map[string]any{"interrupted": interruptedToolCallNote}}
			interrupted = append(interrupted, ai.NewToolResponsePart(response))
		}
		if len(interrupted) == 0 {
			continue
		}
		if index+1 < len(messages) && messages[index+1] != nil && messages[index+1].Role == ai.RoleTool {
			responses := *messages[index+1]
			responses.Content = slices.Concat(responses.Content, interrupted)
			result = append(result, &responses)
			index++
			continue
		}
		result = append(result, &ai.Message{Role: ai.RoleTool, Content: interrupted})
	}
	return result
}
