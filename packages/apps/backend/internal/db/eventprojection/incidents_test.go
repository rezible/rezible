package eventprojection

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	incsev "github.com/rezible/rezible/ent/incidentseverity"
	inctype "github.com/rezible/rezible/ent/incidenttype"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/projections"
)

func (f *projectionServiceFixture) createIncidentProjectionEvent(ctx context.Context, subjectRef string, occurredAt time.Time, attrs projections.IncidentEventAttributes) *ent.NormalizedEvent {
	encoded, encodedErr := projections.EncodeAttributes(attrs)
	f.s.Require().NoError(encodedErr)

	createEvent := f.tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("projection-tests").
		SetProviderResourceRef(subjectRef).
		SetProviderEventSource("incidents").
		SetProviderEventRef("incident-event-" + uuid.NewString()).
		SetKind(projections.KindIncident).
		SetOccurredAt(occurredAt).
		SetLastOccurredAt(occurredAt).
		SetReceivedAt(occurredAt).
		SetAttributes(encoded)
	event, eventErr := createEvent.Save(ctx)
	f.s.Require().NoError(eventErr)

	return event
}

func (s *ProjectionServiceSuite) TestIncidentProjectionObservesCreateChangeAndRepeat() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)

	projector := f.projectionService()

	openedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	sourceUpdatedAt := openedAt
	attrs := projections.IncidentEventAttributes{
		Title:           "Search outage",
		Summary:         "Search requests are failing.",
		SeverityRef:     "SEV-1",
		TypeRef:         "Customer Impact",
		OpenedAt:        openedAt,
		SourceUpdatedAt: &sourceUpdatedAt,
	}
	first := f.createIncidentProjectionEvent(ctx, "incident-1", openedAt, attrs)

	_, projErr := s.runProjection(ctx, projector, first)
	s.Require().NoError(projErr)

	queryCreated := tdb.Client(ctx).Incident.Query().
		Where(incident.Title(attrs.Title))
	created, createdErr := queryCreated.Only(ctx)
	s.Require().NoError(createdErr)
	s.True(created.OpenedAt.Equal(openedAt))
	s.Equal("INC-1", created.Reference())

	_, projErr = s.runProjection(ctx, projector, first)
	s.Require().NoError(projErr)

	attrs.Title = "Search outage updated"
	updatedSourceAt := sourceUpdatedAt.Add(time.Minute)
	attrs.SourceUpdatedAt = &updatedSourceAt
	second := f.createIncidentProjectionEvent(ctx, "incident-1", openedAt.Add(time.Minute), attrs)

	_, projSecondErr := s.runProjection(ctx, projector, second)
	s.Require().NoError(projSecondErr)

	observed, observedErr := tdb.Client(ctx).Incident.Query().Only(ctx)
	s.Require().NoError(observedErr)
	s.Equal(created.ID, observed.ID)
	s.Equal(attrs.Title, observed.Title)

	querySeverityCount := tdb.Client(ctx).IncidentSeverity.Query().
		Where(incsev.Name("SEV-1"))
	severityCount, severityCountErr := querySeverityCount.Count(ctx)
	s.Require().NoError(severityCountErr)
	s.Equal(1, severityCount)

	queryTypeCount := tdb.Client(ctx).IncidentType.Query().
		Where(inctype.Name("Customer Impact"))
	typeCount, typeCountErr := queryTypeCount.Count(ctx)
	s.Require().NoError(typeCountErr)
	s.Equal(1, typeCount)
}

func (s *ProjectionServiceSuite) TestIncidentProjectionKeepsProviderSeverityRank() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)

	projector := f.projectionService()

	openedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	attrs := projections.IncidentEventAttributes{
		Title:       "Search outage",
		SeverityRef: "SEV-2",
		TypeRef:     "Customer Impact",
		OpenedAt:    openedAt,
	}
	unranked := f.createIncidentProjectionEvent(ctx, "incident-1", openedAt, attrs)
	_, projErr := s.runProjection(ctx, projector, unranked)
	s.Require().NoError(projErr)

	created, createdErr := tdb.Client(ctx).IncidentSeverity.Query().Only(ctx)
	s.Require().NoError(createdErr)
	s.Equal(0, created.Rank)

	rank := 2
	attrs.SeverityRank = &rank
	ranked := f.createIncidentProjectionEvent(ctx, "incident-1", openedAt.Add(time.Minute), attrs)
	_, projRankedErr := s.runProjection(ctx, projector, ranked)
	s.Require().NoError(projRankedErr)

	updated, updatedErr := tdb.Client(ctx).IncidentSeverity.Query().Only(ctx)
	s.Require().NoError(updatedErr)
	s.Equal(created.ID, updated.ID)
	s.Equal(2, updated.Rank)
}

// incidentSnapshot is a provider snapshot of the incident opened at 10:00, updated at the given minute after it.
func incidentSnapshot(title string, updatedMinute int, resolvedMinute *int) projections.IncidentEventAttributes {
	openedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	attrs := projections.IncidentEventAttributes{
		Title:           title,
		SeverityRef:     "SEV-1",
		TypeRef:         "Customer Impact",
		OpenedAt:        openedAt,
		SourceUpdatedAt: new(openedAt.Add(time.Duration(updatedMinute) * time.Minute)),
	}
	if resolvedMinute != nil {
		attrs.ResolvedAt = new(openedAt.Add(time.Duration(*resolvedMinute) * time.Minute))
	}
	return attrs
}

func (s *ProjectionServiceSuite) TestIncidentProjectionFollowsTheProviderTime() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	projector := f.projectionService()
	client := tdb.Client(ctx)
	openedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	project := func(occurredAt time.Time, attrs projections.IncidentEventAttributes) error {
		_, projectErr := s.runProjection(ctx, projector, f.createIncidentProjectionEvent(ctx, "incident-1", occurredAt, attrs))
		return projectErr
	}
	load := func() *ent.Incident {
		return client.Incident.Query().
			WithMilestones().
			WithRetrospective().
			OnlyX(ctx)
	}

	s.Require().NoError(project(openedAt, incidentSnapshot("Search outage", 60, nil)))
	s.Require().NoError(project(openedAt, incidentSnapshot("Search outage", 65, nil)))
	s.True(load().ProviderObservedAt.Equal(openedAt.Add(65*time.Minute)), "a newer unchanged snapshot is recorded")

	delayed := incidentSnapshot("Search outage, resolved", 30, new(30))
	delayed.SeverityRef = "SEV-delayed"
	s.Require().NoError(project(openedAt, delayed))
	unchanged := load()
	s.Equal("Search outage", unchanged.Title, "an older snapshot changes no details")
	s.Equal(incident.ResponseStateStarted, unchanged.ResponseState)
	s.Empty(unchanged.Edges.Milestones)
	s.Nil(unchanged.Edges.Retrospective)
	s.True(unchanged.ProviderObservedAt.Equal(openedAt.Add(65 * time.Minute)))
	s.False(client.IncidentSeverity.Query().Where(incsev.Name("SEV-delayed")).ExistX(ctx), "an older snapshot upserts no severity")

	// The provider reports a resolution time after its update time.
	s.Require().NoError(project(openedAt, incidentSnapshot("Search outage", 90, new(95))))
	resolved := load()
	s.Equal(incident.ResponseStateResolved, resolved.ResponseState, "a resolution-only change is projected")
	s.True(resolved.ResolvedAt.Equal(openedAt.Add(95 * time.Minute)))
	s.NotNil(resolved.Edges.Retrospective)

	// stale projects a stale snapshot under a new severity and type, and checks it upserted neither.
	stale := func(occurredAt time.Time, attrs projections.IncidentEventAttributes) {
		attrs.SeverityRef = "SEV-" + uuid.NewString()
		attrs.TypeRef = "Type " + uuid.NewString()
		s.Require().NoError(project(occurredAt, attrs))
		s.False(client.IncidentSeverity.Query().Where(incsev.Name(attrs.SeverityRef)).ExistX(ctx), "a stale snapshot upserts no severity")
		s.False(client.IncidentType.Query().Where(inctype.Name(attrs.TypeRef)).ExistX(ctx), "a stale snapshot upserts no type")
	}

	s.Run("an unresolved snapshot before the recorded resolution is stale", func() {
		stale(openedAt, incidentSnapshot("Search outage, reopened early", 93, nil))
		kept := load()
		s.Equal(incident.ResponseStateResolved, kept.ResponseState)
		s.Equal("Search outage", kept.Title)
		s.True(kept.ProviderObservedAt.Equal(openedAt.Add(90 * time.Minute)))
	})

	s.Run("without a provider update time, the event time orders snapshots", func() {
		untimed := incidentSnapshot("Search outage", 0, nil)
		untimed.SourceUpdatedAt = nil
		s.Require().NoError(project(openedAt.Add(85*time.Minute), untimed))
		s.Equal(incident.ResponseStateResolved, load().ResponseState, "an event before the latest snapshot is stale")
		s.Require().NoError(project(openedAt.Add(120*time.Minute), untimed))
		s.Equal(incident.ResponseStateStarted, load().ResponseState, "a later event reopens the incident")
	})

	s.Run("a resolution before the reopening is stale", func() {
		stale(openedAt, incidentSnapshot("Search outage, resolved again", 130, new(95)))
		kept := load()
		s.Equal(incident.ResponseStateStarted, kept.ResponseState)
		s.True(kept.ProviderObservedAt.Equal(openedAt.Add(120 * time.Minute)))
	})

	s.Run("a snapshot without any provider time is rejected", func() {
		untimed := incidentSnapshot("Search outage, untimed", 0, nil)
		untimed.SourceUpdatedAt = nil
		projectErr := project(time.Time{}, untimed)
		s.Equal(errs.CodeInvalidInput, errs.CodeOf(projectErr))
		s.Equal("Search outage", load().Title)
	})

	s.Run("a replay within a microsecond of the resolution cannot reopen", func() {
		// The provider's time has nanoseconds, which the database does not store.
		at := openedAt.Add(140*time.Minute + 700*time.Nanosecond)
		resolution := incidentSnapshot("Search outage", 0, nil)
		resolution.SourceUpdatedAt = &at
		resolution.ResolvedAt = &at
		s.Require().NoError(project(openedAt, resolution))
		s.Equal(incident.ResponseStateResolved, load().ResponseState)
		replay := incidentSnapshot("Search outage", 0, nil)
		replay.SourceUpdatedAt = &at
		s.Require().NoError(project(openedAt, replay))
		s.Equal(incident.ResponseStateResolved, load().ResponseState)
	})
}

func (s *ProjectionServiceSuite) TestConcurrentIncidentProjectionsKeepTheLatestSnapshot() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	projector := f.projectionService()
	openedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	// Each snapshot of the incident not yet imported ranks its severity differently.
	var events []*ent.NormalizedEvent
	for minute := 10; minute <= 60; minute += 10 {
		var resolvedMinute *int
		if minute == 60 {
			resolvedMinute = new(55)
		}
		attrs := incidentSnapshot(fmt.Sprintf("Search outage at %d", minute), minute, resolvedMinute)
		attrs.SeverityRank = new(minute / 10)
		events = append(events, f.createIncidentProjectionEvent(ctx, "incident-1", openedAt, attrs))
	}
	slices.Reverse(events)

	var wg sync.WaitGroup
	projectErrs := make([]error, len(events))
	for i, event := range events {
		wg.Go(func() {
			_, projectErrs[i] = s.runProjection(ctx, projector, event)
		})
	}
	wg.Wait()
	for _, projectErr := range projectErrs {
		s.Require().NoError(projectErr)
	}

	latest := tdb.Client(ctx).Incident.Query().
		WithMilestones().
		WithSeverity().
		OnlyX(ctx)
	s.Equal("Search outage at 60", latest.Title)
	s.True(latest.ProviderObservedAt.Equal(openedAt.Add(60 * time.Minute)))
	s.Equal(incident.ResponseStateResolved, latest.ResponseState)
	s.Len(latest.Edges.Milestones, 1)
	s.Equal(6, latest.Edges.Severity.Rank, "the latest snapshot's rank")
}
