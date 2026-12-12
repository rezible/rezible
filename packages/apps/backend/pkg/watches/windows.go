package watches

import (
	"time"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	entwatch "github.com/rezible/rezible/ent/watch"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
)

// Fixed rules of watches, frozen onto each watch's check when the watch is created.
const (
	// IngestionDelay is how long after a bucket ends it is read, so the provider has ingested it.
	IngestionDelay = 2 * time.Minute
	// ProvisionalRollout is the rollout time assumed for a deployment whose finish is unknown.
	ProvisionalRollout = 10 * time.Minute
	// MaxReads is the provider queries one deployment's watch may send: its baseline and evaluation, an hour of
	// rollout and a finding's recovery to its cap.
	MaxReads = 200
)

// Windows are a watch's half-open baseline and evaluation windows. Buckets are aligned to the evaluation start,
// a deployment's boundary or a standalone watch's start, and only the buckets that end within a window belong to it.
type Windows struct {
	Kind          entwatch.WindowKind
	BaselineStart time.Time
	BaselineEnd   time.Time
	EvalStart     time.Time
	EvalEnd       time.Time
	// Provisional is an evaluation end placed without a finish.
	Provisional bool
}

// PlaceWindows places a deployment's watch's windows from the deployment phases known when the watch is created;
// false when the deployment states neither a start nor a finish.
func PlaceWindows(startedAt, finishedAt *time.Time) (Windows, bool) {
	switch {
	case startedAt != nil && finishedAt != nil:
		return Windows{
			Kind:          entwatch.WindowKindStartAndFinish,
			BaselineStart: startedAt.Add(-BaselineWindow),
			BaselineEnd:   *startedAt,
			EvalStart:     *startedAt,
			EvalEnd:       EvalEndAfterFinish(*startedAt, *finishedAt),
		}, true
	case finishedAt != nil:
		return Windows{
			Kind:          entwatch.WindowKindFinishOnly,
			BaselineStart: finishedAt.Add(-BaselineWindow),
			BaselineEnd:   *finishedAt,
			EvalStart:     *finishedAt,
			EvalEnd:       finishedAt.Add(EvaluationWindow),
		}, true
	case startedAt != nil:
		return Windows{
			Kind:          entwatch.WindowKindStartOnly,
			BaselineStart: startedAt.Add(-BaselineWindow),
			BaselineEnd:   *startedAt,
			EvalStart:     *startedAt,
			EvalEnd:       startedAt.Add(ProvisionalRollout + EvaluationWindow),
			Provisional:   true,
		}, true
	default:
		return Windows{}, false
	}
}

// EvalEndAfterFinish is the end of an evaluation starting at evalStart once the finish is known: an hour after
// the finish, or an hour after evalStart when the reported finish predates it. Both start-and-finish placement
// and provisional resolution share this floor so an inconsistent finish never trims or inverts the first hour;
// buckets read past the final end stay outside the evaluation.
func EvalEndAfterFinish(evalStart, finishedAt time.Time) time.Time {
	end := finishedAt.Add(EvaluationWindow)
	if minimum := evalStart.Add(EvaluationWindow); end.Before(minimum) {
		return minimum
	}
	return end
}

// DeploymentEnd is the end of a deployment's watch whose evaluation ends at evalEnd: the deadline of the latest
// recovery a confirmation in the evaluation can have, and one bucket more, so the read of the last recovery bucket,
// which starts once that bucket is due, starts before the watch ends.
func DeploymentEnd(thresholds schematypes.WatchThresholds, evalEnd time.Time) time.Time {
	return RecoveryDeadline(RecoveryEndsAt(thresholds, evalEnd)).Add(BucketSize)
}

// WatchWindows are the watch's current windows.
func WatchWindows(watch *ent.Watch) Windows {
	windows := Windows{
		BaselineStart: watch.BaselineStart,
		BaselineEnd:   watch.BaselineEnd,
		EvalStart:     watch.EvalStart,
		EvalEnd:       watch.EvalEnd,
		Provisional:   watch.EvalEndProvisional,
	}
	if watch.WindowKind != nil {
		windows.Kind = *watch.WindowKind
	}
	return windows
}

// StandaloneWindows are the windows of a standalone watch running from start to end: the baseline window before
// its start, read once and used throughout the run, and an evaluation from its start to its end.
func StandaloneWindows(start, end time.Time) Windows {
	return Windows{
		BaselineStart: start.Add(-BaselineWindow),
		BaselineEnd:   start,
		EvalStart:     start,
		EvalEnd:       end,
	}
}

// ReadBudget is the provider queries the windows can need: one read of the whole baseline, and at most one read per
// evaluation bucket.
func (w Windows) ReadBudget() int {
	return ReadsPerBucket * (1 + len(BucketStarts(w.EvalStart, w.EvalEnd)))
}

// Ended is whether a watch whose effective end is endsAt has ended at now. A watch without an end never ends.
func Ended(endsAt *time.Time, now time.Time) bool {
	return endsAt != nil && !now.Before(*endsAt)
}

// BucketStarts are the starts of the whole buckets from start that end by end; a last partial bucket is not one.
func BucketStarts(start, end time.Time) []time.Time {
	var starts []time.Time
	for bucket := start; !bucket.Add(BucketSize).After(end); bucket = bucket.Add(BucketSize) {
		starts = append(starts, bucket)
	}
	return starts
}

// BucketDue is when a bucket starting at start is complete and ingested.
func BucketDue(start time.Time) time.Time {
	return start.Add(BucketSize + IngestionDelay)
}

// InWindow is whether a bucket of the phase ending at bucketEnd belongs to its window. An evaluation bucket read
// under a provisional end that the finish moved earlier lies outside the evaluation ending at evalEnd.
func InWindow(phase wcr.Phase, bucketEnd, evalEnd time.Time) bool {
	return phase != wcr.PhaseEvaluation || !bucketEnd.After(evalEnd)
}

// OverlapPosition is where an overlapping deployment is relative to a watch's windows.
type OverlapPosition string

const (
	OverlapBeforeBaseline  OverlapPosition = "before_baseline"
	OverlapBaseline        OverlapPosition = "baseline"
	OverlapEvaluation      OverlapPosition = "evaluation"
	OverlapAfterEvaluation OverlapPosition = "after_evaluation"
)

// Overlap is another watch's deployment placed against a watch.
type Overlap struct {
	// Boundary is where the other deployment is known to have started.
	Boundary time.Time
	// Start and End bound the intersection of the two watches' frozen windows.
	Start, End time.Time
	Position   OverlapPosition
}

// PlaceOverlap places the other watch's deployment against the watch. The deployment is placed where it is known
// to have started, its start or else its finish, which a late start can move off the boundary its frozen windows
// were placed from; without either it is placed at its evaluation start.
func PlaceOverlap(watch, other Windows, startedAt, finishedAt *time.Time) Overlap {
	overlap := Overlap{Boundary: other.EvalStart, Start: watch.BaselineStart, End: watch.EvalEnd}
	if startedAt != nil {
		overlap.Boundary = *startedAt
	} else if finishedAt != nil {
		overlap.Boundary = *finishedAt
	}
	if other.BaselineStart.After(overlap.Start) {
		overlap.Start = other.BaselineStart
	}
	if other.EvalEnd.Before(overlap.End) {
		overlap.End = other.EvalEnd
	}
	switch {
	case overlap.Boundary.Before(watch.BaselineStart):
		overlap.Position = OverlapBeforeBaseline
	case overlap.Boundary.Before(watch.BaselineEnd):
		overlap.Position = OverlapBaseline
	case overlap.Boundary.Before(watch.EvalEnd):
		overlap.Position = OverlapEvaluation
	default:
		overlap.Position = OverlapAfterEvaluation
	}
	return overlap
}
