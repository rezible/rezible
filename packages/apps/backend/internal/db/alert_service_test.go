package db

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/rezible/rezible/ent/schema/schematypes"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ale "github.com/rezible/rezible/ent/alertepisode"
	ali "github.com/rezible/rezible/ent/alertinstance"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type AlertServiceSuite struct {
	test.Suite
}

func TestAlertServiceSuite(t *testing.T) {
	suite.Run(t, &AlertServiceSuite{Suite: test.NewSuite()})
}

var alertTestStart = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

type alertServiceFixture struct {
	clock       *test.Clock
	knowledge   *KnowledgeGraphIngestionService
	alerts      *AlertService
	sources     *ObservationSourceService
	settlements []jobs.SettleAlertEpisode
	// notified are the signals situations were told changed, in order.
	notified []uuid.UUID
}

func (s *AlertServiceSuite) newFixture(tdb rez.Database) *alertServiceFixture {
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, discardedObservationNotices{})
	s.Require().NoError(knowledgeErr)
	h := &alertServiceFixture{clock: test.NewClock(alertTestStart), knowledge: knowledge}
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			switch args := args.(type) {
			case jobs.SettleAlertEpisode:
				s.True(args.DueAt.Equal(opts.ScheduledAt), "a settlement is scheduled at its due time")
				h.settlements = append(h.settlements, args)
			case jobs.ProcessSituationObservation:
				h.notified = append(h.notified, args.Ref.AlertEpisodeID)
			}
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
		}).
		Maybe()
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, h.clock, tdb, jobService, NewSituationObservationService(h.clock, jobService))
	s.Require().NoError(alertsErr)
	h.alerts = alerts
	h.sources = NewObservationSourceService(tdb, h.clock, alerts)
	return h
}

// setAttention sets the attention of the definition's observation source.
func (h *alertServiceFixture) setAttention(ctx context.Context, definition *ent.AlertDefinition, level obsrc.AttentionLevel) (*ent.ObservationSource, error) {
	return h.sources.SetObservationSourceAttention(ctx, definition.ObservationSourceID, level)
}

// testAlert is one notification of the test definition, timed in minutes from alertTestStart.
type testAlert struct {
	definition string
	at         int
	start      int
	resolved   bool
	key        string
	labels     map[string]string
	env        string
	summary    string
	severity   schematypes.SignalSeverity
	timeout    *int
	title      string
	ref        string
	groupBy    []string
	expression string
	origin     string
}

// record delivers the notification as the alert projector does: definition evidence through knowledge
// ingestion, then recording.
func (s *AlertServiceSuite) record(ctx context.Context, tdb rez.Database, h *alertServiceFixture, n testAlert) *ent.AlertDefinition {
	minute := func(m int) time.Time { return alertTestStart.Add(time.Duration(m) * time.Minute) }
	definitionRef := rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "alert-tests", ResourceRef: cmp.Or(n.definition, "checkout-errors")}
	attrs := projections.AlertInstanceEventAttributes{
		Title:            cmp.Or(n.title, "Checkout errors"),
		Expression:       n.expression,
		ExpressionOrigin: n.origin,
		Severity:         string(cmp.Or(n.severity, schematypes.SignalSeverityUnknown)),
		StartedAt:        minute(n.start),
	}
	event := createAlertEvent(ctx, s.Require(), tdb, definitionRef, cmp.Or(n.ref, uuid.NewString()), minute(n.at), !n.resolved, attrs)
	definitionEntityRef := rez.KnowledgeEntityRef{Category: kne.CategorySignal, Kind: "alert", ProviderResourceRef: definitionRef}
	definitionEvidence := rez.KnowledgeEvidenceRef{
		Authority:   schematypes.KnowledgeAuthorityDeclared,
		Kind:        "observed",
		Assertion:   "alert_definition_observed",
		EffectiveAt: event.OccurredAt,
		Subject:     rez.KnowledgeSubjectRef{Entity: &definitionEntityRef},
	}
	s.Require().NoError(h.knowledge.IngestEvidence(ctx, event, definitionEvidence))
	queryAlias := tdb.Client(ctx).KnowledgeSubjectAlias.Query().
		Where(ksa.ProviderResourceRef(definitionRef.ResourceRef))
	alias, aliasErr := queryAlias.Only(ctx)
	s.Require().NoError(aliasErr)

	params := rez.RecordAlertInstanceParams{
		Event: event,
		Definition: rez.AlertDefinitionValues{
			KnowledgeEntityID:        *alias.EntityID,
			Title:                    cmp.Or(n.title, "Checkout errors"),
			Expression:               n.expression,
			ExpressionOrigin:         n.origin,
			ResolutionTimeoutSeconds: n.timeout,
			IdentityGroupLabels:      n.groupBy,
		},
		Instance: rez.AlertInstanceValues{
			InstanceID:  n.key,
			Labels:      n.labels,
			Environment: n.env,
			Summary:     n.summary,
			Severity:    n.severity,
			Firing:      !n.resolved,
			StartedAt:   minute(n.start),
		},
	}
	recorded, recordErr := h.alerts.RecordAlertInstance(ctx, params)
	s.Require().NoError(recordErr)
	return recorded
}

// createAlertEvent stores a notification of the alert definition at ref, firing or resolved, as an alert
// projection stores it.
func createAlertEvent(ctx context.Context, require *require.Assertions, tdb rez.Database, ref rez.ProviderResourceRef, eventRef string, at time.Time, firing bool, attrs projections.AlertInstanceEventAttributes) *ent.NormalizedEvent {
	attrs.State = projections.AlertStateFiring
	if !firing {
		attrs.State = projections.AlertStateResolved
	}
	encoded, encodeErr := projections.EncodeAttributes(attrs)
	require.NoError(encodeErr)
	createEvent := tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider(ref.Provider).
		SetProviderNamespace(ref.ProviderNamespace).
		SetProviderResourceRef(ref.ResourceRef).
		SetProviderEventSource("alerts").
		SetProviderEventRef(eventRef).
		SetKind(projections.KindAlertInstance).
		SetOccurredAt(at).
		SetLastOccurredAt(at).
		SetReceivedAt(at).
		SetAttributes(encoded)
	event, eventErr := createEvent.Save(ctx)
	require.NoError(eventErr)
	return event
}

// episodes loads the tenant's episodes by start, with windows by start and their event links.
func (s *AlertServiceSuite) episodes(ctx context.Context, tdb rez.Database) []*ent.AlertEpisode {
	queryEpisodes := tdb.Client(ctx).AlertEpisode.Query().
		WithInstances(func(query *ent.AlertInstanceQuery) {
			query.Order(ali.ByFiredAt(), ali.ByInstanceKey()).WithEvents()
		}).
		Order(ale.ByStartedAt())
	episodes, queryErr := queryEpisodes.All(ctx)
	s.Require().NoError(queryErr)
	return episodes
}

func (s *AlertServiceSuite) TestRemindersAndResolvesOfOneWindow() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	s.record(ctx, tdb, h, testAlert{key: "a", labels: map[string]string{"v": "1"}, severity: schematypes.SignalSeverityWarning})
	s.record(ctx, tdb, h, testAlert{at: 2, key: "a", labels: map[string]string{"v": "2"}, env: "production", severity: schematypes.SignalSeverityCritical})
	s.record(ctx, tdb, h, testAlert{at: 1, key: "a", labels: map[string]string{"v": "late"}, env: "staging", severity: schematypes.SignalSeverityInfo})
	s.record(ctx, tdb, h, testAlert{at: 9, key: "a", labels: map[string]string{"v": "2"}, env: "production", resolved: true})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 1)
	s.Require().Len(episodes[0].Edges.Instances, 1)
	window := episodes[0].Edges.Instances[0]
	s.Len(window.Edges.Events, 4)
	s.True(alertTestStart.Add(2 * time.Minute).Equal(window.LastObservedAt))
	s.True(alertTestStart.Add(9 * time.Minute).Equal(*window.ResolvedAt))
	s.True(window.ResolvedAt.Equal(*window.EndedAt))
	s.Equal(ali.EndReasonResolved, *window.EndReason)
	s.Equal(schematypes.SignalSeverityCritical, window.Severity, "peak severity")
	s.Equal("2", window.Labels["v"], "labels of the newest notification")
	s.Equal("production", window.Environment, "the environment of the newest notification")
}

func (s *AlertServiceSuite) TestSummarizeAlertServiceMatches() {
	ctx, tdb := s.SetupTestDatabase()
	otherCtx, otherDB := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	now := h.clock.Now()
	installation := createTestIntegration(ctx, s.Require(), tdb, "installation-1").ID
	other := createTestIntegration(ctx, s.Require(), tdb, "installation-2").ID
	foreign := createTestIntegration(otherCtx, s.Require(), otherDB, "installation-1").ID
	service := projections.EntityObservation{
		Ref:      rez.ProviderResourceRef{Provider: "provider-a", ProviderNamespace: "alerts", ResourceRef: "service:checkout"},
		Category: kne.CategoryContainer,
		Kind:     "service",
	}
	type notification struct {
		integrationID uuid.UUID
		instanceID    string
		receivedAgo   time.Duration
		labels        map[string]string
		// observed nil encodes as JSON null.
		observed []projections.EntityObservation
		failed   bool
	}
	deliver := func(ctx context.Context, db rez.Database, n notification) {
		attrs := projections.AlertInstanceEventAttributes{
			Title:            "Checkout errors",
			InstanceID:       n.instanceID,
			Labels:           n.labels,
			Severity:         string(schematypes.SignalSeverityWarning),
			StartedAt:        now.Add(-n.receivedAgo),
			ObservedEntities: n.observed,
		}
		ref := rez.ProviderResourceRef{Provider: "provider-a", ProviderNamespace: n.integrationID.String(), ResourceRef: "alert:checkout"}
		event := createAlertEvent(ctx, s.Require(), db, ref, uuid.NewString(), now.Add(-n.receivedAgo), true, attrs)
		update := event.Update().
			SetIntegrationID(n.integrationID)
		if n.failed {
			update.SetFailedAt(now).SetFailureReason("projection failed")
		}
		s.Require().NoError(update.Exec(ctx))
	}
	errorsLabels := map[string]string{"alertname": "Errors", "service": "checkout"}

	// The newest notification of an alert decides whether it named a service.
	deliver(ctx, tdb, notification{integrationID: installation, instanceID: "a", receivedAgo: 2 * time.Hour, labels: errorsLabels, observed: []projections.EntityObservation{service}})
	deliver(ctx, tdb, notification{integrationID: installation, instanceID: "a", receivedAgo: 10 * time.Minute, labels: map[string]string{"alertname": "Errors", "pod": "p-1", "namespace": "shop"}})
	// Reminders of one alert count once.
	deliver(ctx, tdb, notification{integrationID: installation, instanceID: "b", receivedAgo: 4 * time.Hour, labels: errorsLabels, observed: []projections.EntityObservation{service}})
	deliver(ctx, tdb, notification{integrationID: installation, instanceID: "b", receivedAgo: 30 * time.Minute, labels: errorsLabels, observed: []projections.EntityObservation{service}})
	// A received alert counts whatever became of it after receipt, and observations of null observe nothing.
	deliver(ctx, tdb, notification{integrationID: installation, instanceID: "c", receivedAgo: 3 * time.Hour, labels: map[string]string{"alertname": "Latency", "pod": "p-2"}, failed: true})
	// Not counted: older than a day, another installation, another tenant.
	deliver(ctx, tdb, notification{integrationID: installation, instanceID: "d", receivedAgo: 25 * time.Hour, labels: map[string]string{"alertname": "Old", "job": "api"}})
	deliver(ctx, tdb, notification{integrationID: other, instanceID: "e", receivedAgo: time.Hour, labels: map[string]string{"alertname": "Elsewhere", "app": "cart"}})
	deliver(otherCtx, otherDB, notification{integrationID: foreign, instanceID: "f", receivedAgo: time.Hour, labels: map[string]string{"alertname": "Foreign", "team": "x"}})

	summary, summaryErr := h.alerts.SummarizeAlertServiceMatches(ctx, installation)
	s.Require().NoError(summaryErr)
	s.True(now.Add(-24 * time.Hour).Equal(summary.Since))
	s.Equal(3, summary.Alerts, "alerts a, b and c")
	s.Equal(1, summary.WithService)
	expected := []rez.AlertLabelCount{
		{Name: "alertname", Alerts: 2},
		{Name: "pod", Alerts: 2},
		{Name: "namespace", Alerts: 1},
	}
	s.Equal(expected, summary.UnmatchedLabels)

	empty, emptyErr := h.alerts.SummarizeAlertServiceMatches(ctx, foreign)
	s.Require().NoError(emptyErr)
	s.Zero(empty.Alerts, "another tenant's installation shows nothing")
	s.Empty(empty.UnmatchedLabels)
}

func (s *AlertServiceSuite) TestInstanceKeysAndGroupingKeys() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	podA := map[string]string{"service": "checkout", "pod": "a"}
	podB := map[string]string{"service": "checkout", "pod": "b"}
	s.record(ctx, tdb, h, testAlert{labels: podA, groupBy: []string{"service"}, severity: schematypes.SignalSeverityCritical})
	s.record(ctx, tdb, h, testAlert{at: 1, start: 1, labels: podB, groupBy: []string{"pod"}, severity: schematypes.SignalSeverityWarning})
	s.record(ctx, tdb, h, testAlert{at: 2, labels: podA, resolved: true})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 1)
	s.Equal([]string{"service"}, episodes[0].IdentityGroupLabels, "a source proposal fills only an empty value")
	windows := episodes[0].Edges.Instances
	s.Require().Len(windows, 2)
	s.NotEqual(windows[0].InstanceKey, windows[1].InstanceKey)
	s.Equal(schematypes.SignalSeverityWarning, windows[1].Severity, "each window keeps its own peak")
	s.Equal(schematypes.SignalSeverityCritical, episodes[0].HighestSeverity, "the episode stores the highest across its windows")
	s.Equal(windows[0].GroupingKey, windows[1].GroupingKey)
	s.NotNil(windows[0].EndedAt, "resolving one instance does not resolve the other")
	s.Nil(windows[1].EndedAt)
}

func (s *AlertServiceSuite) TestRefireWithinAndAfterTheGrace() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	s.record(ctx, tdb, h, testAlert{key: "a"})
	s.record(ctx, tdb, h, testAlert{at: 10, key: "a", resolved: true})
	s.record(ctx, tdb, h, testAlert{at: 14, start: 14, key: "a"})
	s.record(ctx, tdb, h, testAlert{at: 15, start: 14, key: "a", resolved: true})
	s.record(ctx, tdb, h, testAlert{at: 21, start: 21, key: "a"})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 2)
	s.Len(episodes[0].Edges.Instances, 2, "a refire within the grace joins the episode")
	s.True(alertTestStart.Add(21*time.Minute).Equal(episodes[1].StartedAt), "a refire after the grace opens an episode")
}

func (s *AlertServiceSuite) TestTimeoutResumptionAndSupersession() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	timeout := new(600)

	h.clock.Set(alertTestStart.Add(11 * time.Minute))
	s.record(ctx, tdb, h, testAlert{key: "a", timeout: timeout})
	window := s.episodes(ctx, tdb)[0].Edges.Instances[0]
	s.Equal(ali.EndReasonTimeout, *window.EndReason, "a notification delivered after its timeout ends its window")
	s.True(alertTestStart.Add(10 * time.Minute).Equal(*window.EndedAt))

	s.record(ctx, tdb, h, testAlert{at: 5, key: "a"})
	s.Nil(s.episodes(ctx, tdb)[0].Edges.Instances[0].EndedAt, "a later firing resumes a timed-out window")

	s.record(ctx, tdb, h, testAlert{at: 11, start: 11, key: "a"})
	windows := s.episodes(ctx, tdb)[0].Edges.Instances
	s.Require().Len(windows, 2)
	s.Equal(ali.EndReasonSuperseded, *windows[0].EndReason)
	s.True(alertTestStart.Add(11 * time.Minute).Equal(*windows[0].EndedAt))
	s.Nil(windows[1].EndedAt)
}

func (s *AlertServiceSuite) TestSettlementAtDeadlines() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	s.record(ctx, tdb, h, testAlert{key: "a", timeout: new(600)})
	s.Require().Len(h.settlements, 1)
	s.True(alertTestStart.Add(10*time.Minute).Equal(h.settlements[0].DueAt), "the timeout is the next deadline")

	h.clock.Set(h.settlements[0].DueAt)
	s.Require().NoError(h.alerts.settleAlertEpisode(ctx, h.settlements[0]))
	episode := s.episodes(ctx, tdb)[0]
	s.Equal(ali.EndReasonTimeout, *episode.Edges.Instances[0].EndReason)
	s.Nil(episode.ClosedAt, "the episode waits out the grace")
	s.Require().Len(h.settlements, 2)

	h.clock.Set(h.settlements[1].DueAt)
	s.Require().NoError(h.alerts.settleAlertEpisode(ctx, h.settlements[1]))
	episode = s.episodes(ctx, tdb)[0]
	s.Require().NotNil(episode.ClosedAt)
	s.True(alertTestStart.Add(15 * time.Minute).Equal(*episode.ClosedAt))
	s.Len(h.settlements, 2, "a closed episode has no deadline")
}

func (s *AlertServiceSuite) TestSignalChangeNotifications() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	h := s.newFixture(tdb)

	definition := s.record(ctx, tdb, h, testAlert{key: "a", timeout: new(600)})
	signal := s.episodes(ctx, tdb)[0].ID
	s.Equal([]uuid.UUID{signal}, h.notified, "recording notifies")

	h.clock.Set(h.settlements[0].DueAt)
	s.Require().NoError(h.alerts.settleAlertEpisode(ctx, h.settlements[0]))
	s.Len(h.notified, 2, "a settlement that ends a window notifies")
	s.Require().NoError(h.alerts.settleAlertEpisode(ctx, h.settlements[0]))
	s.Len(h.notified, 2, "a settlement that changes nothing does not notify")

	_, watchErr := h.setAttention(ctx, definition, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(watchErr)
	s.Len(h.notified, 3, "an attention change notifies the unclosed episode")
	_, againErr := h.setAttention(ctx, definition, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(againErr)
	s.Len(h.notified, 3, "setting the current level does not notify")

	h.clock.Set(h.settlements[1].DueAt)
	s.Require().NoError(h.alerts.settleAlertEpisode(ctx, h.settlements[1]))
	s.Len(h.notified, 4, "closing the episode notifies")
	_, joinErr := h.setAttention(ctx, definition, obsrc.AttentionLevelJoinOnly)
	s.Require().NoError(joinErr)
	s.Len(h.notified, 4, "a closed episode is not notified of attention changes")
}

func (s *AlertServiceSuite) TestDeliveryOrderDoesNotChangeWindows() {
	deliveries := []testAlert{
		{key: "a", severity: schematypes.SignalSeverityWarning},
		{at: 2, key: "a", severity: schematypes.SignalSeverityCritical},
		{at: 1, start: 1, key: "b"},
		{at: 10, key: "a", resolved: true},
		{at: 12, start: 1, key: "b", resolved: true},
		{at: 13, start: 13, key: "a"},
		{at: 15, start: 13, key: "a", resolved: true},
		{at: 120, start: 120, key: "b"},
		{at: 123, start: 120, key: "b"},
	}
	expected := s.recordedWindows(deliveries)
	random := rand.New(rand.NewPCG(1, 2))
	for permutation := range 5 {
		shuffled := slices.Clone(deliveries)
		random.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		s.Equal(expected, s.recordedWindows(shuffled), "permutation %d", permutation)
	}
}

// recordedWindows records the deliveries in a new tenant, settles every episode at one time and
// describes the stored windows. Episode grouping is left out: it follows the windows known when each
// window was recorded.
func (s *AlertServiceSuite) recordedWindows(deliveries []testAlert) []string {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	for _, delivery := range deliveries {
		delivery.timeout = new(1800)
		s.record(ctx, tdb, h, delivery)
	}
	h.clock.Set(alertTestStart.Add(3 * time.Hour))
	var described []string
	for _, episode := range s.episodes(ctx, tdb) {
		s.Require().NoError(h.alerts.settleAlertEpisode(ctx, jobs.SettleAlertEpisode{EpisodeID: episode.ID}))
	}
	for _, episode := range s.episodes(ctx, tdb) {
		for _, w := range episode.Edges.Instances {
			resolvedAt, endedAt, endReason := "-", "-", "-"
			if w.ResolvedAt != nil {
				resolvedAt = w.ResolvedAt.String()
			}
			if w.EndedAt != nil {
				endedAt, endReason = w.EndedAt.String(), w.EndReason.String()
			}
			described = append(described, fmt.Sprint(w.InstanceKey, w.FiredAt, w.LastObservedAt, resolvedAt,
				endedAt, endReason, w.Severity, len(w.Edges.Events)))
		}
	}
	slices.Sort(described)
	return described
}

func (s *AlertServiceSuite) TestOlderNotificationsDoNotOverwriteDefinitionMetadata() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	const expression, origin = "rate(errors[5m]) > 0.05", "http://prometheus:9090"

	suffix := uuid.NewString()
	s.record(ctx, tdb, h, testAlert{at: 5, title: "Newest", ref: "b-" + suffix, timeout: new(60), expression: expression, origin: origin})
	s.record(ctx, tdb, h, testAlert{at: 5, title: "Tied lower ref", ref: "a-" + suffix, timeout: new(120)})
	recorded := s.record(ctx, tdb, h, testAlert{at: 1, title: "Older", expression: "errors > 0"})

	s.Equal("Newest", recorded.Title)
	s.Equal(60, recorded.ResolutionTimeoutSeconds)
	s.Equal(expression, recorded.Expression)
	s.Equal(origin, recorded.ExpressionOrigin)

	cleared := s.record(ctx, tdb, h, testAlert{at: 6})
	s.Empty(cleared.Expression, "a newer notification without an expression clears it")
	s.Empty(cleared.ExpressionOrigin)
}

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

	older, olderErr := h.alerts.GetAlertEpisodeMetric(ctx, episodes[0].ID)
	s.Require().NoError(olderErr)
	s.Equal("errors > 0.05", older.Expression, "an older episode keeps its own notification's expression")
	s.Equal("http://prometheus:9090", older.ExpressionOrigin)
	s.Empty(older.FiringLabels)

	newer, newerErr := h.alerts.GetAlertEpisodeMetric(ctx, episodes[1].ID)
	s.Require().NoError(newerErr)
	s.Equal("Checkout errors", newer.AlertName)
	s.Equal("errors > 0.1", newer.Expression)
	s.True(alertTestStart.Add(21 * time.Minute).Equal(newer.StartedAt))
	s.Equal([]map[string]string{labels}, newer.FiringLabels)
}

func (s *AlertServiceSuite) TestDefinitionOwnsOneObservationSource() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	first := s.record(ctx, tdb, h, testAlert{definition: "latency", key: "a"})
	again := s.record(ctx, tdb, h, testAlert{definition: "latency", at: 1, key: "b"})
	other := s.record(ctx, tdb, h, testAlert{definition: "errors", key: "c"})

	s.Equal(first.ObservationSourceID, again.ObservationSourceID, "a later notification keeps the definition's source")
	s.NotEqual(first.ObservationSourceID, other.ObservationSourceID)
	sources, sourcesErr := tdb.Client(ctx).ObservationSource.Query().All(ctx)
	s.Require().NoError(sourcesErr)
	s.Len(sources, 2, "the source created for an existing definition is deleted")
	for _, source := range sources {
		s.Equal(obsrc.KindAlertDefinition, source.Kind)
		s.Equal(obsrc.AttentionLevelDefault, source.AttentionLevel)
		s.Nil(source.AttentionSetAt)
	}
}

func (s *AlertServiceSuite) TestDefinitionSettings() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	h := s.newFixture(tdb)
	definition := s.record(ctx, tdb, h, testAlert{})

	labelled, labelsErr := h.alerts.SetAlertIdentityGroupLabels(ctx, definition.ID, []string{" service ", "service", ""})
	s.Require().NoError(labelsErr)
	s.Equal([]string{"service"}, labelled.IdentityGroupLabels)
	proposed := s.record(ctx, tdb, h, testAlert{at: 1, groupBy: []string{"pod"}})
	s.Equal([]string{"service"}, proposed.IdentityGroupLabels, "a source proposal does not replace a set value")

	unchanged, defaultErr := h.setAttention(ctx, definition, obsrc.AttentionLevelDefault)
	s.Require().NoError(defaultErr)
	s.Nil(unchanged.AttentionSetAt, "setting the current level changes nothing")
	s.Nil(unchanged.AttentionSetByUserID)

	watched, watchErr := h.setAttention(ctx, definition, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(watchErr)
	s.Equal(obsrc.AttentionLevelWatchOnly, watched.AttentionLevel)
	s.Require().NotNil(watched.AttentionSetAt)
	s.NotNil(watched.AttentionSetByUserID)

	h.clock.Advance(time.Hour)
	again, againErr := h.setAttention(ctx, definition, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(againErr)
	s.Require().NotNil(again.AttentionSetAt)
	s.True(watched.AttentionSetAt.Equal(*again.AttentionSetAt))
}

func (s *AlertServiceSuite) TestIdentityGroupLabelsPreserveReturnedAttention() {
	for _, level := range []obsrc.AttentionLevel{obsrc.AttentionLevelWatchOnly, obsrc.AttentionLevelJoinOnly} {
		s.Run(level.String(), func() {
			_, tdb := s.SetupTestDatabase()
			ctx, _ := s.NewIdentity(tdb, "alert owner")
			h := s.newFixture(tdb)
			definition := s.record(ctx, tdb, h, testAlert{})
			setAt := h.clock.Now()

			_, attentionErr := h.setAttention(ctx, definition, level)
			s.Require().NoError(attentionErr)
			h.clock.Advance(time.Hour)

			labelled, labelsErr := h.alerts.SetAlertIdentityGroupLabels(ctx, definition.ID, []string{"service"})

			s.Require().NoError(labelsErr)
			s.Equal([]string{"service"}, labelled.IdentityGroupLabels)
			s.Require().NotNil(labelled.Edges.ObservationSource)
			s.Equal(level, labelled.Edges.ObservationSource.AttentionLevel)
			s.Require().NotNil(labelled.Edges.ObservationSource.AttentionSetAt)
			s.True(setAt.Equal(*labelled.Edges.ObservationSource.AttentionSetAt))

			h.clock.Advance(time.Hour)
			cleared, clearErr := h.alerts.SetAlertIdentityGroupLabels(ctx, definition.ID, nil)

			s.Require().NoError(clearErr)
			s.Empty(cleared.IdentityGroupLabels)
			s.Require().NotNil(cleared.Edges.ObservationSource)
			s.Equal(level, cleared.Edges.ObservationSource.AttentionLevel)
			s.Require().NotNil(cleared.Edges.ObservationSource.AttentionSetAt)
			s.True(setAt.Equal(*cleared.Edges.ObservationSource.AttentionSetAt))
		})
	}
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
	signals, loadErr := h.alerts.LoadObservations(ctx, episodeRefs(episodeIDs...), rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	s.Require().Len(signals, 2)

	latency := signals[slices.IndexFunc(signals, func(signal rez.SituationObservation) bool { return signal.Active })]
	s.Equal(schematypes.SignalSeverityCritical, latency.Severity)
	s.Equal(obsrc.AttentionLevelDefault, latency.SignalAttention)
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

func (s *AlertServiceSuite) TestLoadObservationEnvelopes() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.clock.Set(alertTestStart.Add(20 * time.Minute))

	s.record(ctx, tdb, h, testAlert{key: "a", env: "production", summary: "a is failing"})
	s.record(ctx, tdb, h, testAlert{key: "b", env: "staging", summary: "b is failing"})
	s.record(ctx, tdb, h, testAlert{key: "b", at: 1, env: "staging", summary: "b is failing", resolved: true})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 1)
	windows := episodes[0].Edges.Instances
	s.Require().Len(windows, 2)
	s.Require().True(windows[0].FiredAt.Equal(windows[1].FiredAt), "the windows fired together")
	later := slices.MaxFunc(windows, func(a, b *ent.AlertInstance) int { return bytes.Compare(a.ID[:], b.ID[:]) })

	envelopes, loadErr := h.alerts.LoadObservationEnvelopes(ctx, episodeRefs(episodes[0].ID))
	s.Require().NoError(loadErr)
	s.Require().Len(envelopes, 1)
	s.Equal(later.Summary, envelopes[0].Summary, "windows that fired together are ordered by ID")
	s.Equal([]string{"production", "staging"}, envelopes[0].Environments, "an ended window's environment is included")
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
	s.record(ctx, tdb, h, testAlert{key: "a"})

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 5)
	signals, loadErr := h.alerts.LoadObservations(ctx, episodeRefs(episodes[4].ID), rez.LoadSituationObservationsOptions{History: true})
	s.Require().NoError(loadErr)
	s.Require().Len(signals, 1)

	baseline := signals[0].Alert.Baseline
	s.Equal(40, baseline.ObservedHistoryAgeDays)
	s.True(baseline.HasSufficientHistory)
	s.Equal(3, baseline.Occurrences, "earlier episodes within the novelty window")
	s.Require().NotNil(baseline.MedianDurationSeconds, "resolved firings give a median; a timed-out one does not")
	s.Equal(int64(15*60), *baseline.MedianDurationSeconds)
}

func (s *AlertServiceSuite) TestListAlertsByAttentionLevel() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	h := s.newFixture(tdb)

	unset := s.record(ctx, tdb, h, testAlert{definition: "unset", title: "Unset", key: "a"})
	reset := s.record(ctx, tdb, h, testAlert{definition: "reset", title: "Reset", key: "b"})
	watched := s.record(ctx, tdb, h, testAlert{definition: "watched", title: "Watched", key: "c"})
	_, watchResetErr := h.setAttention(ctx, reset, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(watchResetErr)
	_, defaultErr := h.setAttention(ctx, reset, obsrc.AttentionLevelDefault)
	s.Require().NoError(defaultErr)
	_, watchErr := h.setAttention(ctx, watched, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(watchErr)

	listIDs := func(level obsrc.AttentionLevel) []uuid.UUID {
		listed, listErr := h.alerts.ListAlerts(ctx, rez.ListAlertsParams{AttentionLevel: level})
		s.Require().NoError(listErr)
		ids := make([]uuid.UUID, len(listed.Data))
		for i, definition := range listed.Data {
			ids[i] = definition.ID
		}
		return ids
	}

	s.ElementsMatch([]uuid.UUID{unset.ID, reset.ID, watched.ID}, listIDs(""))
	s.ElementsMatch([]uuid.UUID{unset.ID, reset.ID}, listIDs(obsrc.AttentionLevelDefault), "a source whose level never changed is at the default level")
	s.ElementsMatch([]uuid.UUID{watched.ID}, listIDs(obsrc.AttentionLevelWatchOnly))
	s.Empty(listIDs(obsrc.AttentionLevelJoinOnly))
}

func (s *AlertServiceSuite) TestGetAlertEpisode() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	h := s.newFixture(tdb)

	definition := s.record(ctx, tdb, h, testAlert{at: 2, start: 2, key: "later", summary: "later window"})
	s.record(ctx, tdb, h, testAlert{at: 3, start: 0, key: "early-a", summary: "early a"})
	s.record(ctx, tdb, h, testAlert{at: 3, start: 0, key: "early-b", summary: "early b"})
	_, watchErr := h.setAttention(ctx, definition, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(watchErr)

	episodes := s.episodes(ctx, tdb)
	s.Require().Len(episodes, 1)

	episode, getErr := h.alerts.GetAlertEpisode(ctx, episodes[0].ID)
	s.Require().NoError(getErr)
	s.Equal(episodes[0].ID, episode.ID)
	s.Require().NotNil(episode.Edges.AlertDefinition)
	s.Equal(definition.ID, episode.Edges.AlertDefinition.ID)
	s.Require().NotNil(episode.Edges.AlertDefinition.Edges.ObservationSource)
	s.Equal(definition.ObservationSourceID, episode.Edges.AlertDefinition.Edges.ObservationSource.ID)
	s.Equal(obsrc.AttentionLevelWatchOnly, episode.Edges.AlertDefinition.Edges.ObservationSource.AttentionLevel)

	windows := episode.Edges.Instances
	s.Require().Len(windows, 3)
	s.True(windows[0].FiredAt.Equal(windows[1].FiredAt), "earlier windows come first")
	s.True(bytes.Compare(windows[0].ID[:], windows[1].ID[:]) < 0, "windows that fired together are ordered by ID")
	s.True(windows[1].FiredAt.Before(windows[2].FiredAt), "later window comes last")
	s.Equal("later window", windows[2].Summary)

	_, missingErr := h.alerts.GetAlertEpisode(ctx, uuid.New())
	s.True(ent.IsNotFound(missingErr))
}
