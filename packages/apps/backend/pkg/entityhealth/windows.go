package entityhealth

import (
	"time"

	"github.com/rezible/rezible/pkg/watches"
)

const (
	// PollInterval is how often a check is read: two consecutive buckets per poll.
	PollInterval = 2 * watches.BucketSize
	// EvidenceLifetime is how long after its evidence time an assessment stays current.
	EvidenceLifetime = 20 * time.Minute
	// ReadsPerDay is how many range reads one enabled check makes in a day of normal operation.
	ReadsPerDay = int(24 * time.Hour / PollInterval)
	// QueriesPerRead is the most counter queries one range read sends: its request query and its error query.
	QueriesPerRead = 2
)

// Window is one poll's two consecutive buckets, [Start, End).
type Window struct {
	Start time.Time
	End   time.Time
}

// Middle is where the older bucket ends and the newer begins.
func (w Window) Middle() time.Time {
	return w.Start.Add(watches.BucketSize)
}

// DueAt is when the window is complete and ingested.
func (w Window) DueAt() time.Time {
	return w.End.Add(watches.IngestionDelay)
}

// EvidenceAt is the scheduled end of the newer bucket, whatever the read returned.
func (w Window) EvidenceAt() time.Time {
	return w.End
}

// ValidUntil is when an assessment of the window expires.
func (w Window) ValidUntil() time.Time {
	return w.End.Add(EvidenceLifetime)
}

// Schedule is a check's polls, in windows of PollInterval anchored at its profile's enablement or latest effective
// edit. No window starts before the anchor.
type Schedule struct {
	Anchor time.Time
}

// window is the schedule's n-th window, counting from one.
func (s Schedule) window(n int64) Window {
	start := s.Anchor.Add(time.Duration(n-1) * PollInterval)
	return Window{Start: start, End: start.Add(PollInterval)}
}

// LatestWindow is the latest window that is due at now, skipping any earlier missed window. There is none before
// the first window is due.
func (s Schedule) LatestWindow(now time.Time) (Window, bool) {
	elapsed := now.Sub(s.Anchor) - watches.IngestionDelay
	if elapsed < PollInterval {
		return Window{}, false
	}
	return s.window(int64(elapsed / PollInterval)), true
}

// NextDue is when the first window due after now is due.
func (s Schedule) NextDue(now time.Time) time.Time {
	n := int64(1)
	if elapsed := now.Sub(s.Anchor) - watches.IngestionDelay; elapsed >= 0 {
		n = int64(elapsed/PollInterval) + 1
	}
	return s.window(n).DueAt()
}
