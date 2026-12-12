// Package alerts holds the pure logic of alert episodes: how their windows end and close, and the facts they
// present to situations.
package alerts

import (
	"bytes"
	"cmp"
	"slices"
	"time"

	mapset "github.com/deckarep/golang-set/v2"

	"github.com/rezible/rezible/ent"
	ali "github.com/rezible/rezible/ent/alertinstance"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/situations"
)

// EpisodeWindows is one episode's windows, ordered by provider start and then ID, from which its
// effective state and signal facts are computed.
type EpisodeWindows []*ent.AlertInstance

func NewEpisodeWindows(windows []*ent.AlertInstance) EpisodeWindows {
	sorted := slices.Clone(windows)
	slices.SortFunc(sorted, func(a, b *ent.AlertInstance) int {
		return cmp.Or(a.FiredAt.Compare(b.FiredAt), bytes.Compare(a.ID[:], b.ID[:]))
	})
	return sorted
}

// WindowEnd is a window's effective end and why it ended.
type WindowEnd struct {
	At     time.Time
	Reason ali.EndReason
}

func (e *WindowEnd) IsStoredOn(window *ent.AlertInstance) bool {
	if e == nil || window.EndedAt == nil {
		return e == nil && window.EndedAt == nil && window.EndReason == nil
	}
	return e.At.Equal(*window.EndedAt) && window.EndReason != nil && e.Reason == *window.EndReason
}

// EpisodeSettlement is an episode's effective state as of a time.
type EpisodeSettlement struct {
	// Ends holds each window's effective end in window order; nil while the window is active.
	Ends     []*WindowEnd
	ClosedAt *time.Time
	// NextDeadline is the earliest later time at which settling again changes the result.
	NextDeadline *time.Time
}

// Settle computes the episode's effective state as of asOf from the definition's resolution timeout (0 never
// times out) and the flap grace. A window ends when resolved; otherwise when a later window of its
// instance key starts; otherwise at its timeout. The episode closes at its latest window end plus the
// grace, once every window has ended.
func (ws EpisodeWindows) Settle(timeout, grace time.Duration, asOf time.Time) EpisodeSettlement {
	settlement := EpisodeSettlement{Ends: make([]*WindowEnd, len(ws))}
	var deadlines []time.Time
	successors := make(map[string]time.Time)
	for i := len(ws) - 1; i >= 0; i-- {
		window := ws[i]
		successor, hasSuccessor := successors[window.InstanceKey]
		successors[window.InstanceKey] = window.FiredAt
		if window.ResolvedAt != nil {
			settlement.Ends[i] = &WindowEnd{At: *window.ResolvedAt, Reason: ali.EndReasonResolved}
			continue
		}
		if hasSuccessor && !asOf.Before(successor) {
			settlement.Ends[i] = &WindowEnd{At: successor, Reason: ali.EndReasonSuperseded}
			continue
		}
		if hasSuccessor {
			deadlines = append(deadlines, successor)
		}
		if timeout <= 0 {
			continue
		}
		timeoutAt := window.LastObservedAt.Add(timeout)
		if asOf.Before(timeoutAt) {
			deadlines = append(deadlines, timeoutAt)
		} else {
			settlement.Ends[i] = &WindowEnd{At: timeoutAt, Reason: ali.EndReasonTimeout}
		}
	}

	if closesAt := settlement.closesAt(grace); closesAt != nil {
		if asOf.Before(*closesAt) {
			deadlines = append(deadlines, *closesAt)
		} else {
			settlement.ClosedAt = closesAt
		}
	}
	if len(deadlines) > 0 {
		settlement.NextDeadline = new(slices.MinFunc(deadlines, time.Time.Compare))
	}
	return settlement
}

// closesAt is the latest window end plus the grace once every window has ended, or nil.
func (s EpisodeSettlement) closesAt(grace time.Duration) *time.Time {
	if len(s.Ends) == 0 || slices.Contains(s.Ends, nil) {
		return nil
	}
	lastEnd := slices.MaxFunc(s.Ends, func(a, b *WindowEnd) int {
		return a.At.Compare(b.At)
	})
	return new(lastEnd.At.Add(grace))
}

// Facts describes the windows' stored state as of asOf for an alert signal.
func (ws EpisodeWindows) Facts(asOf time.Time) schematypes.SituationAlertFacts {
	facts := schematypes.SituationAlertFacts{
		InstanceCount:   len(ws),
		ActiveInstances: make([]schematypes.SituationAlertInstanceFacts, 0),
	}
	activeGroups := mapset.NewSet[string]()
	previousByKey := make(map[string]*ent.AlertInstance)
	for _, window := range ws {
		previous, seen := previousByKey[window.InstanceKey]
		if seen && previous.EndReason != nil && *previous.EndReason != ali.EndReasonSuperseded {
			facts.FlapCount++
		}
		previousByKey[window.InstanceKey] = window
		if window.EndReason != nil && *window.EndReason == ali.EndReasonTimeout {
			facts.TimedOutInstanceCount++
		}
		if window.EndedAt == nil {
			activeGroups.Add(window.GroupingKey)
			facts.ActiveInstances = append(facts.ActiveInstances, schematypes.SituationAlertInstanceFacts{
				InstanceKey: window.InstanceKey,
				GroupingKey: window.GroupingKey,
				Labels:      window.Labels,
			})
		}
	}
	slices.SortStableFunc(facts.ActiveInstances, func(a, b schematypes.SituationAlertInstanceFacts) int {
		return cmp.Compare(a.InstanceKey, b.InstanceKey)
	})

	facts.ActiveInstanceCount = len(facts.ActiveInstances)
	facts.Active = facts.ActiveInstanceCount > 0
	facts.ActiveGroupCount = activeGroups.Cardinality()
	facts.ActiveSeconds = int64(ws.FiringDuration(asOf) / time.Second)
	facts.ActiveInstances = facts.ActiveInstances[:min(facts.ActiveInstanceCount, situations.AlertFactsMaxInstances)]
	return facts
}

// HighestSeverity is the highest severity of the windows.
func (ws EpisodeWindows) HighestSeverity() schematypes.SignalSeverity {
	highest := schematypes.SignalSeverityUnknown
	for _, window := range ws {
		if window.Severity.Compare(highest) > 0 {
			highest = window.Severity
		}
	}
	return highest
}

// FiringDuration is the length of the union of the windows' firing intervals, capped at their stored
// ends and at asOf. Overlapping windows count once; gaps and the grace do not count.
func (ws EpisodeWindows) FiringDuration(asOf time.Time) time.Duration {
	var total time.Duration
	var spanStart, spanEnd time.Time
	for _, window := range ws {
		end := asOf
		if window.EndedAt != nil && window.EndedAt.Before(end) {
			end = *window.EndedAt
		}
		if !end.After(window.FiredAt) {
			continue
		}
		if !spanEnd.IsZero() && !window.FiredAt.After(spanEnd) {
			if end.After(spanEnd) {
				spanEnd = end
			}
			continue
		}
		total += spanEnd.Sub(spanStart)
		spanStart, spanEnd = window.FiredAt, end
	}
	return total + spanEnd.Sub(spanStart)
}
