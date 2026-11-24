package watermill

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	wsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/internal/postgres/migrations"
	"github.com/rezible/rezible/pkg/execution"
)

// The table is unqualified, so the connection's search path resolves its schema, as for the ent tables.
func outboxTableName(string) string {
	return fmt.Sprintf("\"%s\"", migrations.OutboxTableName)
}

var (
	outboxSchemaAdapter = outboxSchema{wsql.PostgreSQLQueueSchema{
		GenerateMessagesTableName: outboxTableName,
		SubscribeBatchSize:        1,
	}}
	outboxOffsetsAdapter = wsql.PostgreSQLQueueOffsetsAdapter{
		DeleteOnAck:               true,
		GenerateMessagesTableName: outboxTableName,
	}
)

// MessageOutbox is the table where published messages wait, written in the publisher's transaction, until they
// are forwarded.
type MessageOutbox struct {
	pool *pgxpool.Pool
	db   wsql.Beginner
}

func NewMessageOutbox(pool *pgxpool.Pool) *MessageOutbox {
	return &MessageOutbox{pool: pool, db: wsql.BeginnerFromPgx(pool)}
}

// Subscriber reads the outbox's messages, deleting each once it is acked.
func (o *MessageOutbox) Subscriber(logger watermill.LoggerAdapter) (message.Subscriber, error) {
	cfg := wsql.SubscriberConfig{
		ConsumerGroup:    "",
		AckDeadline:      new(30 * time.Second),
		PollInterval:     100 * time.Millisecond,
		ResendInterval:   time.Second,
		RetryInterval:    time.Second,
		InitializeSchema: false,
		SchemaAdapter:    outboxSchemaAdapter,
		OffsetsAdapter:   outboxOffsetsAdapter,
	}
	return wsql.NewSubscriber(o.db, cfg, logger)
}

// Publisher writes messages to the outbox, in the ent transaction in the context when there is one.
func (o *MessageOutbox) Publisher(logger watermill.LoggerAdapter) (message.Publisher, error) {
	cfg := wsql.PublisherConfig{
		SchemaAdapter:        outboxSchemaAdapter,
		AutoInitializeSchema: false,
	}
	return wsql.NewPublisher(&outboxPublishExecutor{executor: o.db}, cfg, logger)
}

// CountMessages counts the messages written to the outbox and not yet handled.
func (o *MessageOutbox) CountMessages(ctx context.Context) (int64, error) {
	var count int64
	if queryErr := o.pool.QueryRow(ctx, "SELECT count(*) FROM "+outboxTableName("")).Scan(&count); queryErr != nil {
		return 0, fmt.Errorf("count message outbox: %w", queryErr)
	}
	return count, nil
}

// outboxSchema is Watermill's PostgreSQL queue schema, with each message's tenant written to the tenant column.
// The forwarder wraps each message in a new one, which keeps the original's context but not its metadata, so
// the tenant is read from the context. The publisher writes a batch in the transaction of its first message's
// context, so a batch would write every message in one message's transaction: the outbox takes one message
// at a time, as the event bus publishes them.
type outboxSchema struct {
	wsql.PostgreSQLQueueSchema
}

func (s outboxSchema) InsertQuery(params wsql.InsertQueryParams) (wsql.Query, error) {
	if len(params.Msgs) != 1 {
		return wsql.Query{}, fmt.Errorf("the outbox publishes one message at a time, not %d", len(params.Msgs))
	}
	msg := params.Msgs[0]
	metadata, marshalErr := json.Marshal(msg.Metadata)
	if marshalErr != nil {
		return wsql.Query{}, fmt.Errorf("marshal metadata of message %s: %w", msg.UUID, marshalErr)
	}
	var tenantID *int
	if id, hasTenant := execution.GetContext(msg.Context()).TenantID(); hasTenant {
		tenantID = &id
	}
	insert := fmt.Sprintf("INSERT INTO %s (uuid, payload, metadata, %s) VALUES ($1, $2, $3, $4)",
		s.MessagesTable(params.Topic), migrations.OutboxTenantColumn)
	args := []any{msg.UUID, []byte(msg.Payload), metadata, tenantID}
	return wsql.Query{Query: insert, Args: args}, nil
}

// outboxPublishExecutor writes through the ent transaction in the context when there is one, so the message is
// committed or rolled back with it.
type outboxPublishExecutor struct {
	executor wsql.ContextExecutor
}

func (e *outboxPublishExecutor) getExecutor(ctx context.Context) (wsql.ContextExecutor, error) {
	if tx := ent.TxFromContext(ctx); tx != nil {
		pgxTx, txErr := ent.ExtractPgxTx(tx)
		if txErr != nil {
			return nil, fmt.Errorf("extract transaction: %w", txErr)
		}
		return wsql.TxFromPgx(pgxTx), nil
	}
	return e.executor, nil
}

func (e *outboxPublishExecutor) ExecContext(ctx context.Context, query string, args ...any) (wsql.Result, error) {
	exec, execErr := e.getExecutor(ctx)
	if execErr != nil {
		return nil, execErr
	}
	return exec.ExecContext(ctx, query, args...)
}

func (e *outboxPublishExecutor) QueryContext(ctx context.Context, query string, args ...any) (wsql.Rows, error) {
	exec, execErr := e.getExecutor(ctx)
	if execErr != nil {
		return nil, execErr
	}
	return exec.QueryContext(ctx, query, args...)
}
