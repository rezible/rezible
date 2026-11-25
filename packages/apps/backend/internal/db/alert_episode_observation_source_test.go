package db

import (
	"bytes"
	"slices"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

func (s *AlertServiceSuite) TestEpisodeMetricIsFromItsNewestNotification() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	labels := map[string]string{"instance": "a"}
	stated := func(n testAlert, expression string) testAlert {
		n.key, n.labels, n.expression, n.origin = "a", labels, expression, "http://prometheus:9090"
		return n
	}

	s.record(ctx, tdb, h, stated(testAlert{at: 1, start: 1}, "errors > 0.05"))
	s.record(ctx, tdb, h, stated(testAlert{at: 10, start: 1, resolved: true}, "errors > 0.05"))
	definition := s.record(ctx, tdb, h, stated(testAlert{at: 21, start: 21}, "errors > 0.1"))
	s.Equal("errors > 0.1", definition.Expression)
	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 2)

	older, olderErr := h.observations.ReadObservationMetric(ctx, rez.SituationObservationRef{AlertEpisodeID: episodes[0].ID})
	s.Require().NoError(olderErr)
	s.Equal("errors > 0.05", older.Expression, "an older episode keeps its own notification's expression")
	s.Equal("http://prometheus:9090", older.ExpressionOrigin)
	s.Empty(older.ActiveLabels)

	newer, newerErr := h.observations.ReadObservationMetric(ctx, rez.SituationObservationRef{AlertEpisodeID: episodes[1].ID})
	s.Require().NoError(newerErr)
	s.Equal("Checkout errors", newer.SourceName)
	s.Equal("errors > 0.1", newer.Expression)
	s.True(alertTestStart.Add(21 * time.Minute).Equal(newer.StartedAt))
	s.Equal([]map[string]string{labels}, newer.ActiveLabels)
}

func (s *AlertServiceSuite) TestLoadObservations() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.clock.Set(alertTestStart.Add(20 * time.Minute))

	s.record(ctx, tdb, h, testAlert{definition: "latency", key: "a", labels: map[string]string{"pod": "a"}, severity: schematypes.SignalSeverityWarning})
	s.record(ctx, tdb, h, testAlert{definition: "latency", at: 1, start: 1, key: "b", severity: schematypes.SignalSeverityCritical})
	s.record(ctx, tdb, h, testAlert{definition: "latency", at: 5, start: 1, key: "b", resolved: true})
	s.record(ctx, tdb, h, testAlert{definition: "errors", key: "c", resolved: true, at: 2})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 2)
	episodeIDs := []uuid.UUID{episodes[0].ID, episodes[1].ID}
	signals, loadErr := h.observations.LoadObservations(ctx, episodeRefs(episodeIDs...), rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	s.Require().Len(signals, 2)

	latency := signals[slices.IndexFunc(signals, func(signal rez.SituationObservation) bool { return signal.Active })]
	s.Equal(schematypes.SignalSeverityCritical, latency.Severity)
	s.Equal(obsrc.AttentionLevelDefault, latency.Attention)
	s.Nil(latency.FinishedAt)
	s.Equal(3, latency.Revision)
	s.Len(latency.EventIDs, 3)
	s.True(alertTestStart.Add(5 * time.Minute).Equal(latency.LastActivityAt))
	s.Equal(2, latency.Alert.InstanceCount)
	s.Equal(1, latency.Alert.ActiveInstanceCount)
	s.Equal(int64(20*60), latency.Alert.ActiveSeconds)
	s.Require().Len(latency.Alert.ActiveInstances, 1)
	s.Equal("a", latency.Alert.ActiveInstances[0].Labels["pod"])

	finished := signals[slices.IndexFunc(signals, func(signal rez.SituationObservation) bool { return !signal.Active })]
	s.Require().NotNil(finished.FinishedAt, "a resolved episode closes once the grace has passed")
	s.Equal(1, finished.Revision)
}

func (s *AlertServiceSuite) TestLoadObservationEnvelopesOnly() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.clock.Set(alertTestStart.Add(20 * time.Minute))

	eu := s.CreateEnvironmentSegment(ctx, tdb, s.ProductionEnvironmentID(ctx, tdb), nil, "EU")
	s.record(ctx, tdb, h, testAlert{key: "a", segment: &eu, summary: "a is failing"})
	s.record(ctx, tdb, h, testAlert{key: "b", segment: &eu, summary: "b is failing"})
	s.record(ctx, tdb, h, testAlert{key: "b", at: 1, segment: &eu, summary: "b is failing", resolved: true})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 1)
	windows := episodes[0].Edges.Instances
	s.Require().Len(windows, 2)
	s.Require().True(windows[0].FiredAt.Equal(windows[1].FiredAt), "the windows fired together")
	later := slices.MaxFunc(windows, func(a, b *ent.AlertInstance) int { return bytes.Compare(a.ID[:], b.ID[:]) })

	envelopes, loadErr := h.observations.LoadObservations(ctx, episodeRefs(episodes[0].ID), rez.LoadSituationObservationsOptions{EnvelopeOnly: true})
	s.Require().NoError(loadErr)
	s.Require().Len(envelopes, 1)
	s.Equal(later.Summary, envelopes[0].Summary, "windows that fired together are ordered by ID")
	s.Equal(s.ProductionEnvironmentID(ctx, tdb), envelopes[0].EnvironmentID, "the episode's place")
	s.Equal(&eu, envelopes[0].EnvironmentSegmentID)
	s.Empty(envelopes[0].EventIDs, "an envelope has no evidence")
	s.Nil(envelopes[0].Alert)
}

func (s *AlertServiceSuite) TestLoadObservationsBaseline() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.clock.Set(alertTestStart.Add(20 * time.Minute))
	day := 24 * 60

	// Beyond the novelty window: it only dates the tenant's history.
	s.record(ctx, tdb, h, testAlert{at: -40 * day, start: -40 * day, key: "a"})
	s.record(ctx, tdb, h, testAlert{at: -40*day + 5, start: -40 * day, key: "a", resolved: true})
	// Two resolved firings of 10 and 20 minutes, and one that timed out.
	s.record(ctx, tdb, h, testAlert{at: -10 * day, start: -10 * day, key: "a"})
	s.record(ctx, tdb, h, testAlert{at: -10*day + 10, start: -10 * day, key: "a", resolved: true})
	s.record(ctx, tdb, h, testAlert{at: -5 * day, start: -5 * day, key: "a"})
	s.record(ctx, tdb, h, testAlert{at: -5*day + 20, start: -5 * day, key: "a", resolved: true})
	s.record(ctx, tdb, h, testAlert{at: -3 * day, start: -3 * day, key: "a"})
	checkout := s.record(ctx, tdb, h, testAlert{key: "a"})
	// A rule firing for the first time is dated by its environment's history.
	fresh := s.record(ctx, tdb, h, testAlert{definition: "fresh", title: "Fresh", key: "f"})
	// Firings in another environment neither date this one's history nor count as occurrences.
	createStaging := tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModeWatched)
	staging, stagingErr := createStaging.Save(ctx)
	s.Require().NoError(stagingErr)
	s.record(ctx, tdb, h, testAlert{at: -60 * day, start: -60 * day, key: "a", environment: staging.ID})
	s.record(ctx, tdb, h, testAlert{at: -2 * day, start: -2 * day, key: "a", environment: staging.ID})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 8)
	baselines := make(map[uuid.UUID]schematypes.SituationBaselineFacts)
	for _, episode := range episodes[len(episodes)-2:] {
		signals, loadErr := h.observations.LoadObservations(ctx, episodeRefs(episode.ID), rez.LoadSituationObservationsOptions{History: true})
		s.Require().NoError(loadErr)
		s.Require().Len(signals, 1)
		baselines[episode.AlertDefinitionID] = signals[0].Alert.Baseline
	}

	baseline := baselines[checkout.ID]
	s.Equal(40, baseline.ObservedHistoryAgeDays)
	s.True(baseline.HasSufficientHistory)
	s.Equal(3, baseline.Occurrences, "earlier episodes within the novelty window")
	s.Require().NotNil(baseline.MedianDurationSeconds, "resolved firings give a median; a timed-out one does not")
	s.Equal(int64(15*60), *baseline.MedianDurationSeconds)

	first := baselines[fresh.ID]
	s.True(first.HasSufficientHistory)
	s.Equal(40, first.ObservedHistoryAgeDays)
	s.Zero(first.Occurrences)
}
