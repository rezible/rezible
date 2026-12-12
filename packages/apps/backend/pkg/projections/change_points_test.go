package projections

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/ent"
)

func TestChangePointEventAfter(t *testing.T) {
	at := time.Date(2026, 10, 7, 14, 0, 0, 0, time.UTC)
	tests := []struct {
		name                          string
		kind                          string
		incomingStatus, currentStatus string
		incomingAt, currentAt         time.Time
		incomingID, currentID         byte
		after                         bool
	}{
		{"a later started status loses to a terminal status", KindDeployment, "started", "succeeded", at.Add(time.Minute), at, 2, 1, false},
		{"a terminal status wins over a later started status", KindDeployment, "succeeded", "started", at, at.Add(time.Minute), 1, 2, true},
		{"the later of two terminal statuses wins", KindDeployment, "succeeded", "failed", at.Add(time.Minute), at, 1, 2, true},
		{"terminal wins over started with a lower ID", KindDeployment, "failed", "started", at, at, 1, 2, true},
		{"started loses to terminal with a greater ID", KindDeployment, "started", "succeeded", at, at, 2, 1, false},
		{"two terminal statuses fall to the greater ID", KindDeployment, "failed", "succeeded", at, at, 2, 1, true},
		{"two terminal statuses, lower ID", KindDeployment, "succeeded", "failed", at, at, 1, 2, false},
		{"two started statuses fall to the greater ID", KindDeployment, "started", "started", at, at, 2, 1, true},
		{"the same event", KindDeployment, "succeeded", "succeeded", at, at, 1, 1, false},
		{"equal merge times fall to the greater ID", KindCodeChange, "", "", at, at, 2, 1, true},
		{"equal merge times, lower ID", KindCodeChange, "", "", at, at, 1, 2, false},
		{"earlier merge", KindCodeChange, "", "", at, at.Add(time.Minute), 2, 1, false},
		{"status counts only for deployments", KindCodeChange, "succeeded", "started", at, at, 1, 2, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			incoming := &ent.NormalizedEvent{
				ID:         uuid.UUID{15: tc.incomingID},
				Kind:       tc.kind,
				Attributes: fmt.Appendf(nil, `{"status":%q}`, tc.incomingStatus),
			}
			current := &ent.NormalizedEvent{
				ID:         uuid.UUID{15: tc.currentID},
				Kind:       tc.kind,
				Attributes: fmt.Appendf(nil, `{"status":%q}`, tc.currentStatus),
			}
			require.Equal(t, tc.after, ChangePointEventAfter(incoming, tc.incomingAt, current, tc.currentAt))
		})
	}
}

// testPhase is one phase of a rollout for NewDeploymentRollout: its event, with the event ID ranking it among
// phases at the same time and status, and what its evidence resolved to.
type testPhase struct {
	id         byte
	attributes DeploymentEventAttributes
	occurredAt time.Time
	receivedAt time.Time
	hasSubject bool
	repository *uuid.UUID
}

func (p testPhase) phase(t *testing.T) DeploymentPhase {
	encoded, encodeErr := json.Marshal(p.attributes)
	require.NoError(t, encodeErr)
	event := &ent.NormalizedEvent{
		ID:         uuid.UUID{15: p.id},
		Kind:       KindDeployment,
		OccurredAt: p.occurredAt,
		ReceivedAt: p.receivedAt,
		Attributes: encoded,
	}
	return DeploymentPhase{
		Event:              &DeploymentEvent{Event: event, Attributes: p.attributes},
		HasSubject:         p.hasSubject,
		RepositoryEntityID: p.repository,
	}
}

// permutations returns every order of the phases.
func permutations(phases []DeploymentPhase) [][]DeploymentPhase {
	if len(phases) <= 1 {
		return [][]DeploymentPhase{phases}
	}
	var orders [][]DeploymentPhase
	for index := range phases {
		rest := slices.Concat(phases[:index], phases[index+1:])
		for _, order := range permutations(rest) {
			orders = append(orders, append([]DeploymentPhase{phases[index]}, order...))
		}
	}
	return orders
}

func TestDeploymentRolloutFactsComeFromTheHighestRankedPhaseStatingThem(t *testing.T) {
	at := time.Date(2026, 10, 7, 14, 0, 0, 0, time.UTC)
	startedAt := at.Add(-5 * time.Minute)
	firstRepository, secondRepository := uuid.UUID{1}, uuid.UUID{2}
	failedAt, succeededAt := at.Add(time.Minute), at
	phases := []DeploymentPhase{
		testPhase{
			id:         1,
			attributes: DeploymentEventAttributes{Status: DeploymentStatusStarted, StartedAt: &startedAt, Sha: "start-sha", Version: "v1", URL: "https://ci.test/start"},
			occurredAt: startedAt,
			receivedAt: at.Add(10 * time.Minute),
			hasSubject: true,
			repository: &firstRepository,
		}.phase(t),
		testPhase{
			id:         2,
			attributes: DeploymentEventAttributes{Status: DeploymentStatusSucceeded, FinishedAt: &succeededAt, Sha: "succeeded-sha"},
			occurredAt: succeededAt,
			receivedAt: at,
			hasSubject: true,
			repository: &secondRepository,
		}.phase(t),
		// The later failure ranks highest and states only its status.
		testPhase{
			id:         3,
			attributes: DeploymentEventAttributes{Status: DeploymentStatusFailed, FinishedAt: &failedAt},
			occurredAt: failedAt,
			receivedAt: at.Add(time.Minute),
		}.phase(t),
	}
	for _, order := range permutations(phases) {
		rollout := NewDeploymentRollout(order)
		require.Equal(t, uuid.UUID{15: 3}, rollout.LatestEventID)
		require.Equal(t, DeploymentStatusFailed, rollout.Status)
		require.Equal(t, &failedAt, rollout.FinishedAt)
		require.Equal(t, "succeeded-sha", rollout.RevisionSha, "the highest ranked phase with a revision")
		require.Equal(t, "v1", rollout.VersionLabel, "only the start states a version")
		require.Equal(t, "https://ci.test/start", rollout.URL)
		require.Equal(t, &secondRepository, rollout.RepositoryEntityID)
		require.Equal(t, &uuid.UUID{15: 2}, rollout.SubjectEventID, "the highest ranked phase naming the service")
		require.Equal(t, &startedAt, rollout.StartedAt)
		require.False(t, rollout.StartedAtFromReceipt)
		require.True(t, at.Equal(rollout.FirstObservedAt))
		require.Nil(t, rollout.EffectiveAt, "a failed rollout records only the attempt")
	}
}

func TestDeploymentRolloutStartAndEffectiveTime(t *testing.T) {
	at := time.Date(2026, 10, 7, 14, 0, 0, 0, time.UTC)
	reportedStart, finishedAt := at.Add(-5*time.Minute), at
	started := func(startedAt *time.Time, receivedAt time.Time) testPhase {
		return testPhase{id: 1, attributes: DeploymentEventAttributes{Status: DeploymentStatusStarted, StartedAt: startedAt}, occurredAt: receivedAt, receivedAt: receivedAt, hasSubject: true}
	}
	succeeded := func(startedAt *time.Time) testPhase {
		return testPhase{id: 2, attributes: DeploymentEventAttributes{Status: DeploymentStatusSucceeded, StartedAt: startedAt, FinishedAt: &finishedAt}, occurredAt: finishedAt, receivedAt: finishedAt, hasSubject: true}
	}
	beforeFinish, afterFinish := at.Add(-2*time.Minute), at.Add(2*time.Minute)
	// Another start report of the rollout, such as a retried step's.
	restarted := func(startedAt *time.Time, receivedAt time.Time) testPhase {
		phase := started(startedAt, receivedAt)
		phase.id = 3
		return phase
	}
	tests := []struct {
		name        string
		phases      []testPhase
		startedAt   *time.Time
		fromReceipt bool
		effectiveAt *time.Time
	}{
		{"a reported start is the start", []testPhase{started(&reportedStart, at.Add(time.Hour)), succeeded(nil)}, &reportedStart, false, nil},
		{"a reported start beats an earlier receipt", []testPhase{started(nil, at.Add(-time.Hour)), succeeded(&reportedStart)}, &reportedStart, false, nil},
		{"a start received before the finish stands in for it", []testPhase{started(nil, beforeFinish), succeeded(nil)}, &beforeFinish, true, nil},
		{"a start received after the finish is no start", []testPhase{started(nil, afterFinish), succeeded(nil)}, nil, false, nil},
		{"a start received with no finish is the start", []testPhase{started(nil, afterFinish)}, &afterFinish, true, nil},
		{"a reported start after the finish is no start", []testPhase{started(&afterFinish, afterFinish), succeeded(nil)}, nil, false, nil},
		{"an earlier reported start fills in for one after the finish", []testPhase{started(&afterFinish, afterFinish), succeeded(nil), restarted(&reportedStart, at.Add(time.Hour))}, &reportedStart, false, nil},
		{"a start at the finish is an exact effective time", []testPhase{succeeded(&finishedAt)}, &finishedAt, false, &finishedAt},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			phases := make([]DeploymentPhase, len(tc.phases))
			for index, phase := range tc.phases {
				phases[index] = phase.phase(t)
			}
			for _, order := range permutations(phases) {
				rollout := NewDeploymentRollout(order)
				require.Equal(t, tc.startedAt, rollout.StartedAt)
				require.Equal(t, tc.fromReceipt, rollout.StartedAtFromReceipt)
				require.Equal(t, tc.effectiveAt, rollout.EffectiveAt)
			}
		})
	}
}

func TestDeploymentRolloutWithoutASubject(t *testing.T) {
	at := time.Date(2026, 10, 7, 14, 0, 0, 0, time.UTC)
	finish := testPhase{id: 1, attributes: DeploymentEventAttributes{Status: DeploymentStatusSucceeded, FinishedAt: &at}, occurredAt: at, receivedAt: at}
	require.Nil(t, NewDeploymentRollout([]DeploymentPhase{finish.phase(t)}).SubjectEventID, "a status-only phase names nothing deployed")
}
