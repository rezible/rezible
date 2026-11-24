package watermill_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/internal/postgres"
	"github.com/rezible/rezible/internal/postgres/migrations"
	pgwatermill "github.com/rezible/rezible/internal/postgres/watermill"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/test"
)

type MessageOutboxSuite struct {
	test.Suite
	pool   *postgres.ConnectionPool
	db     *postgres.DatabaseClient
	outbox *pgwatermill.MessageOutbox
}

func TestMessageOutboxSuite(t *testing.T) {
	suite.Run(t, &MessageOutboxSuite{Suite: test.NewSuite()})
}

func (s *MessageOutboxSuite) SetupTest() {
	s.pool = s.SetupTestPool()
	database, databaseErr := postgres.NewPgxPoolDatabaseClient(s.pool, s.EncryptionKey())
	s.Require().NoError(databaseErr)
	s.db = database
	s.outbox = pgwatermill.NewMessageOutbox(s.pool.Pool)
}

func (s *MessageOutboxSuite) createTenant() int {
	systemCtx := execution.NewSystemContext(s.T().Context())
	tenant, tenantErr := s.db.Client(systemCtx).Tenant.Create().Save(systemCtx)
	s.Require().NoError(tenantErr)
	return tenant.ID
}

// publish writes a message for the tenant to the outbox, in the transaction in ctx when there is one.
func (s *MessageOutboxSuite) publish(ctx context.Context, tenantID int) error {
	publisher, publisherErr := s.outbox.Publisher(watermill.NopLogger{})
	s.Require().NoError(publisherErr)
	msg := message.NewMessage(uuid.NewString(), []byte("{}"))
	msg.SetContext(execution.NewTenantContext(ctx, tenantID))
	return publisher.Publish("test", msg)
}

func (s *MessageOutboxSuite) storedMessages(tenantID int) int {
	var count int
	countMessages := "SELECT count(*) FROM " + migrations.OutboxTableName + " WHERE " + migrations.OutboxTenantColumn + " = $1"
	s.Require().NoError(s.pool.QueryRow(s.T().Context(), countMessages, tenantID).Scan(&count))
	return count
}

func (s *MessageOutboxSuite) TestDeletingTenantDeletesItsMessages() {
	gone, kept := s.createTenant(), s.createTenant()

	systemCtx := execution.NewSystemContext(s.T().Context())
	deleteErr := s.db.WithTx(systemCtx, func(txCtx context.Context, tx *ent.Client) error {
		for _, tenantID := range []int{gone, kept} {
			if publishErr := s.publish(txCtx, tenantID); publishErr != nil {
				return publishErr
			}
		}
		return tx.Tenant.DeleteOneID(gone).Exec(txCtx)
	})
	s.Require().NoError(deleteErr)

	s.Zero(s.storedMessages(gone), "the deleted tenant's message is deleted with it")
	s.Equal(1, s.storedMessages(kept), "the other tenant's message is kept")
}

func (s *MessageOutboxSuite) TestMessageOfDeletedTenantIsRefused() {
	gone := s.createTenant()
	systemCtx := execution.NewSystemContext(s.T().Context())
	s.Require().NoError(s.db.Client(systemCtx).Tenant.DeleteOneID(gone).Exec(systemCtx))

	publishErr := s.publish(s.T().Context(), gone)
	pgErr, isPgErr := errors.AsType[*pgconn.PgError](publishErr)
	s.Require().True(isPgErr, "the outbox refuses the message: %v", publishErr)
	s.Equal(migrations.OutboxTableName+"_tenants_tenant", pgErr.ConstraintName)
}
