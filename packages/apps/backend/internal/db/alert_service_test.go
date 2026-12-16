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
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ale "github.com/rezible/rezible/ent/alertepisode"
	alf "github.com/rezible/rezible/ent/alertfeedback"
	ali "github.com/rezible/rezible/ent/alertinstance"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type AlertServiceSuite struct {
	dbTestSuite
}

func TestAlertServiceSuite(t *testing.T) {
	suite.Run(t, &AlertServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

var alertTestStart = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

type alertServiceFixture struct {
	s            *AlertServiceSuite
	tdb          rez.Database
	clock        *test.Clock
	knowledge    *KnowledgeGraphIngestionService
	alerts       *AlertService
	observations *AlertEpisodeObservationSource
	settlements  []jobs.SettleAlertEpisode
	// notified are the signals situations were told changed, in order.
	notified []uuid.UUID
}

func (s *AlertServiceSuite) newAlertServiceFixture(ctx context.Context, tdb rez.Database) *alertServiceFixture {
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, s.discardedObservationNotices(), s.mergingChangePoints(tdb))
	s.Require().NoError(knowledgeErr)
	f := &alertServiceFixture{s: s, tdb: tdb, clock: test.NewClock(alertTestStart), knowledge: knowledge}
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			switch args := args.(type) {
			case jobs.SettleAlertEpisode:
				s.True(args.DueAt.Equal(opts.ScheduledAt), "a settlement is scheduled at its due time")
				f.settlements = append(f.settlements, args)
			case jobs.ProcessSituationObservation:
				f.notified = append(f.notified, args.Ref.AlertEpisodeID)
			}
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
		}).
		Maybe()
	jobService.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
			for _, param := range params {
				if args, isObservation := param.Args.(jobs.ProcessSituationObservation); isObservation {
					f.notified = append(f.notified, args.Ref.AlertEpisodeID)
				}
			}
			return make([]*rivertype.JobInsertResult, len(params)), nil
		}).
		Maybe()
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, f.clock, tdb, jobService, NewSituationObservationService(f.clock, jobService))
	s.Require().NoError(alertsErr)
	f.alerts = alerts
	f.observations = NewAlertEpisodeObservationSource(tdb, f.clock)
	return f
}

// sourceID is the ID of the definition's observation source.
func (f *alertServiceFixture) sourceID(ctx context.Context, definition *ent.AlertDefinition) uuid.UUID {
	querySource := f.tdb.Client(ctx).ObservationSource.Query().
		Where(obsrc.AlertDefinitionID(definition.ID))
	id, queryErr := querySource.OnlyID(ctx)
	f.s.Require().NoError(queryErr)
	return id
}

// setAttention stores the attention of the definition's observation source, set now.
func (f *alertServiceFixture) setAttention(ctx context.Context, definition *ent.AlertDefinition, level obsrc.AttentionLevel) {
	updateSource := f.tdb.Client(ctx).ObservationSource.UpdateOneID(f.sourceID(ctx, definition)).
		SetAttentionLevel(level).
		SetAttentionSetAt(f.clock.Now())
	f.s.Require().NoError(updateSource.Exec(ctx))
}

// testAlert is one notification of the test definition, timed in minutes from alertTestStart.
type testAlert struct {
	definition string
	at         int
	start      int
	resolved   bool
	key        string
	labels     map[string]string
	summary    string
	severity   schematypes.SignalSeverity
	timeout    *int
	title      string
	ref        string
	groupBy    []string
	expression string
	origin     string
	// environment defaults to the tenant's production environment. A test that names one watches it.
	environment uuid.UUID
	segment     *uuid.UUID
}

// record delivers the notification as the alert projector does: definition evidence through knowledge
// ingestion, then recording.
func (f *alertServiceFixture) record(ctx context.Context, n testAlert) *ent.AlertDefinition {
	minute := func(m int) time.Time { return alertTestStart.Add(time.Duration(m) * time.Minute) }
	definitionRef := rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "alert-tests", ResourceRef: cmp.Or(n.definition, "checkout-errors")}
	attrs := projections.AlertInstanceEventAttributes{
		Title:            cmp.Or(n.title, "Checkout errors"),
		Expression:       n.expression,
		ExpressionOrigin: n.origin,
		Severity:         string(cmp.Or(n.severity, schematypes.SignalSeverityUnknown)),
		StartedAt:        minute(n.start),
	}
	if n.environment != uuid.Nil {
		attrs.EnvironmentScope = rez.EventEnvironmentScope{
			Resolved: &rez.ResolvedEnvironmentScope{
				EnvironmentID:        n.environment,
				EnvironmentSegmentID: n.segment,
				WatchMode:            environment.WatchModeWatched,
			},
		}
	}
	event := f.s.createAlertEvent(ctx, f.tdb, definitionRef, cmp.Or(n.ref, uuid.NewString()), minute(n.at), !n.resolved, attrs)
	definitionEntityRef := rez.KnowledgeEntityRef{Category: kne.CategorySignal, Kind: "alert", ProviderResourceRef: definitionRef}
	definitionEvidence := rez.KnowledgeEvidenceRef{
		Authority:   schematypes.KnowledgeAuthorityDeclared,
		Kind:        "observed",
		Assertion:   "alert_definition_observed",
		EffectiveAt: event.OccurredAt,
		Subject:     rez.KnowledgeSubjectRef{Entity: &definitionEntityRef},
	}
	f.s.Require().NoError(f.knowledge.IngestEvidence(ctx, event, definitionEvidence))
	queryAlias := f.tdb.Client(ctx).KnowledgeSubjectAlias.Query().
		Where(ksa.ProviderResourceRef(definitionRef.ResourceRef))
	alias, aliasErr := queryAlias.Only(ctx)
	f.s.Require().NoError(aliasErr)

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
			InstanceID:           n.key,
			Labels:               n.labels,
			Summary:              n.summary,
			Severity:             n.severity,
			Firing:               !n.resolved,
			StartedAt:            minute(n.start),
			EnvironmentID:        cmp.Or(n.environment, f.s.ProductionEnvironmentID(ctx, f.tdb)),
			EnvironmentSegmentID: n.segment,
		},
	}
	recorded, recordErr := f.alerts.RecordAlertInstance(ctx, params)
	f.s.Require().NoError(recordErr)
	return recorded
}

// createAlertEvent stores a notification of the alert definition at ref, firing or resolved, as an alert
// projection stores it.
func (s *dbTestSuite) createAlertEvent(ctx context.Context, tdb rez.Database, ref rez.ProviderResourceRef, eventRef string, at time.Time, firing bool, attrs projections.AlertInstanceEventAttributes) *ent.NormalizedEvent {
	attrs.State = projections.AlertStateFiring
	if !firing {
		attrs.State = projections.AlertStateResolved
	}
	if attrs.EnvironmentScope.Resolved == nil {
		queryProduction := tdb.Client(ctx).Environment.Query().
			Where(environment.IsProduction(true))
		productionID, productionErr := queryProduction.OnlyID(ctx)
		s.Require().NoError(productionErr)
		attrs.EnvironmentScope = rez.EventEnvironmentScope{
			Resolved: &rez.ResolvedEnvironmentScope{
				EnvironmentID: productionID,
				WatchMode:     environment.WatchModeWatched,
			},
		}
	}
	encoded, encodeErr := projections.EncodeAttributes(attrs)
	s.Require().NoError(encodeErr)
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
	s.Require().NoError(eventErr)
	return event
}

// episodes loads the tenant's episodes by start, with windows by start and their event links.
func (f *alertServiceFixture) episodes(ctx context.Context) []*ent.AlertEpisode {
	queryEpisodes := f.tdb.Client(ctx).AlertEpisode.Query().
		WithInstances(func(query *ent.AlertInstanceQuery) {
			query.Order(ali.ByFiredAt(), ali.ByInstanceKey()).WithEvents()
		}).
		Order(ale.ByStartedAt())
	episodes, queryErr := queryEpisodes.All(ctx)
	f.s.Require().NoError(queryErr)
	return episodes
}

func (s *AlertServiceSuite) TestRemindersAndResolvesOfOneWindow() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)

	f.record(ctx, testAlert{key: "a", labels: map[string]string{"v": "1"}, severity: schematypes.SignalSeverityWarning})
	f.record(ctx, testAlert{at: 2, key: "a", labels: map[string]string{"v": "2"}, severity: schematypes.SignalSeverityCritical})
	f.record(ctx, testAlert{at: 1, key: "a", labels: map[string]string{"v": "late"}, severity: schematypes.SignalSeverityInfo})
	f.record(ctx, testAlert{at: 9, key: "a", labels: map[string]string{"v": "2"}, resolved: true})

	episodes := f.episodes(ctx)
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
}

func (s *AlertServiceSuite) TestSummarizeAlertServiceMatches() {
	ctx, tdb := s.SetupTestDatabase()
	otherCtx, otherDB := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)
	now := f.clock.Now()
	installation := f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
	other := f.s.createTestIntegration(ctx, f.tdb, "installation-2").ID
	foreign := s.createTestIntegration(otherCtx, otherDB, "installation-1").ID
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
	deliver := func(ctx context.Context, tdb rez.Database, n notification) {
		attrs := projections.AlertInstanceEventAttributes{
			Title:            "Checkout errors",
			InstanceID:       n.instanceID,
			Labels:           n.labels,
			Severity:         string(schematypes.SignalSeverityWarning),
			StartedAt:        now.Add(-n.receivedAgo),
			ObservedEntities: n.observed,
		}
		ref := rez.ProviderResourceRef{Provider: "provider-a", ProviderNamespace: n.integrationID.String(), ResourceRef: "alert:checkout"}
		event := s.createAlertEvent(ctx, tdb, ref, uuid.NewString(), now.Add(-n.receivedAgo), true, attrs)
		update := event.Update().
			SetIntegrationID(n.integrationID)
		if n.failed {
			update.SetFailedAt(now).SetFailureReason("projection failed")
		}
		s.Require().NoError(update.Exec(ctx))
	}
	errorsLabels := map[string]string{"alertname": "Errors", "service": "checkout"}

	// The newest notification of an alert decides whether it named a service.
	deliver(ctx, f.tdb, notification{integrationID: installation, instanceID: "a", receivedAgo: 2 * time.Hour, labels: errorsLabels, observed: []projections.EntityObservation{service}})
	deliver(ctx, f.tdb, notification{integrationID: installation, instanceID: "a", receivedAgo: 10 * time.Minute, labels: map[string]string{"alertname": "Errors", "pod": "p-1", "namespace": "shop"}})
	// Reminders of one alert count once.
	deliver(ctx, f.tdb, notification{integrationID: installation, instanceID: "b", receivedAgo: 4 * time.Hour, labels: errorsLabels, observed: []projections.EntityObservation{service}})
	deliver(ctx, f.tdb, notification{integrationID: installation, instanceID: "b", receivedAgo: 30 * time.Minute, labels: errorsLabels, observed: []projections.EntityObservation{service}})
	// A received alert counts whatever became of it after receipt, and observations of null observe nothing.
	deliver(ctx, f.tdb, notification{integrationID: installation, instanceID: "c", receivedAgo: 3 * time.Hour, labels: map[string]string{"alertname": "Latency", "pod": "p-2"}, failed: true})
	// Not counted: older than a day, another installation, another tenant.
	deliver(ctx, f.tdb, notification{integrationID: installation, instanceID: "d", receivedAgo: 25 * time.Hour, labels: map[string]string{"alertname": "Old", "job": "api"}})
	deliver(ctx, f.tdb, notification{integrationID: other, instanceID: "e", receivedAgo: time.Hour, labels: map[string]string{"alertname": "Elsewhere", "app": "cart"}})
	deliver(otherCtx, otherDB, notification{integrationID: foreign, instanceID: "f", receivedAgo: time.Hour, labels: map[string]string{"alertname": "Foreign", "team": "x"}})

	summary, summaryErr := f.alerts.SummarizeAlertServiceMatches(ctx, installation)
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

	empty, emptyErr := f.alerts.SummarizeAlertServiceMatches(ctx, foreign)
	s.Require().NoError(emptyErr)
	s.Zero(empty.Alerts, "another tenant's installation shows nothing")
	s.Empty(empty.UnmatchedLabels)
}

func (s *AlertServiceSuite) TestInstanceKeysAndGroupingKeys() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)

	podA := map[string]string{"service": "checkout", "pod": "a"}
	podB := map[string]string{"service": "checkout", "pod": "b"}
	f.record(ctx, testAlert{labels: podA, groupBy: []string{"service"}, severity: schematypes.SignalSeverityCritical})
	f.record(ctx, testAlert{at: 1, start: 1, labels: podB, groupBy: []string{"pod"}, severity: schematypes.SignalSeverityWarning})
	f.record(ctx, testAlert{at: 2, labels: podA, resolved: true})

	episodes := f.episodes(ctx)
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

func (s *AlertServiceSuite) TestOverlappingWindowsJoinOnlyAnEpisodeInTheirPlace() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)
	createStaging := tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModeWatched)
	staging, stagingErr := createStaging.Save(ctx)
	s.Require().NoError(stagingErr)

	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	stagingUS := s.CreateEnvironmentSegment(ctx, tdb, staging.ID, nil, "US")
	f.record(ctx, testAlert{key: "a"})
	f.record(ctx, testAlert{at: 1, start: 1, key: "b"})
	f.record(ctx, testAlert{at: 1, start: 1, key: "c", environment: staging.ID})
	f.record(ctx, testAlert{at: 1, start: 1, key: "d", segment: &eu})
	f.record(ctx, testAlert{at: 2, start: 2, key: "e", segment: &eu})
	// A later notification of a window keeps it in its episode, whatever place it resolved to.
	f.record(ctx, testAlert{at: 3, key: "a", environment: staging.ID, segment: &stagingUS})

	type place struct {
		environment uuid.UUID
		segment     uuid.UUID
	}
	windows := map[place][]string{}
	for _, episode := range f.episodes(ctx) {
		key := place{episode.EnvironmentID, uuid.Nil}
		if episode.EnvironmentSegmentID != nil {
			key.segment = *episode.EnvironmentSegmentID
		}
		s.Empty(windows[key], "one episode per place")
		for _, window := range episode.Edges.Instances {
			windows[key] = append(windows[key], window.InstanceKey)
		}
	}
	s.Equal(map[place][]string{
		{production, uuid.Nil}: {"a", "b"},
		{staging.ID, uuid.Nil}: {"c"},
		{production, eu}:       {"d", "e"},
	}, windows)
}

func (s *AlertServiceSuite) TestRefireWithinAndAfterTheGrace() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)

	f.record(ctx, testAlert{key: "a"})
	f.record(ctx, testAlert{at: 10, key: "a", resolved: true})
	f.record(ctx, testAlert{at: 14, start: 14, key: "a"})
	f.record(ctx, testAlert{at: 15, start: 14, key: "a", resolved: true})
	f.record(ctx, testAlert{at: 21, start: 21, key: "a"})

	episodes := f.episodes(ctx)
	s.Require().Len(episodes, 2)
	s.Len(episodes[0].Edges.Instances, 2, "a refire within the grace joins the episode")
	s.True(alertTestStart.Add(21*time.Minute).Equal(episodes[1].StartedAt), "a refire after the grace opens an episode")
}

func (s *AlertServiceSuite) TestTimeoutResumptionAndSupersession() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)
	timeout := new(600)

	f.clock.Set(alertTestStart.Add(11 * time.Minute))
	f.record(ctx, testAlert{key: "a", timeout: timeout})
	window := f.episodes(ctx)[0].Edges.Instances[0]
	s.Equal(ali.EndReasonTimeout, *window.EndReason, "a notification delivered after its timeout ends its window")
	s.True(alertTestStart.Add(10 * time.Minute).Equal(*window.EndedAt))

	f.record(ctx, testAlert{at: 5, key: "a"})
	s.Nil(f.episodes(ctx)[0].Edges.Instances[0].EndedAt, "a later firing resumes a timed-out window")

	f.record(ctx, testAlert{at: 11, start: 11, key: "a"})
	windows := f.episodes(ctx)[0].Edges.Instances
	s.Require().Len(windows, 2)
	s.Equal(ali.EndReasonSuperseded, *windows[0].EndReason)
	s.True(alertTestStart.Add(11 * time.Minute).Equal(*windows[0].EndedAt))
	s.Nil(windows[1].EndedAt)
}

func (s *AlertServiceSuite) TestSettlementAtDeadlines() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)

	f.record(ctx, testAlert{key: "a", timeout: new(600)})
	s.Require().Len(f.settlements, 1)
	s.True(alertTestStart.Add(10*time.Minute).Equal(f.settlements[0].DueAt), "the timeout is the next deadline")

	f.clock.Set(f.settlements[0].DueAt)
	s.Require().NoError(f.alerts.settleAlertEpisode(ctx, f.settlements[0]))
	episode := f.episodes(ctx)[0]
	s.Equal(ali.EndReasonTimeout, *episode.Edges.Instances[0].EndReason)
	s.Nil(episode.ClosedAt, "the episode waits out the grace")
	s.Require().Len(f.settlements, 2)

	f.clock.Set(f.settlements[1].DueAt)
	s.Require().NoError(f.alerts.settleAlertEpisode(ctx, f.settlements[1]))
	episode = f.episodes(ctx)[0]
	s.Require().NotNil(episode.ClosedAt)
	s.True(alertTestStart.Add(15 * time.Minute).Equal(*episode.ClosedAt))
	s.Len(f.settlements, 2, "a closed episode has no deadline")
}

func (s *AlertServiceSuite) TestSignalChangeNotifications() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	f := s.newAlertServiceFixture(ctx, tdb)

	f.record(ctx, testAlert{key: "a", timeout: new(600)})
	signal := f.episodes(ctx)[0].ID
	s.Equal([]uuid.UUID{signal}, f.notified, "recording notifies")

	f.clock.Set(f.settlements[0].DueAt)
	s.Require().NoError(f.alerts.settleAlertEpisode(ctx, f.settlements[0]))
	s.Len(f.notified, 2, "a settlement that ends a window notifies")
	s.Require().NoError(f.alerts.settleAlertEpisode(ctx, f.settlements[0]))
	s.Len(f.notified, 2, "a settlement that changes nothing does not notify")

	f.clock.Set(f.settlements[1].DueAt)
	s.Require().NoError(f.alerts.settleAlertEpisode(ctx, f.settlements[1]))
	s.Len(f.notified, 3, "closing the episode notifies")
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
	f := s.newAlertServiceFixture(ctx, tdb)
	for _, delivery := range deliveries {
		delivery.timeout = new(1800)
		f.record(ctx, delivery)
	}
	f.clock.Set(alertTestStart.Add(3 * time.Hour))
	var described []string
	for _, episode := range f.episodes(ctx) {
		s.Require().NoError(f.alerts.settleAlertEpisode(ctx, jobs.SettleAlertEpisode{EpisodeID: episode.ID}))
	}
	for _, episode := range f.episodes(ctx) {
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
	f := s.newAlertServiceFixture(ctx, tdb)
	const expression, origin = "rate(errors[5m]) > 0.05", "http://prometheus:9090"

	suffix := uuid.NewString()
	f.record(ctx, testAlert{at: 5, title: "Newest", ref: "b-" + suffix, timeout: new(60), expression: expression, origin: origin})
	f.record(ctx, testAlert{at: 5, title: "Tied lower ref", ref: "a-" + suffix, timeout: new(120)})
	recorded := f.record(ctx, testAlert{at: 1, title: "Older", expression: "errors > 0"})

	s.Equal("Newest", recorded.Title)
	s.Equal(60, recorded.ResolutionTimeoutSeconds)
	s.Equal(expression, recorded.Expression)
	s.Equal(origin, recorded.ExpressionOrigin)

	cleared := f.record(ctx, testAlert{at: 6})
	s.Empty(cleared.Expression, "a newer notification without an expression clears it")
	s.Empty(cleared.ExpressionOrigin)
}

func (s *AlertServiceSuite) TestDefinitionOwnsOneObservationSource() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)

	first := f.record(ctx, testAlert{definition: "latency", key: "a"})
	again := f.record(ctx, testAlert{definition: "latency", at: 1, key: "b"})
	other := f.record(ctx, testAlert{definition: "errors", key: "c"})

	s.Equal(f.sourceID(ctx, first), f.sourceID(ctx, again), "a later notification keeps the definition's source")
	s.NotEqual(f.sourceID(ctx, first), f.sourceID(ctx, other))
	sources, sourcesErr := tdb.Client(ctx).ObservationSource.Query().All(ctx)
	s.Require().NoError(sourcesErr)
	s.Len(sources, 2, "each definition has one source")
	for _, source := range sources {
		s.Equal(ent.ObservationSourceKindAlertDefinition, source.Kind())
		s.Equal(obsrc.AttentionLevelDefault, source.AttentionLevel)
		s.Nil(source.AttentionSetAt)
	}
}

func (s *AlertServiceSuite) TestDefinitionSettings() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	f := s.newAlertServiceFixture(ctx, tdb)
	definition := f.record(ctx, testAlert{})

	labelled, labelsErr := f.alerts.SetAlertIdentityGroupLabels(ctx, definition.ID, []string{" service ", "service", ""})
	s.Require().NoError(labelsErr)
	s.Equal([]string{"service"}, labelled.IdentityGroupLabels)
	proposed := f.record(ctx, testAlert{at: 1, groupBy: []string{"pod"}})
	s.Equal([]string{"service"}, proposed.IdentityGroupLabels, "a source proposal does not replace a set value")
}

func (s *AlertServiceSuite) TestIdentityGroupLabelsPreserveReturnedAttention() {
	for _, level := range []obsrc.AttentionLevel{obsrc.AttentionLevelWatchOnly, obsrc.AttentionLevelJoinOnly} {
		s.Run(level.String(), func() {
			_, tdb := s.SetupTestDatabase()
			ctx, _ := s.NewIdentity(tdb, "alert owner")
			f := s.newAlertServiceFixture(ctx, tdb)
			definition := f.record(ctx, testAlert{})
			setAt := f.clock.Now()

			f.setAttention(ctx, definition, level)
			f.clock.Advance(time.Hour)

			labelled, labelsErr := f.alerts.SetAlertIdentityGroupLabels(ctx, definition.ID, []string{"service"})

			s.Require().NoError(labelsErr)
			s.Equal([]string{"service"}, labelled.IdentityGroupLabels)
			s.Require().NotNil(labelled.Edges.ObservationSource)
			s.Equal(level, labelled.Edges.ObservationSource.AttentionLevel)
			s.Require().NotNil(labelled.Edges.ObservationSource.AttentionSetAt)
			s.True(setAt.Equal(*labelled.Edges.ObservationSource.AttentionSetAt))

			f.clock.Advance(time.Hour)
			cleared, clearErr := f.alerts.SetAlertIdentityGroupLabels(ctx, definition.ID, nil)

			s.Require().NoError(clearErr)
			s.Empty(cleared.IdentityGroupLabels)
			s.Require().NotNil(cleared.Edges.ObservationSource)
			s.Equal(level, cleared.Edges.ObservationSource.AttentionLevel)
			s.Require().NotNil(cleared.Edges.ObservationSource.AttentionSetAt)
			s.True(setAt.Equal(*cleared.Edges.ObservationSource.AttentionSetAt))
		})
	}
}

func (s *AlertServiceSuite) TestListAlertsByAttentionLevel() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	f := s.newAlertServiceFixture(ctx, tdb)

	unset := f.record(ctx, testAlert{definition: "unset", title: "Unset", key: "a"})
	reset := f.record(ctx, testAlert{definition: "reset", title: "Reset", key: "b"})
	watched := f.record(ctx, testAlert{definition: "watched", title: "Watched", key: "c"})
	f.setAttention(ctx, reset, obsrc.AttentionLevelWatchOnly)
	f.setAttention(ctx, reset, obsrc.AttentionLevelDefault)
	f.setAttention(ctx, watched, obsrc.AttentionLevelWatchOnly)

	listIDs := func(level obsrc.AttentionLevel) []uuid.UUID {
		listed, listErr := f.alerts.ListAlerts(ctx, rez.ListAlertsParams{AttentionLevel: level})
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
	f := s.newAlertServiceFixture(ctx, tdb)

	definition := f.record(ctx, testAlert{at: 2, start: 2, key: "later", summary: "later window"})
	f.record(ctx, testAlert{at: 3, start: 0, key: "early-a", summary: "early a"})
	f.record(ctx, testAlert{at: 3, start: 0, key: "early-b", summary: "early b"})
	f.setAttention(ctx, definition, obsrc.AttentionLevelWatchOnly)

	episodes := f.episodes(ctx)
	s.Require().Len(episodes, 1)

	episode, getErr := f.alerts.GetAlertEpisode(ctx, episodes[0].ID)
	s.Require().NoError(getErr)
	s.Equal(episodes[0].ID, episode.ID)
	s.Require().NotNil(episode.Edges.AlertDefinition)
	s.Equal(definition.ID, episode.Edges.AlertDefinition.ID)
	s.Require().NotNil(episode.Edges.AlertDefinition.Edges.ObservationSource)
	s.Equal(f.sourceID(ctx, definition), episode.Edges.AlertDefinition.Edges.ObservationSource.ID)
	s.Equal(obsrc.AttentionLevelWatchOnly, episode.Edges.AlertDefinition.Edges.ObservationSource.AttentionLevel)

	windows := episode.Edges.Instances
	s.Require().Len(windows, 3)
	s.True(windows[0].FiredAt.Equal(windows[1].FiredAt), "earlier windows come first")
	s.True(bytes.Compare(windows[0].ID[:], windows[1].ID[:]) < 0, "windows that fired together are ordered by ID")
	s.True(windows[1].FiredAt.Before(windows[2].FiredAt), "later window comes last")
	s.Equal("later window", windows[2].Summary)

	_, missingErr := f.alerts.GetAlertEpisode(ctx, uuid.New())
	s.True(ent.IsNotFound(missingErr))
}

func (s *AlertServiceSuite) TestGetAlertMetricsCountsInstancesFiredInTheWindow() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)
	minute := func(m int) time.Time { return alertTestStart.Add(time.Duration(m) * time.Minute) }

	definition := f.record(ctx, testAlert{at: 0, start: 0, key: "at-from"})
	f.record(ctx, testAlert{at: 2, start: 2, key: "repeated"})
	f.record(ctx, testAlert{at: 3, start: 2, key: "repeated"})
	f.record(ctx, testAlert{at: 4, start: 2, key: "repeated", resolved: true})
	f.record(ctx, testAlert{at: 10, start: 10, key: "at-to"})
	f.record(ctx, testAlert{definition: "other-alert", title: "Other", at: 2, start: 2, key: "other"})

	instanceID := func(key string) uuid.UUID {
		queryInstance := tdb.Client(ctx).AlertInstance.Query().
			Where(ali.InstanceKey(key))
		id, queryErr := queryInstance.OnlyID(ctx)
		s.Require().NoError(queryErr)
		return id
	}
	addFeedback := func(key string, actionable bool, accurate alf.Accurate, docsAvailable, docsNeedUpdate bool) {
		createFeedback := tdb.Client(ctx).AlertFeedback.Create().
			SetAlertInstanceID(instanceID(key)).
			SetActionable(actionable).
			SetAccurate(accurate).
			SetDocumentationAvailable(docsAvailable).
			SetDocumentationNeedsUpdate(docsNeedUpdate)
		s.Require().NoError(createFeedback.Exec(ctx))
	}
	addFeedback("at-from", true, alf.AccurateYes, true, false)
	addFeedback("repeated", false, alf.AccurateUnknown, false, true)
	addFeedback("repeated", true, alf.AccurateNo, true, true)
	addFeedback("at-to", true, alf.AccurateYes, true, true)
	addFeedback("other", true, alf.AccurateYes, true, true)

	params := rez.GetAlertMetricsParams{AlertId: definition.ID, From: minute(0), To: minute(10)}
	metrics, metricsErr := f.alerts.GetAlertMetrics(ctx, params)
	s.Require().NoError(metricsErr)
	s.Equal(&ent.AlertMetrics{
		EventCount:              2,
		FeedbackCount:           3,
		FeedbackActionable:      2,
		FeedbackAccurate:        1,
		FeedbackAccurateUnknown: 1,
		FeedbackDocsAvailable:   2,
		FeedbackDocsNeedUpdate:  2,
	}, metrics, "the instance fired at From counts, the one fired at To does not, and repeated notifications count once")

	_, emptyWindowErr := f.alerts.GetAlertMetrics(ctx, rez.GetAlertMetricsParams{AlertId: definition.ID, From: minute(10), To: minute(10)})
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(emptyWindowErr))
}

func (s *AlertServiceSuite) TestListEventsOfAnAlert() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAlertServiceFixture(ctx, tdb)

	definition := f.record(ctx, testAlert{at: 0, key: "a", ref: "firing"})
	f.record(ctx, testAlert{at: 5, key: "a", ref: "resolved", resolved: true})
	f.record(ctx, testAlert{definition: "other-alert", title: "Other", at: 1, key: "b", ref: "other-alert"})
	deployedAt := alertTestStart.Add(2 * time.Minute)
	createDeployment := tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("alert-tests").
		SetProviderResourceRef("checkout-api").
		SetProviderEventSource("deployments").
		SetProviderEventRef("not-an-alert").
		SetKind("deployment").
		SetOccurredAt(deployedAt).
		SetLastOccurredAt(deployedAt).
		SetReceivedAt(deployedAt).
		SetAttributes([]byte("{}"))
	s.Require().NoError(createDeployment.Exec(ctx))

	events, eventsErr := NewEventsService(tdb, nil)
	s.Require().NoError(eventsErr)
	listRefs := func(params rez.ListEventsParams) ([]string, int) {
		params.OrderAsc = true
		result, listErr := events.ListEvents(ctx, params)
		s.Require().NoError(listErr)
		refs := make([]string, len(result.Data))
		for i, event := range result.Data {
			refs[i] = event.ProviderEventRef
		}
		return refs, result.Total
	}

	refs, total := listRefs(rez.ListEventsParams{AlertID: definition.ID})
	s.Equal([]string{"firing", "resolved"}, refs, "firing and resolved notifications of the alert, and nothing else")
	s.Equal(2, total)

	refs, total = listRefs(rez.ListEventsParams{AlertID: definition.ID, ListParams: ent.ListParams{PageSize: 1}})
	s.Equal([]string{"firing"}, refs)
	s.Equal(2, total, "the total counts the alert's events across pages")

	refs, _ = listRefs(rez.ListEventsParams{Kinds: []string{projections.KindAlertInstance, "deployment"}})
	s.Equal([]string{"firing", "other-alert", "not-an-alert", "resolved"}, refs, "events of any listed kind")
}
