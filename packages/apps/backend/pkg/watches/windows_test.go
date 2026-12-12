package watches

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	entwatch "github.com/rezible/rezible/ent/watch"
)

func TestPlaceWindows(t *testing.T) {
	started := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	finished := started.Add(12 * time.Minute)
	earlierFinish := started.Add(-15 * time.Minute)
	at := func(minutes int) time.Time {
		return started.Add(time.Duration(minutes) * time.Minute)
	}
	cases := []struct {
		name       string
		startedAt  *time.Time
		finishedAt *time.Time
		want       Windows
	}{
		{
			"start and finish watch from the start to an hour after the finish",
			&started, &finished,
			Windows{Kind: entwatch.WindowKindStartAndFinish, BaselineStart: at(-60), BaselineEnd: at(0), EvalStart: at(0), EvalEnd: at(72)},
		},
		{
			"start and a finish predating it keep an hour from the start",
			&started, &earlierFinish,
			Windows{Kind: entwatch.WindowKindStartAndFinish, BaselineStart: at(-60), BaselineEnd: at(0), EvalStart: at(0), EvalEnd: at(60)},
		},
		{
			"a finish alone places the baseline before the finish",
			nil, &finished,
			Windows{Kind: entwatch.WindowKindFinishOnly, BaselineStart: at(-48), BaselineEnd: at(12), EvalStart: at(12), EvalEnd: at(72)},
		},
		{
			"a start alone places a provisional end after ten minutes of rollout",
			&started, nil,
			Windows{Kind: entwatch.WindowKindStartOnly, BaselineStart: at(-60), BaselineEnd: at(0), EvalStart: at(0), EvalEnd: at(70), Provisional: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			windows, placed := PlaceWindows(tc.startedAt, tc.finishedAt)
			assert.True(t, placed)
			assert.Equal(t, tc.want, windows)
		})
	}

	_, placed := PlaceWindows(nil, nil)
	assert.False(t, placed, "a deployment stating no phase time has no windows")
}

func TestEvalEndAfterFinish(t *testing.T) {
	evalStart := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time {
		return evalStart.Add(time.Duration(minutes) * time.Minute)
	}
	cases := []struct {
		name       string
		finishedAt time.Time
		want       time.Time
	}{
		{"a finish after the start extends an hour past the finish", at(12), at(72)},
		{"a finish at the start keeps an hour from the start", at(0), at(60)},
		{"a finish before the start keeps an hour from the start without inverting", at(-90), at(60)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, EvalEndAfterFinish(evalStart, tc.finishedAt))
		})
	}
}

func TestBucketStartsAreWholeBuckets(t *testing.T) {
	start := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	starts := BucketStarts(start, start.Add(72*time.Minute))
	assert.Len(t, starts, 14, "a partial last bucket is outside the window")
	assert.Equal(t, start.Add(65*time.Minute), starts[13])
}

func TestPlaceOverlap(t *testing.T) {
	at := func(minutes int) time.Time {
		return time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute)
	}
	watch := func(boundary time.Time) Windows {
		return Windows{
			BaselineStart: boundary.Add(-time.Hour),
			BaselineEnd:   boundary,
			EvalStart:     boundary,
			EvalEnd:       boundary.Add(75 * time.Minute),
		}
	}
	first, second := watch(at(0)), watch(at(20))
	position := func(of, other Windows) OverlapPosition {
		return PlaceOverlap(of, other, nil, nil).Position
	}
	assert.Equal(t, OverlapBaseline, position(second, first), "a deployment 20 minutes earlier is inside the later baseline")
	assert.Equal(t, OverlapEvaluation, position(first, second))
	assert.Equal(t, OverlapBeforeBaseline, position(watch(at(90)), first))

	// The later deployment starts after this evaluation ends, and its baseline reaches back into it.
	later := PlaceOverlap(first, watch(at(90)), nil, nil)
	assert.Equal(t, OverlapAfterEvaluation, later.Position)
	assert.Equal(t, at(30), later.Start)
	assert.Equal(t, at(75), later.End)

	// A finish-only watch placed after this boundary whose start arrived later, inside this baseline.
	placed := PlaceOverlap(first, watch(at(30)), new(at(-20)), new(at(30)))
	assert.Equal(t, OverlapBaseline, placed.Position)
	assert.Equal(t, at(-20), placed.Boundary)
	assert.Equal(t, at(-30), placed.Start, "the overlap stays the intersection of the frozen windows")
	assert.Equal(t, at(75), placed.End)
}
