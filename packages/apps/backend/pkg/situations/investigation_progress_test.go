package situations

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/ent/agentturn"
	sit "github.com/rezible/rezible/ent/situation"
)

func TestInvestigationProgressState(t *testing.T) {
	turn := func(status agentturn.Status) *TurnOutcome {
		return &TurnOutcome{Status: status}
	}
	limit := new(sit.InvestigationNotStartedReasonAutomaticLimit)
	for _, tc := range []struct {
		name     string
		progress InvestigationProgress
		want     InvestigationState
	}{
		{"a turn is queued or running", InvestigationProgress{Started: true, Active: true, LatestTurn: turn(agentturn.StatusFailed)}, InvestigationInProgress},
		{"the first turn is being created", InvestigationProgress{Started: true}, InvestigationInProgress},
		{"the latest turn failed", InvestigationProgress{Started: true, LatestTurn: turn(agentturn.StatusFailed)}, InvestigationFailed},
		{"the latest turn was stopped", InvestigationProgress{Started: true, LatestTurn: turn(agentturn.StatusAborted)}, InvestigationStopped},
		{"the latest turn completed", InvestigationProgress{Started: true, LatestTurn: turn(agentturn.StatusCompleted)}, InvestigationNoReport},
		{"the budget was used", InvestigationProgress{NotStartedReason: new(sit.InvestigationNotStartedReasonBudget)}, InvestigationNotStartedBudget},
		{"the hourly limit was reached, even when muted", InvestigationProgress{Muted: true, NotStartedReason: limit}, InvestigationNotStartedLimit},
		{"the situation is muted", InvestigationProgress{Muted: true}, InvestigationNotStartedMuted},
		{"no reason was recorded", InvestigationProgress{}, InvestigationNotStarted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.progress.State())
		})
	}
}

func TestInvestigationProgressLatestUpdateFailed(t *testing.T) {
	failed := &TurnOutcome{Status: agentturn.StatusFailed}
	require.True(t, (&InvestigationProgress{Started: true, LatestTurn: failed}).LatestUpdateFailed())
	require.False(t, (&InvestigationProgress{Started: true, Active: true, LatestTurn: failed}).LatestUpdateFailed(),
		"a queued or running turn follows the failure")
	require.False(t, (&InvestigationProgress{Started: true, LatestTurn: &TurnOutcome{Status: agentturn.StatusCompleted}}).LatestUpdateFailed())
}
