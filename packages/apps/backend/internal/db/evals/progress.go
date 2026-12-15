package evals

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/firebase/genkit/go/core/api"
	"github.com/firebase/genkit/go/core/tracing"
)

// WithProgress reports calls from the evaluation and its workers without recording their inputs or outputs.
func WithProgress(ctx context.Context, w io.Writer) context.Context {
	p := &progress{writer: w}
	ctx = tracing.WithInstrumentation(ctx, p)
	return context.WithValue(ctx, progressKey{}, p)
}

type progressKey struct{}

type progress struct {
	mu     sync.Mutex
	writer io.Writer
}

func progressFrom(ctx context.Context) *progress {
	p, _ := ctx.Value(progressKey{}).(*progress)
	return p
}

func (p *progress) line(format string, args ...any) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.writer, format+"\n", args...)
}

func (p *progress) phase(index, total int, phase ScenarioPhase) {
	label := "check results"
	switch {
	case phase.Held:
		label = "wait for evidence"
	case phase.Ask != "":
		label = "follow-up question"
	case phase.Raise:
		label = "raise situation"
	case len(phase.Events) > 0:
		label = "new events"
	}
	p.line("  Phase %d/%d · %s", index, total, label)
}

// Keep diagnostics to one terminal line. The JSON results retain the full detail.
func consoleDetail(detail string) string {
	const limit = 240
	var line strings.Builder
	for _, char := range detail {
		if line.Len() >= limit {
			line.WriteRune('…')
			break
		}
		if unicode.IsControl(char) || char == '\u2028' || char == '\u2029' {
			char = ' '
		}
		line.WriteRune(char)
	}
	return line.String()
}

func (p *progress) check(check Check) {
	if !check.Passed {
		p.line("  FAIL  %s  %s", check.ID, consoleDetail(check.Summary))
	}
}

func (p *progress) finish(run Repetition) {
	if run.Error != nil {
		p.line("  ERROR  %s  %s", run.Error.Step, consoleDetail(run.Error.Message))
	}
	p.line("  %s  %s\n", run.Status, formatMilliseconds(run.DurationMilliseconds))
}

func (p *progress) StartSpan(ctx context.Context, info *tracing.SpanInfo) (context.Context, tracing.Span) {
	if info.Type() != "action" {
		return ctx, nil
	}
	var kind string
	switch api.ActionType(info.Subtype()) {
	case api.ActionTypeModel:
		kind = "model"
	case api.ActionTypeTool, api.ActionTypeToolV2:
		kind = "tool"
	default:
		return ctx, nil
	}
	return ctx, &callProgress{progress: p, kind: kind, name: info.Name(), start: time.Now()}
}

type callProgress struct {
	*progress
	kind, name string
	start      time.Time
}

func (*callProgress) TraceInfo() tracing.TraceInfo  { return tracing.TraceInfo{} }
func (*callProgress) SetMetadata(map[string]string) {}

func (c *callProgress) End(result *tracing.SpanResult) {
	status := ""
	if result.Err() != nil {
		status = " failed"
	}
	elapsed := time.Since(c.start)
	duration := elapsed.Round(time.Millisecond).String()
	if elapsed < time.Millisecond {
		duration = "<1ms"
	}
	c.line("    %-5s  %-38s %s%s", c.kind, c.name, duration, status)
}
