package demoprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/integrations"
)

func (i *Integration) MakeProviderEventQuerier(intg *ent.Integration) (rez.ProviderEventQuerier, error) {
	return newEventQuerier(&InstalledIntegration{intg: intg}, i.environments), nil
}

type eventQuerier struct {
	ii           *InstalledIntegration
	environments rez.EnvironmentResolver
}

func newEventQuerier(ci *InstalledIntegration, environments rez.EnvironmentResolver) *eventQuerier {
	return &eventQuerier{ii: ci, environments: environments}
}

func (q *eventQuerier) QueryProviderEvents(ctx context.Context, cursors rez.ProviderEventSourceCursors) iter.Seq2[*rez.ProviderEventQueryResult, error] {
	demoComponents := makeDemoTopologyComponents()
	demoRelationships := makeDemoTopologyRelationships(demoComponents)
	return func(yield func(*rez.ProviderEventQueryResult, error) bool) {
		alerts, alertsErr := q.scopedAlerts(ctx)
		if alertsErr != nil {
			yield(nil, alertsErr)
			return
		}
		deployments, deploymentsErr := q.scopedDeployments(ctx)
		if deploymentsErr != nil {
			yield(nil, deploymentsErr)
			return
		}
		codeChanges := demoCodeChangeEventsAt(q.ii.intg.CreatedAt)
		pullFuncs := []func() bool{
			makeEventPuller(cursors, yield, sourceUsers, demoUserEvents),
			makeEventPuller(cursors, yield, sourceTeams, demoTeamEvents),
			makeEventPuller(cursors, yield, sourceTeamMembers, demoTeamMembershipEvents),
			makeEventPuller(cursors, yield, sourceCodeRepos, demoCodeRepositoryEvents),
			makeEventPuller(cursors, yield, sourceCodeChanges, codeChanges),
			makeEventPuller(cursors, yield, sourceAlerts, alerts),
			makeEventPuller(cursors, yield, sourceIncidents, demoIncidentEvents),
			makeEventPuller(cursors, yield, sourceTopology, demoComponents),
			makeEventPuller(cursors, yield, sourceTopology, demoRelationships),
			makeEventPuller(cursors, yield, sourceDeployments, deployments),
		}
		for _, pullFunc := range pullFuncs {
			if !pullFunc() {
				return
			}
		}
	}
}

// scopedAlerts are the demo alert notifications, each in the environment scope its env label resolves to.
func (q *eventQuerier) scopedAlerts(ctx context.Context) ([]alertObservedPayload, error) {
	alerts := demoAlertEventsAt(q.ii.intg.CreatedAt)
	reported := make([]rez.ReportedEnvironmentScope, len(alerts))
	for i, alert := range alerts {
		reported[i] = alert.reportedEnvironmentScope()
	}
	envScopes, resolveErr := q.environments.ResolveEnvironmentScopes(ctx, q.ii.intg.ID, reported)
	if resolveErr != nil {
		return nil, fmt.Errorf("resolve demo alert environment scopes: %w", resolveErr)
	}
	for i := range alerts {
		alerts[i].EnvironmentScope = envScopes[i]
	}
	return alerts, nil
}

// scopedDeployments are the demo deployment reports, each in the environment scope its environment label resolves to.
func (q *eventQuerier) scopedDeployments(ctx context.Context) ([]deploymentObservedPayload, error) {
	deployments := demoDeploymentEventsAt(q.ii.intg.CreatedAt)
	reported := make([]rez.ReportedEnvironmentScope, len(deployments))
	for i, deployment := range deployments {
		reported[i] = deployment.reportedEnvironmentScope()
	}
	envScopes, resolveErr := q.environments.ResolveEnvironmentScopes(ctx, q.ii.intg.ID, reported)
	if resolveErr != nil {
		return nil, fmt.Errorf("resolve demo deployment environment scopes: %w", resolveErr)
	}
	for i := range deployments {
		deployments[i].EnvironmentScope = envScopes[i]
	}
	return deployments, nil
}

func makeEventPuller[P demoEventPayload](cursors rez.ProviderEventSourceCursors, yield func(*rez.ProviderEventQueryResult, error) bool, source string, payloads []P) func() bool {
	return func() bool {
		if cursor, shouldQuery := integrations.SourceCursor(cursors, source); shouldQuery {
			for ev, evErr := range pullPayloadEvents(source, payloads, cursor) {
				if !yield(ev, evErr) {
					return false
				}
			}
		}
		return true
	}
}

func pullPayloadEvents[P demoEventPayload](source string, items []P, cursor string) iter.Seq2[*rez.ProviderEventQueryResult, error] {
	return func(yield func(*rez.ProviderEventQueryResult, error) bool) {
		for _, p := range items {
			cursorAfter := p.resourceRef()
			providerEventRef := p.resourceRef()
			if incidentEvent, ok := any(p).(interface {
				eventRef() string
				cursorAfter() string
			}); ok {
				providerEventRef = incidentEvent.eventRef()
				cursorAfter = incidentEvent.cursorAfter()
			}
			if cursor != "" && cursorAfter <= cursor {
				continue
			}
			receivedAt := demoObservedAt
			if delivered, ok := any(p).(interface{ receivedAt() time.Time }); ok {
				receivedAt = delivered.receivedAt()
			}
			ev, evErr := makeProviderEvent(source, providerEventRef, receivedAt, p)
			if evErr != nil {
				yield(nil, evErr)
				return
			}
			res := &rez.ProviderEventQueryResult{Event: ev, ProviderEventSourceCursorAfter: new(cursorAfter)}
			if !yield(res, nil) {
				return
			}
		}
	}
}

// makeProviderEvent builds a demo event.
func makeProviderEvent(source, providerEventRef string, receivedAt time.Time, payload demoEventPayload) (rez.ProviderEvent, error) {
	enc, jsonErr := json.Marshal(payload)
	if jsonErr != nil {
		return rez.ProviderEvent{}, fmt.Errorf("marshal demo event: %w", jsonErr)
	}
	ev := rez.ProviderEvent{
		Provider:            ProviderName,
		ProviderNamespace:   integrationName,
		ProviderEventSource: source,
		ProviderEventRef:    providerEventRef,
		ReceivedAt:          receivedAt,
		Attributes:          enc,
	}
	return ev, nil
}
