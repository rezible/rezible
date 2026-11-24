package situations

import (
	"time"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	sit "github.com/rezible/rezible/ent/situation"
)

// InvestigationProgress is what a situation's investigation has done, from its stored facts. A notice states
// its State; the situation page reads a started investigation's TurnsState from the investigation's API state.
type InvestigationProgress struct {
	Closed bool
	Muted  bool
	// Started is whether the situation has an investigation.
	Started bool
	// NotStartedReason is why the situation was raised without an investigation, if recorded.
	NotStartedReason *sit.InvestigationNotStartedReason
	// Active is whether one of its turns is queued or running.
	Active bool
	// LatestTurn is the investigation's most recently created turn, or nil before any.
	LatestTurn *TurnOutcome
}

// TurnOutcome is a turn's status and, once it finished, when.
type TurnOutcome struct {
	Status     agentturn.Status
	FinishedAt *time.Time
}

// TurnOutcomeOf is the turn's outcome, or nil for no turn.
func TurnOutcomeOf(turn *ent.AgentTurn) *TurnOutcome {
	if turn == nil {
		return nil
	}
	return &TurnOutcome{Status: turn.Status, FinishedAt: turn.FinishedAt}
}

// InvestigationState is what the investigation did, when there is no report to show.
type InvestigationState string

const (
	InvestigationInProgress       InvestigationState = "in_progress"
	InvestigationFailed           InvestigationState = "failed"
	InvestigationStopped          InvestigationState = "stopped"
	InvestigationNoReport         InvestigationState = "no_report"
	InvestigationNotStartedBudget InvestigationState = "not_started_budget"
	InvestigationNotStartedLimit  InvestigationState = "not_started_limit"
	InvestigationNotStartedMuted  InvestigationState = "not_started_muted"
	InvestigationNotStarted       InvestigationState = "not_started"
)

// State is the first state that applies without a report to show: a started investigation's TurnsState,
// otherwise why it did not start.
func (p *InvestigationProgress) State() InvestigationState {
	if p.Started {
		return TurnsState(p.LatestTurn, p.Active)
	}
	if p.NotStartedReason != nil {
		switch *p.NotStartedReason {
		case sit.InvestigationNotStartedReasonBudget:
			return InvestigationNotStartedBudget
		case sit.InvestigationNotStartedReasonAutomaticLimit:
			return InvestigationNotStartedLimit
		}
	}
	if p.Muted {
		return InvestigationNotStartedMuted
	}
	return InvestigationNotStarted
}

// TurnsState is a started investigation's state from its turns. Only the latest turn counts: a turn that
// completed is "no report", because a completed turn that published one would be shown instead. A started
// investigation is created with its first turn, so one without a latest turn is still being created.
func TurnsState(latest *TurnOutcome, active bool) InvestigationState {
	if active || latest == nil {
		return InvestigationInProgress
	}
	switch latest.Status {
	case agentturn.StatusFailed:
		return InvestigationFailed
	case agentturn.StatusAborted:
		return InvestigationStopped
	default:
		return InvestigationNoReport
	}
}

// LatestUpdateFailed is whether a shown report is followed by a failed turn with nothing queued or running.
func (p *InvestigationProgress) LatestUpdateFailed() bool {
	return !p.Active && p.LatestTurn != nil && p.LatestTurn.Status == agentturn.StatusFailed
}
