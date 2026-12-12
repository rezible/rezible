package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/eventannotation"
	intgactivity "github.com/rezible/rezible/ent/integrationactivity"
	ne "github.com/rezible/rezible/ent/normalizedevent"
	nep "github.com/rezible/rezible/ent/normalizedeventprojection"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
)

const (
	pipelineTestProvider  = "test"
	pipelineTestNamespace = "pipeline-account"
	pipelineTestSource    = "pipeline-test"
)

type ProviderEventPipelineServiceSuite struct {
	dbTestSuite
}

func TestProviderEventPipelineServiceSuite(t *testing.T) {
	suite.Run(t, &ProviderEventPipelineServiceSuite{
		dbTestSuite: dbTestSuite{Suite: test.NewSuite()},
	})
}

// providerEventPipelineServiceFixture holds the database the ProviderEventPipelineServiceSuite tests use.
type providerEventPipelineServiceFixture struct {
	s   *ProviderEventPipelineServiceSuite
	tdb rez.Database
}

func (s *ProviderEventPipelineServiceSuite) newProviderEventPipelineServiceFixture(ctx context.Context, tdb rez.Database) *providerEventPipelineServiceFixture {
	return &providerEventPipelineServiceFixture{s: s, tdb: tdb}
}

func (f *providerEventPipelineServiceFixture) newPipelineService(jobSvc rez.JobService, proj rez.EventProjectionService) *ProviderEventPipelineService {
	processors := map[string]rez.ProviderEventProcessor{pipelineTestProvider: pipelineTestProcessor{}}
	return &ProviderEventPipelineService{
		db:       f.tdb,
		jobs:     jobSvc,
		ingester: NewProviderEventIngester(f.tdb, processors, proj, &KnowledgeGraphIngestionService{db: f.tdb}),
	}
}

func (s *ProviderEventPipelineServiceSuite) makeTestEvent() rez.ProviderEvent {
	receivedAt := time.Date(2026, 6, 4, 9, 30, 0, 0, time.UTC)
	return rez.ProviderEvent{
		Provider:            pipelineTestProvider,
		ProviderNamespace:   pipelineTestNamespace,
		ProviderEventSource: pipelineTestSource,
		ProviderEventRef:    "delivery-" + uuid.NewString(),
		ReceivedAt:          receivedAt,
		Attributes:          []byte(`{"summary":"received"}`),
	}
}

func (f *providerEventPipelineServiceFixture) makeTestUser(ctx context.Context) *ent.User {
	create := f.tdb.Client(ctx).User.Create().
		SetEmail("pipeline-test+" + uuid.NewString() + "@example.com").
		SetName("Pipeline Test User")
	user, userErr := create.Save(ctx)
	f.s.Require().NoError(userErr)

	return user
}

func (f *providerEventPipelineServiceFixture) createPipelineNormalizedEvent(ctx context.Context) *ent.NormalizedEvent {
	ev := f.s.makeTestEvent()
	createNormalized := f.tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider(ev.Provider).
		SetProviderNamespace(ev.ProviderNamespace).
		SetProviderEventSource(ev.ProviderEventSource).
		SetProviderEventRef("normalized-" + uuid.NewString()).
		SetProviderResourceRef("subject-1").
		SetKind("pipeline_test").
		SetOccurredAt(ev.ReceivedAt.Add(-time.Minute)).
		SetLastOccurredAt(ev.ReceivedAt.Add(-time.Minute)).
		SetReceivedAt(ev.ReceivedAt).
		SetAttributes([]byte(`{"summary": "processed subject-1"}`))
	normalized, normalizedErr := createNormalized.Save(ctx)
	f.s.Require().NoError(normalizedErr)

	return normalized
}

func (s *ProviderEventPipelineServiceSuite) TestIngestProcessAndProjectEndToEnd() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)

	jobSvc := mocks.NewMockJobService(s.T())

	projector := &countingEventProjectionService{}
	svc := f.newPipelineService(jobSvc, projector)

	ev := s.makeTestEvent()
	integrationID := f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
	ev.IntegrationID = &integrationID

	var capturedProcessArgs *jobs.ProcessProviderEventArgs
	jobSvc.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, args river.JobArgs, opts *river.InsertOpts) {
			s.Require().NotNil(opts)
			s.True(opts.UniqueOpts.ByArgs)

			var ok bool
			capturedProcessArgs, ok = args.(*jobs.ProcessProviderEventArgs)
			s.Require().True(ok)
		}).
		Return(&rivertype.JobInsertResult{}, nil).
		Once()

	s.Require().NoError(svc.Ingest(ctx, ev))
	s.Equal(ev, capturedProcessArgs.Event)

	var capturedProjectArgs jobs.ProjectNormalizedEvent
	jobSvc.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
			s.Require().Len(params, 1)

			var ok bool
			capturedProjectArgs, ok = params[0].Args.(jobs.ProjectNormalizedEvent)
			s.Require().True(ok)

			return []*rivertype.JobInsertResult{{}}, nil
		}).
		Once()

	s.Require().NoError(svc.HandleProcessEventJob(ctx, capturedProcessArgs))

	queryNormalized := tdb.Client(ctx).NormalizedEvent.Query().
		Where(ne.ProviderEventRef(ev.ProviderEventRef))
	normalized, normalizedErr := queryNormalized.Only(ctx)
	s.Require().NoError(normalizedErr)
	s.Equal(pipelineTestProvider, normalized.Provider)
	s.Equal(pipelineTestNamespace, normalized.ProviderNamespace)
	s.Equal(pipelineTestSource, normalized.ProviderEventSource)
	s.Equal(ev.IntegrationID, normalized.IntegrationID)
	s.Equal("subject-1", normalized.ProviderResourceRef)
	s.Equal("pipeline_test", normalized.Kind)
	s.Equal(`{"summary": "processed subject-1"}`, string(normalized.Attributes))
	s.Equal(normalized.ID, capturedProjectArgs.EventId)

	s.Require().NoError(svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: capturedProjectArgs}))

	s.Require().NotZero(projector.calls)

	queryProj := tdb.Client(ctx).NormalizedEventProjection.Query().
		Where(nep.EventID(normalized.ID))
	proj, projErr := queryProj.Only(ctx)
	s.Require().NoError(projErr)
	s.False(proj.CompletedAt.IsZero())
}

func (s *ProviderEventPipelineServiceSuite) TestIngesterProcessesAndProjectsDirectly() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)

	projector := &countingEventProjectionService{}
	processors := map[string]rez.ProviderEventProcessor{pipelineTestProvider: pipelineTestProcessor{}}
	ingester := NewProviderEventIngester(tdb, processors, projector, &KnowledgeGraphIngestionService{db: tdb})
	ev := s.makeTestEvent()

	ids, processErr := ingester.ProcessProviderEvent(ctx, ev)
	s.Require().NoError(processErr)
	s.Require().Len(ids.NewEventIDs, 1)

	s.Require().NoError(ingester.ProjectNormalizedEvent(ctx, ids.NewEventIDs[0], false))
	s.Equal(1, projector.calls)
	_, projErr := f.getProjection(ctx, ids.NewEventIDs[0])
	s.Require().NoError(projErr)

	duplicateIDs, duplicateErr := ingester.ProcessProviderEvent(ctx, ev)
	s.Require().NoError(duplicateErr)
	s.Empty(duplicateIDs.NewEventIDs)
	s.Empty(duplicateIDs.Reobservations)
}

func (s *ProviderEventPipelineServiceSuite) TestSyncEventsEnqueuesEventPointers() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	event := s.makeTestEvent()
	integrationID := f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
	event.IntegrationID = &integrationID

	secondEvent := event
	secondEvent.ProviderEventRef = "second-event"

	jq := mocks.NewMockJobService(s.T())
	jq.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params []river.InsertManyParams) {
			s.Require().Len(params, 2)
			for i, param := range params {
				args, argsOK := param.Args.(*jobs.ProcessProviderEventArgs)
				s.Require().True(argsOK)
				s.Equal([]rez.ProviderEvent{event, secondEvent}[i], args.Event)
				s.True(param.InsertOpts.UniqueOpts.ByArgs)
			}
		}).
		Return([]*rivertype.JobInsertResult{{}, {}}, nil).
		Once()

	querierFn := func(yield func(*rez.ProviderEventQueryResult, error) bool) {
		if yield(&rez.ProviderEventQueryResult{
			Event:                          event,
			ProviderEventSourceCursorAfter: new("next"),
		}, nil) {
			yield(&rez.ProviderEventQueryResult{Event: secondEvent}, nil)
		}
	}

	svc := f.newPipelineService(jq, nil)
	result := svc.SyncEvents(ctx, integrationID, providerEventQuerierFunc(querierFn), make(rez.ProviderEventSourceCursors))
	s.Require().Empty(result.SyncErrors)
	s.Equal(2, result.EventsIngested)
	activity, activityErr := tdb.Client(ctx).IntegrationActivity.Query().
		Where(intgactivity.IntegrationID(integrationID)).
		Only(ctx)
	s.Require().NoError(activityErr)
	s.NotNil(activity.LastSyncedAt, "a sync without errors is recorded")
}

func (s *ProviderEventPipelineServiceSuite) TestIngestManyQueuesAllEventsInOneInsert() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	event := s.makeTestEvent()
	secondEvent := s.makeTestEvent()

	jq := mocks.NewMockJobService(s.T())
	jq.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params []river.InsertManyParams) {
			s.Require().Len(params, 2)
			for i, param := range params {
				args, argsOK := param.Args.(*jobs.ProcessProviderEventArgs)
				s.Require().True(argsOK)
				s.Equal([]rez.ProviderEvent{event, secondEvent}[i], args.Event)
				s.True(param.InsertOpts.UniqueOpts.ByArgs)
			}
		}).
		Return([]*rivertype.JobInsertResult{{}, {}}, nil).
		Once()

	svc := f.newPipelineService(jq, nil)
	s.Require().NoError(svc.IngestMany(ctx, []rez.ProviderEvent{event, secondEvent}))
}

func (s *ProviderEventPipelineServiceSuite) TestIngestRecordsWhenTheIntegrationLastSentEvents() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	event := s.makeTestEvent()
	integrationID := f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
	event.IntegrationID = &integrationID
	lastReceived := func() *time.Time {
		activity, activityErr := tdb.Client(ctx).IntegrationActivity.Query().
			Where(intgactivity.IntegrationID(integrationID)).
			Only(ctx)
		s.Require().NoError(activityErr)
		return activity.LastEventReceivedAt
	}

	jq := mocks.NewMockJobService(s.T())
	jq.EXPECT().InsertMany(mock.Anything, mock.Anything).Return([]*rivertype.JobInsertResult{{}}, nil)

	s.Require().NoError(f.newPipelineService(jq, nil).IngestMany(ctx, []rez.ProviderEvent{event}))
	first := lastReceived()
	s.Require().NotNil(first, "first delivery is recorded")

	s.Require().NoError(f.newPipelineService(jq, nil).IngestMany(ctx, []rez.ProviderEvent{event}))
	s.True(first.Equal(*lastReceived()), "a delivery within a minute of the last is not written")
}

func (s *ProviderEventPipelineServiceSuite) TestSyncOfOnlyKnownEventsDoesNotCountAsReceived() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	event := s.makeTestEvent()
	integrationID := f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
	event.IntegrationID = &integrationID

	jq := mocks.NewMockJobService(s.T())
	jq.EXPECT().InsertMany(mock.Anything, mock.Anything).
		Return([]*rivertype.JobInsertResult{{UniqueSkippedAsDuplicate: true}}, nil).
		Once()
	svc := f.newPipelineService(jq, nil)
	querier := func(yield func(*rez.ProviderEventQueryResult, error) bool) {
		yield(&rez.ProviderEventQueryResult{Event: event}, nil)
	}

	result := svc.SyncEvents(ctx, integrationID, providerEventQuerierFunc(querier), rez.ProviderEventSourceCursors{})
	s.Require().Empty(result.SyncErrors)
	s.Equal(1, result.NumDuplicates)
	activity, activityErr := tdb.Client(ctx).IntegrationActivity.Query().
		Where(intgactivity.IntegrationID(integrationID)).
		Only(ctx)
	s.Require().NoError(activityErr)
	s.Nil(activity.LastEventReceivedAt)
}

func (s *ProviderEventPipelineServiceSuite) TestIngestManyQueuesNothingWhenAnyEventIsInvalid() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	invalid := s.makeTestEvent()
	invalid.ProviderEventRef = ""

	// The job service mock fails the test on any insert.
	svc := f.newPipelineService(mocks.NewMockJobService(s.T()), nil)
	s.Require().Error(svc.IngestMany(ctx, []rez.ProviderEvent{s.makeTestEvent(), invalid}))
}

type providerEventQuerierFunc func(func(*rez.ProviderEventQueryResult, error) bool)

func (f providerEventQuerierFunc) QueryProviderEvents(context.Context, rez.ProviderEventSourceCursors) iter.Seq2[*rez.ProviderEventQueryResult, error] {
	return func(yield func(*rez.ProviderEventQueryResult, error) bool) {
		f(yield)
	}
}

func (s *ProviderEventPipelineServiceSuite) TestProcessProviderEventDoesNotReinsertOrReprojectDuplicate() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)

	jobSvc := mocks.NewMockJobService(s.T())
	jobSvc.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		Return([]*rivertype.JobInsertResult{{}}, nil).
		Once()

	svc := f.newPipelineService(jobSvc, nil)

	args := &jobs.ProcessProviderEventArgs{
		Event: s.makeTestEvent(),
	}

	s.Require().NoError(svc.HandleProcessEventJob(ctx, args))
	s.Require().NoError(svc.HandleProcessEventJob(ctx, args))

	queryCount := tdb.Client(ctx).NormalizedEvent.Query().
		Where(ne.ProviderEventRef(args.Event.ProviderEventRef))
	count, countErr := queryCount.Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(1, count)
}

func (s *ProviderEventPipelineServiceSuite) TestNormalizedEventIdentityIncludesNamespaceAndResource() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)

	jobSvc := mocks.NewMockJobService(s.T())
	jobSvc.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params []river.InsertManyParams) {
			s.Len(params, 2)
		}).
		Return([]*rivertype.JobInsertResult{{}, {}}, nil).
		Twice()

	svc := f.newPipelineService(jobSvc, nil)
	processors := map[string]rez.ProviderEventProcessor{
		pipelineTestProvider: multiResourcePipelineProcessor{},
	}
	svc.ingester = NewProviderEventIngester(tdb, processors, nil, &KnowledgeGraphIngestionService{db: tdb})
	event := s.makeTestEvent()
	event.ProviderEventRef = "same-delivery"

	processArgs := &jobs.ProcessProviderEventArgs{
		Event: event,
	}
	s.Require().NoError(svc.HandleProcessEventJob(ctx, processArgs))

	otherNamespaceEvent := event
	otherNamespaceEvent.ProviderNamespace = "another-pipeline-account"
	otherProcessArgs := &jobs.ProcessProviderEventArgs{
		Event: otherNamespaceEvent,
	}
	s.Require().NoError(svc.HandleProcessEventJob(ctx, otherProcessArgs))

	queryEvents := tdb.Client(ctx).NormalizedEvent.Query().
		Where(ne.ProviderEventRef(event.ProviderEventRef))
	normalized, queryErr := queryEvents.All(ctx)
	s.Require().NoError(queryErr)
	s.Require().Len(normalized, 4)
	type eventIdentity struct{ namespace, resource string }
	identities := make([]eventIdentity, 0, len(normalized))
	for index, item := range normalized {
		identities = append(identities, eventIdentity{
			namespace: item.ProviderNamespace,
			resource:  item.ProviderResourceRef,
		})
		s.NotEqual(uuid.Nil, item.ID)
		for _, previous := range normalized[:index] {
			s.NotEqual(previous.ID, item.ID)
		}
	}
	s.ElementsMatch([]eventIdentity{
		{
			namespace: pipelineTestNamespace,
			resource:  "subject-1",
		},
		{
			namespace: pipelineTestNamespace,
			resource:  "subject-2",
		},
		{
			namespace: otherNamespaceEvent.ProviderNamespace,
			resource:  "subject-1",
		},
		{
			namespace: otherNamespaceEvent.ProviderNamespace,
			resource:  "subject-2",
		},
	}, identities)
}

func (f *providerEventPipelineServiceFixture) createProjectionResult(ctx context.Context, eventId uuid.UUID) {
	createNormalizedEventProjection := f.tdb.Client(ctx).NormalizedEventProjection.Create().
		SetEventID(eventId)

	f.s.Require().NoError(createNormalizedEventProjection.Exec(ctx))
}

func (f *providerEventPipelineServiceFixture) getProjection(ctx context.Context, eventId uuid.UUID) (*ent.NormalizedEventProjection, error) {
	queryNormalizedEventProjection := f.tdb.Client(ctx).NormalizedEventProjection.Query().
		Where(nep.EventID(eventId))

	return queryNormalizedEventProjection.Only(ctx)
}

func (s *ProviderEventPipelineServiceSuite) TestProjectionSkipsEventWithReceipt() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	projector := &countingEventProjectionService{}
	svc := f.newPipelineService(mocks.NewMockJobService(s.T()), projector)
	ev := f.createPipelineNormalizedEvent(ctx)

	f.createProjectionResult(ctx, ev.ID)

	s.Require().NoError(svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: jobs.ProjectNormalizedEvent{
		EventId: ev.ID,
	}}))
	s.Equal(0, projector.calls)
}

func (s *ProviderEventPipelineServiceSuite) TestProjectionFailureRollsBackProjectorWrites() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	creator := f.makeTestUser(ctx)
	projector := &rollbackPipelineProjector{
		db:        tdb,
		creatorID: creator.ID,
	}
	svc := f.newPipelineService(mocks.NewMockJobService(s.T()), projector)
	ev := f.createPipelineNormalizedEvent(ctx)

	projectionErr := svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: jobs.ProjectNormalizedEvent{
		EventId: ev.ID,
	}})
	s.Require().Error(projectionErr)
	var cancelErr *river.JobCancelError
	s.Require().ErrorAs(projectionErr, &cancelErr)

	_, projErr := f.getProjection(ctx, ev.ID)
	s.True(ent.IsNotFound(projErr))

	queryCount := tdb.Client(ctx).EventAnnotation.Query().
		Where(eventannotation.EventID(ev.ID))
	count, countErr := queryCount.Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(0, count)
}

func (s *ProviderEventPipelineServiceSuite) TestRetryableProjectionFailureReturnsError() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	svc := f.newPipelineService(mocks.NewMockJobService(s.T()), &retryablePipelineProjector{})
	ev := f.createPipelineNormalizedEvent(ctx)

	projectionErr := svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: jobs.ProjectNormalizedEvent{
		EventId: ev.ID,
	}})
	s.Require().Error(projectionErr)
	s.True(jobs.IsRetryableError(projectionErr))

	_, projErr := f.getProjection(ctx, ev.ID)
	s.True(ent.IsNotFound(projErr))
}

func (s *ProviderEventPipelineServiceSuite) TestTransientDatabaseProjectionFailureReturnsRetryableError() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	transientErr := errors.New("database deadlock")
	projector := &transientDatabasePipelineProjector{
		projectionErr: transientErr,
	}
	svc := f.newPipelineService(mocks.NewMockJobService(s.T()), projector)
	svc.db = transientDatabase{
		Database:     tdb,
		transientErr: transientErr,
	}
	ev := f.createPipelineNormalizedEvent(ctx)

	projectionErr := svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: jobs.ProjectNormalizedEvent{
		EventId: ev.ID,
	}})
	s.Require().Error(projectionErr)
	s.True(jobs.IsRetryableError(projectionErr))

	_, projErr := f.getProjection(ctx, ev.ID)
	s.True(ent.IsNotFound(projErr))
}

func (s *ProviderEventPipelineServiceSuite) TestEventWorkersClassifyFailures() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	transientErr := errors.New("database deadlock")
	cases := map[string]struct {
		projectionErr error
		retryable     bool
	}{
		"transient database failure":   {projectionErr: transientErr, retryable: true},
		"explicitly retryable failure": {projectionErr: jobs.MarkRetryableError(errors.New("not ready")), retryable: true},
		"found merged on its re-read": {
			projectionErr: fmt.Errorf("resolve entity: %w", errs.ErrKnowledgeSubjectMerged),
			retryable:     true,
		},
		"lost a race to create a row": {
			projectionErr: fmt.Errorf("create incident: %w", &pgconn.PgError{Code: "23505", ConstraintName: "incident_tenant_id_provider_provider_namespace_provider_resource_ref"}),
			retryable:     true,
		},
		"stopped before finishing": {
			projectionErr: fmt.Errorf("query event: %w", context.Canceled),
			retryable:     true,
		},
		"refused by a foreign key": {
			projectionErr: fmt.Errorf("create annotation: %w", &pgconn.PgError{Code: "23503", ConstraintName: "discussion_threads_users_user"}),
		},
		"refused with a reason": {
			projectionErr: fmt.Errorf("decode alert: %w", errs.New(errs.CodeUnprocessable, "The alert has no fingerprint.")),
		},
	}
	for name, tc := range cases {
		s.Run(name, func() {
			projector := &transientDatabasePipelineProjector{projectionErr: tc.projectionErr}
			svc := f.newPipelineService(mocks.NewMockJobService(s.T()), projector)
			svc.db = transientDatabase{Database: tdb, transientErr: transientErr}
			projected := f.createPipelineNormalizedEvent(ctx)
			projectionErr := svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: jobs.ProjectNormalizedEvent{
				EventId: projected.ID,
			}})

			svc.ingester = &failingReobservationIngester{ProviderEventIngester: svc.ingester, failure: tc.projectionErr}
			repeated := f.createPipelineNormalizedEvent(ctx)
			repeatErr := svc.HandleEventReobservationJob(ctx, jobs.ReobserveNormalizedEvent{EventId: repeated.ID, At: repeated.OccurredAt})

			for operation, run := range map[eventOperation]struct {
				eventID uuid.UUID
				jobErr  error
			}{
				eventOperationProjection:    {eventID: projected.ID, jobErr: projectionErr},
				eventOperationReobservation: {eventID: repeated.ID, jobErr: repeatErr},
			} {
				s.Require().Error(run.jobErr, operation.name)
				stored, getErr := tdb.Client(ctx).NormalizedEvent.Get(ctx, run.eventID)
				s.Require().NoError(getErr)
				if tc.retryable {
					s.True(jobs.IsRetryableError(run.jobErr), operation.name)
					s.Nil(stored.FailedAt, "an event whose %s will be retried has not failed", operation.name)
					s.Nil(stored.FailureReason)
					continue
				}
				var cancelErr *river.JobCancelError
				s.ErrorAs(run.jobErr, &cancelErr, operation.name)
				s.NotNil(stored.FailedAt, "an event whose %s was cancelled is marked failed", operation.name)
				s.Require().NotNil(stored.FailureReason, operation.name)
				s.Contains(*stored.FailureReason, operation.failure, "the reason names the work that failed")
				s.Contains(*stored.FailureReason, errs.PublicMessage(tc.projectionErr), "the reason carries the error's public text")
				s.NotContains(*stored.FailureReason, "create annotation", "the cause is not shown")
			}
		})
	}
}

type failingReobservationIngester struct {
	rez.ProviderEventIngester
	failure error
}

func (i *failingReobservationIngester) ReobserveNormalizedEvent(context.Context, uuid.UUID, time.Time) error {
	return i.failure
}

func (s *ProviderEventPipelineServiceSuite) TestProjectionPanicCancelsJobWithoutReceipt() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	svc := f.newPipelineService(mocks.NewMockJobService(s.T()), &panickingEventProjectionService{
		panicText: "boom",
	})
	ev := f.createPipelineNormalizedEvent(ctx)

	projectionErr := svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: jobs.ProjectNormalizedEvent{
		EventId: ev.ID,
	}})
	s.Require().Error(projectionErr)
	var cancelErr *river.JobCancelError
	s.Require().ErrorAs(projectionErr, &cancelErr)
	s.Contains(projectionErr.Error(), "projector panic: boom")

	_, projErr := f.getProjection(ctx, ev.ID)
	s.True(ent.IsNotFound(projErr))
}

func (s *ProviderEventPipelineServiceSuite) TestConcurrentProjectionRunsHandlerOnce() {
	tenantCtx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(tenantCtx, tdb)
	ctx, cancel := context.WithTimeout(tenantCtx, 10*time.Second)
	defer cancel()
	projector := &blockingPipelineProjector{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	svc := f.newPipelineService(mocks.NewMockJobService(s.T()), projector)
	ev := f.createPipelineNormalizedEvent(ctx)
	args := jobs.ProjectNormalizedEvent{
		EventId: ev.ID,
	}
	results := make(chan error, 2)

	go func() {
		results <- svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: args})
	}()
	select {
	case <-projector.started:
	case <-ctx.Done():
		s.FailNow("projector did not start", ctx.Err().Error())
	}
	go func() {
		results <- svc.HandleEventProjectionJob(ctx, &river.Job[jobs.ProjectNormalizedEvent]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: args})
	}()
	close(projector.release)

	for range 2 {
		select {
		case projectionErr := <-results:
			s.Require().NoError(projectionErr)
		case <-ctx.Done():
			s.FailNow("concurrent projections did not finish", ctx.Err().Error())
		}
	}
	s.Equal(int32(1), projector.calls.Load())
	_, receiptErr := f.getProjection(ctx, ev.ID)
	s.Require().NoError(receiptErr)
}

type pipelineTestProcessor struct{}

func (pipelineTestProcessor) ProcessProviderEvent(_ context.Context, ev rez.ProviderEvent) (ent.NormalizedEvents, error) {
	return ent.NormalizedEvents{
		{
			Provider:            ev.Provider,
			ProviderNamespace:   ev.ProviderNamespace,
			ProviderEventSource: ev.ProviderEventSource,
			ProviderEventRef:    ev.ProviderEventRef,
			ProviderResourceRef: "subject-1",
			Kind:                "pipeline_test",
			OccurredAt:          ev.ReceivedAt.Add(-time.Minute),
			ReceivedAt:          ev.ReceivedAt,
			Attributes:          []byte(`{"summary": "processed subject-1"}`),
		},
	}, nil
}

type multiResourcePipelineProcessor struct{}

func (multiResourcePipelineProcessor) ProcessProviderEvent(_ context.Context, ev rez.ProviderEvent) (ent.NormalizedEvents, error) {
	return ent.NormalizedEvents{
		{
			Provider:            ev.Provider,
			ProviderNamespace:   ev.ProviderNamespace,
			ProviderEventSource: ev.ProviderEventSource,
			ProviderEventRef:    ev.ProviderEventRef,
			ProviderResourceRef: "subject-1",
			Kind:                "pipeline_test",
			OccurredAt:          ev.ReceivedAt.Add(-time.Minute),
			ReceivedAt:          ev.ReceivedAt,
			Attributes:          []byte(`{"summary": "processed subject-1"}`),
		},
		{
			Provider:            ev.Provider,
			ProviderNamespace:   ev.ProviderNamespace,
			ProviderEventSource: ev.ProviderEventSource,
			ProviderEventRef:    ev.ProviderEventRef,
			ProviderResourceRef: "subject-2",
			Kind:                "pipeline_test",
			OccurredAt:          ev.ReceivedAt.Add(-time.Minute),
			ReceivedAt:          ev.ReceivedAt,
			Attributes:          []byte(`{"summary": "processed subject-2"}`),
		},
	}, nil
}

type panickingEventProjectionService struct {
	panicText string
}

func (p *panickingEventProjectionService) GetEventProjectorFunc(*ent.NormalizedEvent) (rez.EventProjectorFunc, bool) {
	return func(context.Context, *ent.NormalizedEvent) ([]rez.ProjectedEntityRef, error) {
		msg := p.panicText
		if msg == "" {
			msg = "boom"
		}
		panic(msg)
	}, true
}

type countingEventProjectionService struct {
	calls int
}

func (p *countingEventProjectionService) GetEventProjectorFunc(*ent.NormalizedEvent) (rez.EventProjectorFunc, bool) {
	return func(context.Context, *ent.NormalizedEvent) ([]rez.ProjectedEntityRef, error) {
		p.calls++
		return nil, nil
	}, true
}

type blockingPipelineProjector struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (p *blockingPipelineProjector) GetEventProjectorFunc(*ent.NormalizedEvent) (rez.EventProjectorFunc, bool) {
	return func(ctx context.Context, _ *ent.NormalizedEvent) ([]rez.ProjectedEntityRef, error) {
		p.calls.Add(1)
		close(p.started)
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, nil
	}, true
}

type rollbackPipelineProjector struct {
	db        rez.Database
	creatorID uuid.UUID
}

func (p *rollbackPipelineProjector) GetEventProjectorFunc(*ent.NormalizedEvent) (rez.EventProjectorFunc, bool) {
	return func(ctx context.Context, ev *ent.NormalizedEvent) ([]rez.ProjectedEntityRef, error) {
		create := p.db.Client(ctx).EventAnnotation.Create().
			SetEventID(ev.ID).
			SetCreatorID(p.creatorID).
			SetMinutesOccupied(1).
			SetNotes("should roll back").
			SetTags([]string{"rollback"})
		if createErr := create.Exec(ctx); createErr != nil {
			return nil, createErr
		}
		return nil, errors.New("projection failed after write")
	}, true
}

type retryablePipelineProjector struct{}

func (p *retryablePipelineProjector) GetEventProjectorFunc(*ent.NormalizedEvent) (rez.EventProjectorFunc, bool) {
	return func(ctx context.Context, ev *ent.NormalizedEvent) ([]rez.ProjectedEntityRef, error) {
		return nil, jobs.MarkRetryableError(fmt.Errorf("dependency not ready"))
	}, true
}

type transientDatabase struct {
	rez.Database
	transientErr error
}

func (d transientDatabase) IsTransientError(projectionErr error) bool {
	return errors.Is(projectionErr, d.transientErr)
}

type transientDatabasePipelineProjector struct {
	projectionErr error
}

func (p *transientDatabasePipelineProjector) GetEventProjectorFunc(*ent.NormalizedEvent) (rez.EventProjectorFunc, bool) {
	return func(ctx context.Context, ev *ent.NormalizedEvent) ([]rez.ProjectedEntityRef, error) {
		return nil, p.projectionErr
	}, true
}

// listingTestProcessor observes one subject per value of a listing, as a provider that lists what it observes
// does.
type listingTestProcessor struct{}

func (listingTestProcessor) ProcessProviderEvent(_ context.Context, ev rez.ProviderEvent) (ent.NormalizedEvents, error) {
	var values []string
	if decodeErr := json.Unmarshal(ev.Attributes, &values); decodeErr != nil {
		return nil, decodeErr
	}
	events := make(ent.NormalizedEvents, len(values))
	for i, value := range values {
		events[i] = &ent.NormalizedEvent{
			Provider:            ev.Provider,
			ProviderNamespace:   ev.ProviderNamespace,
			ProviderEventSource: ev.ProviderEventSource,
			ProviderEventRef:    ev.ProviderEventRef,
			ProviderResourceRef: "service:" + value,
			Kind:                "pipeline_test",
			OccurredAt:          ev.ReceivedAt,
			ReceivedAt:          ev.ReceivedAt,
			Attributes:          []byte(`{}`),
		}
	}
	return events, nil
}

func (s *ProviderEventPipelineServiceSuite) TestSyncedListingIsIngestedOnce() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderEventPipelineServiceFixture(ctx, tdb)
	integrationID := f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
	const listingProvider = "listing"

	var processArgs []*jobs.ProcessProviderEventArgs
	projected := 0
	jobSvc := mocks.NewMockJobService(s.T())
	jobSvc.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
			for _, param := range params {
				switch args := param.Args.(type) {
				case *jobs.ProcessProviderEventArgs:
					processArgs = append(processArgs, args)
				case jobs.ProjectNormalizedEvent:
					projected++
				}
			}
			return make([]*rivertype.JobInsertResult, len(params)), nil
		})
	processors := map[string]rez.ProviderEventProcessor{listingProvider: listingTestProcessor{}}
	svc := &ProviderEventPipelineService{
		db:       tdb,
		jobs:     jobSvc,
		ingester: NewProviderEventIngester(tdb, processors, nil, &KnowledgeGraphIngestionService{db: tdb}),
	}

	// Each sync lists the same values; only when it was received differs.
	syncListing := func(receivedAt time.Time) {
		listing := rez.ProviderEvent{
			Provider:            listingProvider,
			ProviderNamespace:   pipelineTestNamespace,
			ProviderEventSource: "services",
			ProviderEventRef:    "services:digest",
			ReceivedAt:          receivedAt,
			Attributes:          []byte(`["checkout-api","payments","search"]`),
		}
		querier := func(yield func(*rez.ProviderEventQueryResult, error) bool) {
			yield(&rez.ProviderEventQueryResult{Event: listing, ProviderEventSourceCursorAfter: new("services")}, nil)
		}
		processArgs = nil
		result := svc.SyncEvents(ctx, integrationID, providerEventQuerierFunc(querier), rez.ProviderEventSourceCursors{})
		s.Require().Empty(result.SyncErrors)
		s.Require().Len(processArgs, 1)
		s.Require().NoError(svc.HandleProcessEventJob(ctx, processArgs[0]))
	}

	syncListing(time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC))
	s.Equal(3, projected)

	syncListing(time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC))
	s.Equal(3, projected, "the same listing again ingests nothing")

	queryNormalized := tdb.Client(ctx).NormalizedEvent.Query().
		Where(ne.Provider(listingProvider))
	count, countErr := queryNormalized.Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(3, count)
}
