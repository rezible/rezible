package evals

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestSummarize(t *testing.T) {
	check := func(id string, passed bool) Check {
		return Check{ID: id, Passed: passed}
	}
	turn := func(sequence, input, cached, output, reads, calls, peak int, duration int64) Turn {
		return Turn{Sequence: sequence, InputTokens: input, CachedInputTokens: cached, OutputTokens: output, Reads: reads, ModelCalls: calls, PeakInputTokens: peak, DurationMilliseconds: duration}
	}
	workflow := Target{Name: "judge", Kind: TargetKindWorkflow}
	agent := Target{Name: "checkout", Kind: TargetKindAgent}
	usage := []ModelUsage{{Model: "m", InputTokens: 10, OutputTokens: 1}}
	stepError := &RunError{Step: "phase 2", Message: "turn failed"}

	cases := []struct {
		name    string
		result  RunResult
		want    Summary
		printed string
	}{
		{
			name:    "workflow cases counted across repetitions",
			printed: "m input 10 (cached 0) output 1",
			result: RunResult{Target: workflow, Repetitions: []Repetition{
				{Index: 1, Status: RunStatusPassed, Checks: []Check{check("a", true), check("b", true)}, Usage: usage, DurationMilliseconds: 100},
				{Index: 2, Status: RunStatusFailed, Checks: []Check{check("a", true), check("b", false)}, Usage: usage, DurationMilliseconds: 200},
			}},
			want: Summary{
				Target: workflow, Runs: 2, Passed: 1, Failed: 1,
				Checks: []CheckSummary{{ID: "a", Passed: 2, Recorded: 2}, {ID: "b", Passed: 1, Recorded: 2}},
				Repetitions: []RepetitionSummary{
					{Index: 1, Status: RunStatusPassed, Usage: usage, DurationMilliseconds: 100},
					{Index: 2, Status: RunStatusFailed, Usage: usage, DurationMilliseconds: 200},
				},
			},
		},
		{
			name:    "an errored agent repetition records only the checks it reached, and turns become ranges",
			printed: "calls 4–5   peak 14k–16k",
			result: RunResult{Target: agent, Repetitions: []Repetition{
				{
					Index: 1, Status: RunStatusPassed,
					Checks: []Check{check("report_published", true), check("answer_published", true)},
					Turns:  []Turn{turn(1, 40_000, 30_000, 3_000, 6, 4, 14_000, 48_000), turn(2, 45_000, 32_000, 1_000, 1, 2, 23_000, 25_000)},
				},
				{
					Index: 2, Status: RunStatusError, Error: stepError,
					Checks: []Check{check("report_published", false)},
					Turns:  []Turn{turn(1, 52_000, 44_000, 5_000, 11, 5, 16_000, 71_000)},
				},
			}},
			want: Summary{
				Target: agent, Runs: 2, Passed: 1, Errors: 1,
				Checks: []CheckSummary{
					{ID: "report_published", Passed: 1, Recorded: 2},
					{ID: "answer_published", Passed: 1, Recorded: 1},
				},
				Repetitions: []RepetitionSummary{
					{Index: 1, Status: RunStatusPassed},
					{Index: 2, Status: RunStatusError, Error: stepError},
				},
				Turns: []TurnSummary{
					{
						Sequence: 1, Repetitions: 2,
						InputTokens:          IntRange{Min: 40_000, Max: 52_000},
						CachedInputTokens:    IntRange{Min: 30_000, Max: 44_000},
						OutputTokens:         IntRange{Min: 3_000, Max: 5_000},
						Reads:                IntRange{Min: 6, Max: 11},
						ModelCalls:           IntRange{Min: 4, Max: 5},
						PeakInputTokens:      IntRange{Min: 14_000, Max: 16_000},
						DurationMilliseconds: IntRange{Min: 48_000, Max: 71_000},
					},
					{
						Sequence: 2, Repetitions: 1,
						InputTokens:          IntRange{Min: 45_000, Max: 45_000},
						CachedInputTokens:    IntRange{Min: 32_000, Max: 32_000},
						OutputTokens:         IntRange{Min: 1_000, Max: 1_000},
						Reads:                IntRange{Min: 1, Max: 1},
						ModelCalls:           IntRange{Min: 2, Max: 2},
						PeakInputTokens:      IntRange{Min: 23_000, Max: 23_000},
						DurationMilliseconds: IntRange{Min: 25_000, Max: 25_000},
					},
				},
			},
		},
		{
			name:   "no repetitions",
			result: RunResult{Target: workflow},
			want:   Summary{Target: workflow, Checks: []CheckSummary{}, Repetitions: []RepetitionSummary{}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary := Summarize(tc.result)
			require.Equal(t, tc.want, summary)
			var output bytes.Buffer
			require.NoError(t, summary.Write(&output))
			if tc.printed != "" {
				require.Contains(t, output.String(), tc.printed)
			}
		})
	}
}

func TestConsoleLimitsFailureDetails(t *testing.T) {
	detail := "invalid\nresponse\x1b" + strings.Repeat("界", 500) + "trailing detail"
	run := Repetition{Index: 1, Status: RunStatusError, Error: &RunError{Step: "setup", Message: detail}}
	var console bytes.Buffer
	p := progressFrom(WithProgress(t.Context(), &console))
	p.check(Check{ID: "output", Summary: detail})
	p.finish(run)
	summary := Summarize(RunResult{Repetitions: []Repetition{run}})
	require.NoError(t, summary.Write(&console))
	require.Equal(t, detail, summary.Repetitions[0].Error.Message)
	require.True(t, utf8.Valid(console.Bytes()))
	require.Equal(t, 3, strings.Count(console.String(), "invalid response"))
	require.NotContains(t, console.String(), "\x1b")
	require.NotContains(t, console.String(), "trailing detail")
}
