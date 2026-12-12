package demoprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/watches"
)

func TestDemoIncidentAlertsAreRecentAndOneKeepsFiring(t *testing.T) {
	installedAt := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	latencyResolved := false
	for _, event := range demoAlertEventsAt(installedAt) {
		if event.OccurredAt.After(installedAt) || event.receivedAt().After(installedAt) {
			t.Fatalf("%s lands in the future at %s", event.NotificationRef, event.OccurredAt)
		}
		isIncidentAlert := event.DefinitionRef == demoSearchLatencyFiring.DefinitionRef ||
			event.DefinitionRef == demoElasticsearchCPUFiring.DefinitionRef
		if isIncidentAlert && installedAt.Sub(event.StartedAt) > time.Hour {
			t.Fatalf("incident alert %s started %s before install", event.NotificationRef, installedAt.Sub(event.StartedAt))
		}
		if event.DefinitionRef == demoSearchLatencyFiring.DefinitionRef && event.State == projections.AlertStateResolved {
			latencyResolved = true
		}
	}
	if latencyResolved {
		t.Fatalf("the search latency alert resolves, so its situation would close")
	}
}

// watchedEnvironmentResolver resolves every reported scope to one watched environment.
type watchedEnvironmentResolver struct{}

func (watchedEnvironmentResolver) ResolveEnvironmentScopes(_ context.Context, _ uuid.UUID, reported []rez.ReportedEnvironmentScope) ([]rez.EventEnvironmentScope, error) {
	environmentID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	envScopes := make([]rez.EventEnvironmentScope, len(reported))
	for i, reportedScope := range reported {
		envScopes[i] = rez.EventEnvironmentScope{
			Reported: reportedScope,
			Resolved: &rez.ResolvedEnvironmentScope{
				EnvironmentID: environmentID,
				WatchMode:     environment.WatchModeWatched,
			},
		}
	}
	return envScopes, nil
}

func TestDemoAlertsAreTheSameOnEveryPull(t *testing.T) {
	installedAt := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	installed := &InstalledIntegration{intg: &ent.Integration{CreatedAt: installedAt}}
	querier := newEventQuerier(installed, watchedEnvironmentResolver{})
	pullAlerts := func(cursors rez.ProviderEventSourceCursors) map[string]rez.ProviderEvent {
		alerts := make(map[string]rez.ProviderEvent)
		for result, pullErr := range querier.QueryProviderEvents(t.Context(), cursors) {
			if pullErr != nil {
				t.Fatalf("pull demo events: %v", pullErr)
			}
			if result.Event.ProviderEventSource == sourceAlerts {
				alerts[result.Event.ProviderEventRef] = result.Event
			}
		}
		return alerts
	}
	startedAt := func(alert rez.ProviderEvent) time.Time {
		var payload alertObservedPayload
		if decodeErr := json.Unmarshal(alert.Attributes, &payload); decodeErr != nil {
			t.Fatalf("decode demo alert %s: %v", alert.ProviderEventRef, decodeErr)
		}
		return payload.StartedAt
	}

	all := pullAlerts(rez.ProviderEventSourceCursors{})
	// A later pull resumes after the CPU alert fired, before its resolve was delivered.
	resumeAfter := rez.ProviderEventSourceCursors{sourceAlerts: demoElasticsearchCPUFiring.cursorAfter()}
	resumed := pullAlerts(resumeAfter)

	if len(resumed) == 0 || len(resumed) >= len(all) {
		t.Fatalf("the resumed pull delivered %d of %d alerts; want some but not all", len(resumed), len(all))
	}
	for ref, later := range resumed {
		first, delivered := all[ref]
		if !delivered {
			t.Fatalf("the resumed pull delivered %s, which the first pull did not", ref)
		}
		if !bytes.Equal(first.Attributes, later.Attributes) || !first.ReceivedAt.Equal(later.ReceivedAt) {
			t.Fatalf("%s differs between pulls", ref)
		}
	}

	firing := all[demoElasticsearchCPUFiring.eventRef()]
	resolved, delivered := resumed[resolvedDemoAlert(demoElasticsearchCPUFiring, demoIncidentAlertsEnd).eventRef()]
	if !delivered {
		t.Fatalf("the resumed pull did not deliver the CPU alert's resolve")
	}
	if !startedAt(firing).Equal(startedAt(resolved)) {
		t.Fatalf("the CPU alert's resolve started at %s, its firing at %s", startedAt(resolved), startedAt(firing))
	}
	if !resolved.ReceivedAt.Equal(installedAt.Add(-time.Minute)) {
		t.Fatalf("the last incident alert notification was received at %s; want a minute before install", resolved.ReceivedAt)
	}
}

func TestDemoRolloutPrecedesIncidentAlertsAndMatchesPR1842(t *testing.T) {
	installedAt := time.Date(2026, 10, 6, 12, 0, 35, 0, time.UTC)
	pr := demoCodeChangeEventsAt(installedAt)[0]
	rollout := demoDeploymentEventsAt(installedAt)[0]

	if pr.Merge.Number != 1842 || pr.Merge.MergeCommitSha != rollout.Sha {
		t.Fatalf("PR #%d merge SHA %q does not match rollout SHA %q", pr.Merge.Number, pr.Merge.MergeCommitSha, rollout.Sha)
	}
	if !pr.MergedAt.Before(rollout.StartedAt) || !rollout.StartedAt.Before(rollout.FinishedAt) {
		t.Fatalf("expected merge (%s) < start (%s) < finish (%s)", pr.MergedAt, rollout.StartedAt, rollout.FinishedAt)
	}
	windows, placed := watches.PlaceWindows(&rollout.StartedAt, &rollout.FinishedAt)
	if !placed {
		t.Fatalf("expected watch windows to place")
	}
	for _, alert := range demoAlertEventsAt(installedAt) {
		if alert.DefinitionRef != demoSearchLatencyFiring.DefinitionRef && alert.DefinitionRef != demoElasticsearchCPUFiring.DefinitionRef {
			continue
		}
		if alert.StartedAt.Before(windows.EvalEnd) {
			t.Fatalf("incident alert %s starts at %s inside watch window ending %s", alert.DefinitionRef, alert.StartedAt, windows.EvalEnd)
		}
	}
}
