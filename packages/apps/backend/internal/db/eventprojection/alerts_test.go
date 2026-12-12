package eventprojection

import (
	"context"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"time"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"

	"github.com/rezible/rezible/ent"
	ad "github.com/rezible/rezible/ent/alertdefinition"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	"github.com/rezible/rezible/pkg/projections"
)

// watchedScope is the tenant's production environment, which is watched.
func (f *projectionServiceFixture) watchedScope(ctx context.Context) rez.EventEnvironmentScope {
	productionID := f.s.ProductionEnvironmentID(ctx, f.tdb)
	return rez.EventEnvironmentScope{
		Resolved: &rez.ResolvedEnvironmentScope{
			EnvironmentID: productionID,
			WatchMode:     environment.WatchModeWatched,
		},
	}
}

// passiveScope is a staging environment, which is not watched. Every call returns the same environment.
func (f *projectionServiceFixture) passiveScope(ctx context.Context) rez.EventEnvironmentScope {
	queryStaging := f.tdb.Client(ctx).Environment.Query().
		Where(environment.IsProduction(false))
	stagingID, queryErr := queryStaging.OnlyID(ctx)
	if ent.IsNotFound(queryErr) {
		createStaging := f.tdb.Client(ctx).Environment.Create().
			SetDisplayName("Staging").
			SetIsProduction(false).
			SetWatchMode(environment.WatchModePassive)
		var staging *ent.Environment
		staging, queryErr = createStaging.Save(ctx)
		if staging != nil {
			stagingID = staging.ID
		}
	}
	f.s.Require().NoError(queryErr)
	return rez.EventEnvironmentScope{
		Resolved: &rez.ResolvedEnvironmentScope{
			EnvironmentID: stagingID,
			WatchMode:     environment.WatchModePassive,
		},
	}
}

// createAlertProjectionEvent stores the notification, in the watched production environment unless the
// attributes already give it a resolved environment scope or mark it unresolved via a reported value.
func (f *projectionServiceFixture) createAlertProjectionEvent(ctx context.Context, subjectRef string, occurredAt time.Time, attrs projections.AlertInstanceEventAttributes) *ent.NormalizedEvent {
	if attrs.EnvironmentScope.Resolved == nil && attrs.EnvironmentScope.Reported.Environment == "" {
		attrs.EnvironmentScope = f.watchedScope(ctx)
	}
	encoded, encodeErr := projections.EncodeAttributes(attrs)
	f.s.Require().NoError(encodeErr)

	createEvent := f.tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("projection-tests").
		SetProviderResourceRef(subjectRef).
		SetProviderEventSource("alerts").
		SetProviderEventRef("alert-event-" + uuid.NewString()).
		SetKind(projections.KindAlertInstance).
		SetOccurredAt(occurredAt).
		SetLastOccurredAt(occurredAt).
		SetReceivedAt(occurredAt).
		SetAttributes(encoded)
	event, saveErr := createEvent.Save(ctx)
	f.s.Require().NoError(saveErr)

	return event
}

func (s *ProjectionServiceSuite) TestAlertProjectionCreatesUpdatesAndRecordsEvidence() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	service := f.projectionService()

	startedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	attrs := projections.AlertInstanceEventAttributes{
		Title:       "Search latency high",
		Description: "p95 latency above threshold",
		Definition:  "latency > 2000",
		Expression:  "histogram_quantile(0.95, rate(latency_bucket[5m])) > 2000",
		State:       projections.AlertStateFiring,
		Severity:    "warning",
		StartedAt:   startedAt,
		ObservedEntities: []projections.EntityObservation{{
			Ref: rez.ProviderResourceRef{
				Provider:          "test",
				ProviderNamespace: "projection-tests",
				ResourceRef:       "search-api",
			},
			Category:    kne.CategoryContainer,
			Kind:        "service",
			DisplayName: "Search API",
		}},
	}
	attrs.ExpressionOrigin = "http://prometheus:9090"
	first := f.createAlertProjectionEvent(ctx, "alert-1", startedAt, attrs)

	_, projectErr := s.runProjection(ctx, service, first)
	s.Require().NoError(projectErr)

	_, projectErr = s.runProjection(ctx, service, first)
	s.Require().NoError(projectErr)

	alerts, alertsErr := client.AlertDefinition.Query().All(ctx)
	s.Require().NoError(alertsErr)
	s.Require().Len(alerts, 1)
	s.Equal(attrs.Title, alerts[0].Title)
	s.Equal(attrs.Expression, alerts[0].Expression)
	s.Equal(attrs.ExpressionOrigin, alerts[0].ExpressionOrigin)
	s.NotNil(alerts[0].KnowledgeEntityID)

	attrs.Title = "Search latency critical"
	attrs.Expression = ""
	attrs.ExpressionOrigin = ""
	second := f.createAlertProjectionEvent(ctx, "alert-1", startedAt.Add(time.Minute), attrs)
	_, projectErr = s.runProjection(ctx, service, second)
	s.Require().NoError(projectErr)

	queryUpdated := client.AlertDefinition.Query().
		Where(ad.KnowledgeEntityID(*alerts[0].KnowledgeEntityID))
	updated, updatedErr := queryUpdated.Only(ctx)
	s.Require().NoError(updatedErr)
	s.Equal("Search latency critical", updated.Title)
	s.Empty(updated.Expression, "a newer notification without an expression clears it")
	s.Empty(updated.ExpressionOrigin)

	evidenceCount, evidenceCountErr := client.KnowledgeEvidence.Query().Count(ctx)
	s.Require().NoError(evidenceCountErr)
	s.Equal(6, evidenceCount)
	queryKnowledgeRelationship := client.KnowledgeRelationship.Query().
		Where(knr.PredicateEQ(knr.PredicateObserves))
	knowledgeRelationshipCount, knowledgeRelationshipCountErr := queryKnowledgeRelationship.Count(ctx)
	s.Require().NoError(knowledgeRelationshipCountErr)

	s.Equal(1, knowledgeRelationshipCount)
}

func (s *ProjectionServiceSuite) TestAlertEntityCarriesRunbookURL() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	attrs := projections.AlertInstanceEventAttributes{
		Title:      "CheckoutHighErrorRate",
		Definition: "error_rate > 0.05",
		RunbookURL: "https://runbooks.example.com/checkout-high-error-rate",
		State:      projections.AlertStateFiring,
		Severity:   "critical",
		StartedAt:  linkingTestTime,
	}
	event := f.createAlertProjectionEvent(ctx, "alert:checkout", linkingTestTime, attrs)

	_, projectErr := s.runProjection(ctx, service, event)
	s.Require().NoError(projectErr)

	alerts := f.entitiesOfKind(ctx, kne.CategorySignal, knowledgegraph.EntityKindAlert)
	s.Require().Len(alerts, 1)
	s.Equal(map[string]any{
		"definition":  attrs.Definition,
		"runbook_url": attrs.RunbookURL,
	}, alerts[0].State.Properties)
}

func (s *ProjectionServiceSuite) TestAlertOutsideAWatchedEnvironmentOnlySettlesAnOpenWindow() {
	startedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	notification := func(state string, envScope rez.EventEnvironmentScope) projections.AlertInstanceEventAttributes {
		attrs := projections.AlertInstanceEventAttributes{
			Title:            "Search latency high",
			State:            state,
			InstanceID:       "search-latency",
			Severity:         "warning",
			StartedAt:        startedAt,
			EnvironmentScope: envScope,
			ObservedEntities: []projections.EntityObservation{{
				Ref:         rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "projection-tests", ResourceRef: "search-api"},
				Category:    kne.CategoryContainer,
				Kind:        "service",
				DisplayName: "Search API",
			}},
		}
		if state == projections.AlertStateResolved {
			attrs.EndedAt = new(startedAt.Add(5 * time.Minute))
		}
		return attrs
	}
	unresolved := rez.EventEnvironmentScope{Reported: rez.ReportedEnvironmentScope{Environment: "unknown"}}

	s.Run("records nothing new", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()
		for _, state := range []string{projections.AlertStateFiring, projections.AlertStateResolved} {
			for _, envScope := range []rez.EventEnvironmentScope{f.passiveScope(ctx), unresolved} {
				event := f.createAlertProjectionEvent(ctx, "alert-1", startedAt.Add(time.Minute), notification(state, envScope))
				_, projectErr := s.runProjection(ctx, service, event)
				s.Require().NoError(projectErr, "the notification is a successful no-op")
			}
		}

		definitions, definitionsErr := tdb.Client(ctx).AlertDefinition.Query().Count(ctx)
		s.Require().NoError(definitionsErr)
		s.Zero(definitions)
		entities, entitiesErr := tdb.Client(ctx).KnowledgeEntity.Query().Count(ctx)
		s.Require().NoError(entitiesErr)
		s.Zero(entities, "the notifications write nothing to the graph")
	})

	s.Run("a resolution settles the window it pinned", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()
		firing := f.createAlertProjectionEvent(ctx, "alert-1", startedAt.Add(time.Minute), notification(projections.AlertStateFiring, rez.EventEnvironmentScope{}))
		_, firingErr := s.runProjection(ctx, service, firing)
		s.Require().NoError(firingErr)
		evidenceBefore, beforeErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
		s.Require().NoError(beforeErr)

		// The alias was removed while the alert fired, so its resolution is unresolved.
		resolved := f.createAlertProjectionEvent(ctx, "alert-1", startedAt.Add(5*time.Minute), notification(projections.AlertStateResolved, unresolved))
		_, resolvedErr := s.runProjection(ctx, service, resolved)
		s.Require().NoError(resolvedErr)

		queryWindow := tdb.Client(ctx).AlertInstance.Query().WithEpisode()
		window, windowErr := queryWindow.Only(ctx)
		s.Require().NoError(windowErr)
		s.Require().NotNil(window.ResolvedAt)
		s.True(startedAt.Add(5 * time.Minute).Equal(*window.ResolvedAt))
		s.Equal(s.ProductionEnvironmentID(ctx, tdb), window.Edges.Episode.EnvironmentID, "the window stays in its episode's place")
		evidenceAfter, afterErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
		s.Require().NoError(afterErr)
		s.Equal(evidenceBefore, evidenceAfter, "settling writes nothing to the graph")

		later := notification(projections.AlertStateResolved, unresolved)
		later.EndedAt = new(startedAt.Add(10 * time.Minute))
		again := f.createAlertProjectionEvent(ctx, "alert-1", startedAt.Add(10*time.Minute), later)
		_, againErr := s.runProjection(ctx, service, again)
		s.Require().NoError(againErr)
		queryClosed := tdb.Client(ctx).AlertInstance.Query().WithEvents()
		closed, closedErr := queryClosed.Only(ctx)
		s.Require().NoError(closedErr)
		s.True(window.EndedAt.Equal(*closed.EndedAt), "a closed window is not settled again")
		s.Len(closed.Edges.Events, 2)
	})
}
