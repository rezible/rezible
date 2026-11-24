package watermill

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/internal/postgres"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/messages"
	"github.com/rezible/rezible/test"
)

type MessageQueueSuite struct {
	test.Suite
}

func TestMessageQueueSuite(t *testing.T) {
	suite.Run(t, &MessageQueueSuite{Suite: test.NewSuite()})
}

func (s *MessageQueueSuite) TestMessageExecutionContextRoundTripsTenantActor() {
	ctx := execution.NewTenantContext(s.T().Context(), 42)
	expected := execution.GetContext(ctx)
	msg := message.NewMessage(uuid.NewString(), []byte("event"))
	msg.SetContext(ctx)
	s.Require().NoError(setMessageExecutionContext(msg))

	msg.SetContext(s.T().Context())
	s.Require().NoError((&MessageQueue{}).restoreMessageContext(msg))

	s.Equal(expected, execution.GetContext(msg.Context()))
}

type failingTestEvent struct{}

func (failingTestEvent) MessageName() string { return "test.failing.v1" }

func (s *MessageQueueSuite) TestFailingHandlerStopsAfterItsRetries() {
	var calls atomic.Int64
	handler := messages.NewEventHandler("test.failing", func(context.Context, *failingTestEvent) error {
		calls.Add(1)
		return errors.New("always fails")
	})
	pool := s.SetupTestPool()
	queue := s.runQueue(pool, handler)

	publishCtx := execution.NewTenantContext(s.T().Context(), s.createTenant(pool))
	s.Require().NoError(queue.Publish(publishCtx, failingTestEvent{}))

	// The first attempt and two retries, a second apart; then it goes to the poison queue and is not redelivered.
	s.Eventually(func() bool { return calls.Load() >= 3 }, 10*time.Second, 50*time.Millisecond)
	time.Sleep(2 * time.Second)
	s.Equal(int64(3), calls.Load())
}

type outboxTestEvent struct {
	Name string `json:"name"`
}

func (outboxTestEvent) MessageName() string { return "test.outbox.v1" }

func (s *MessageQueueSuite) TestPublishDeliveredOnlyOnCommit() {
	pool := s.SetupTestPool()
	db, dbErr := postgres.NewPgxPoolDatabaseClient(pool, s.EncryptionKey())
	s.Require().NoError(dbErr)

	type delivery struct {
		name     string
		tenantID int
	}
	received := make(chan delivery, 2)
	handler := messages.NewEventHandler("test.outbox", func(ctx context.Context, ev *outboxTestEvent) error {
		tenantID, _ := execution.GetContext(ctx).TenantID()
		received <- delivery{name: ev.Name, tenantID: tenantID}
		return nil
	})
	queue := s.runQueue(pool, handler)

	tenantID := s.createTenant(pool)
	ctx := execution.NewTenantContext(s.T().Context(), tenantID)
	errRollback := errors.New("roll back")
	rollbackErr := db.WithTx(ctx, func(txCtx context.Context, _ *ent.Client) error {
		s.Require().NoError(queue.Publish(txCtx, outboxTestEvent{Name: "rolled back"}))
		return errRollback
	})
	s.Require().ErrorIs(rollbackErr, errRollback)
	commitErr := db.WithTx(ctx, func(txCtx context.Context, _ *ent.Client) error {
		if publishErr := queue.Publish(txCtx, outboxTestEvent{Name: "committed"}); publishErr != nil {
			return publishErr
		}
		// Several outbox polls pass with the transaction open; neither event may be delivered yet.
		s.Never(func() bool { return len(received) > 0 }, time.Second, 50*time.Millisecond)
		return nil
	})
	s.Require().NoError(commitErr)

	select {
	case got := <-received:
		s.Equal(delivery{name: "committed", tenantID: tenantID}, got)
	case <-time.After(10 * time.Second):
		s.FailNow("committed event was not delivered")
	}
}

type handledTestEvent struct {
	Name string `json:"name"`
}

func (handledTestEvent) MessageName() string { return "test.handled.v1" }

func (s *MessageQueueSuite) TestLiveSubscriberThatDoesNotReadDoesNotHoldForwarding() {
	pool := s.SetupTestPool()
	handled := make(chan string, 10)
	handler := messages.NewEventHandler("test.handled", func(_ context.Context, ev *handledTestEvent) error {
		handled <- ev.Name
		return nil
	})
	q := s.runQueue(pool, handler)

	ctx := execution.NewTenantContext(s.T().Context(), s.createTenant(pool))
	subscriberCtx, cancelSubscriber := context.WithCancel(ctx)
	var liveReceived atomic.Int64
	stuck := messages.NewEventHandler("test.live.stuck", func(ctx context.Context, _ *handledTestEvent) error {
		liveReceived.Add(1)
		<-ctx.Done()
		return nil
	})
	subscribed := make(chan error, 1)
	go func() {
		subscribed <- q.Subscribe(subscriberCtx, nil, stuck)
	}()
	s.T().Cleanup(func() {
		cancelSubscriber()
		s.NoError(<-subscribed, "live subscription")
	})

	// The subscription starts in the background with no signal that it is ready, so publish until the live
	// subscriber holds an event.
	warmUp := time.NewTicker(100 * time.Millisecond)
	defer warmUp.Stop()
	warmUpDeadline := time.After(10 * time.Second)
	for liveReceived.Load() == 0 {
		s.Require().NoError(q.Publish(ctx, handledTestEvent{Name: "warm up"}))
		select {
		case <-warmUp.C:
		case <-warmUpDeadline:
			s.FailNow("the live subscriber received no event")
		}
	}

	s.Require().NoError(q.Publish(ctx, handledTestEvent{Name: "after"}))
	deadline := time.After(10 * time.Second)
	for {
		select {
		case got := <-handled:
			if got == "after" {
				return
			}
		case <-deadline:
			s.FailNow("event was not handled while a live subscriber held an earlier one")
		}
	}
}

// createTenant creates a tenant on the pool's database, for messages to name.
func (s *MessageQueueSuite) createTenant(pool *postgres.ConnectionPool) int {
	db, dbErr := postgres.NewPgxPoolDatabaseClient(pool, s.EncryptionKey())
	s.Require().NoError(dbErr)
	systemCtx := execution.NewSystemContext(s.T().Context())
	tenant, tenantErr := db.Client(systemCtx).Tenant.Create().Save(systemCtx)
	s.Require().NoError(tenantErr)
	return tenant.ID
}

type deletionTestEvent struct {
	TenantID int `json:"tenant_id"`
}

func (deletionTestEvent) MessageName() string { return "test.deletion.v1" }

// tenantDeletionFixture is a running queue whose handler reports the tenant of each deletionTestEvent it
// handles, with two tenants to publish for.
type tenantDeletionFixture struct {
	pool       *postgres.ConnectionPool
	db         *postgres.DatabaseClient
	queue      *MessageQueue
	received   chan int
	gone, kept int
}

func (s *MessageQueueSuite) newTenantDeletionFixture() *tenantDeletionFixture {
	pool := s.SetupTestPool()
	db, dbErr := postgres.NewPgxPoolDatabaseClient(pool, s.EncryptionKey())
	s.Require().NoError(dbErr)
	received := make(chan int, 2)
	handler := messages.NewEventHandler("test.deletion", func(_ context.Context, ev *deletionTestEvent) error {
		received <- ev.TenantID
		return nil
	})
	return &tenantDeletionFixture{
		pool:     pool,
		db:       db,
		queue:    s.runQueue(pool, handler),
		received: received,
		gone:     s.createTenant(pool),
		kept:     s.createTenant(pool),
	}
}

// requireOnlyKeptHandled requires the kept tenant's message to be handled, and no other.
func (s *MessageQueueSuite) requireOnlyKeptHandled(f *tenantDeletionFixture) {
	select {
	case got := <-f.received:
		s.Equal(f.kept, got, "only the kept tenant's message is handled")
	case <-time.After(10 * time.Second):
		s.FailNow("the kept tenant's message was not delivered")
	}
	s.Never(func() bool { return len(f.received) > 0 }, time.Second, 50*time.Millisecond)
}

func (s *MessageQueueSuite) TestDeleteTenantMessagesDeletesOnlyTheTenants() {
	f := s.newTenantDeletionFixture()

	_, forbiddenErr := f.queue.DeleteTenantMessages(execution.NewTenantContext(s.T().Context(), f.gone), f.gone)
	s.ErrorIs(forbiddenErr, errs.ErrForbidden)
	systemCtx := execution.NewSystemContext(s.T().Context())
	deleteErr := f.db.WithTx(systemCtx, func(txCtx context.Context, _ *ent.Client) error {
		for _, tenantID := range []int{f.gone, f.kept} {
			publishCtx := execution.NewTenantContext(txCtx, tenantID)
			if publishErr := f.queue.Publish(publishCtx, deletionTestEvent{TenantID: tenantID}); publishErr != nil {
				return publishErr
			}
		}
		deleted, deleteErr := f.queue.DeleteTenantMessages(txCtx, f.gone)
		s.Equal(1, deleted)
		return deleteErr
	})
	s.Require().NoError(deleteErr)

	s.requireOnlyKeptHandled(f)
}

func (s *MessageQueueSuite) TestMessageOfDeletedTenantIsDroppedWithoutHandling() {
	f := s.newTenantDeletionFixture()
	systemCtx := execution.NewSystemContext(s.T().Context())
	s.Require().NoError(f.db.Client(systemCtx).Tenant.DeleteOneID(f.gone).Exec(systemCtx))

	for _, tenantID := range []int{f.gone, f.kept} {
		publishCtx := execution.NewTenantContext(s.T().Context(), tenantID)
		s.Require().NoError(f.queue.Publish(publishCtx, deletionTestEvent{TenantID: tenantID}))
	}

	s.requireOnlyKeptHandled(f)
	var outbox int
	s.Require().NoError(f.pool.Pool.QueryRow(s.T().Context(), "SELECT count(*) FROM "+generateOutboxTableName("")).Scan(&outbox))
	s.Zero(outbox, "the dropped message is removed")
}

// runQueue runs an in-process message queue, with its outbox on the pool, until the test ends.
func (s *MessageQueueSuite) runQueue(pool *postgres.ConnectionPool, handlers ...messages.EventHandler) *MessageQueue {
	queue, queueErr := NewMessageQueue(s.Config().MessageQueue, NewGoChannelTransport(), pool.Pool)
	s.Require().NoError(queueErr)
	s.Require().NoError(queue.Register(messages.Definition{Handlers: handlers}))

	ctx, cancel := context.WithCancel(s.T().Context())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- queue.Run(ctx, ready)
	}()
	s.T().Cleanup(func() {
		cancel()
		s.NoError(<-done, "stop message queue")
		s.NoError(queue.Shutdown(context.WithoutCancel(s.T().Context())), "shut down message queue")
	})
	<-ready
	return queue
}
