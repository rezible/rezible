package river

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	rez "github.com/rezible/rezible"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/rivercontrib/otelriver"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
)

const SchemaName = "river"

type riverClient = river.Client[pgx.Tx]

type JobService struct {
	pool   *pgxpool.Pool
	config *river.Config
	client *riverClient
}

func NewJobService(cfg rez.Config, pool *pgxpool.Pool, db rez.Database) (*JobService, error) {
	s := &JobService{
		pool: pool,
	}

	telemetryMiddleware := otelriver.NewMiddleware(&otelriver.MiddlewareConfig{
		DurationUnit:                "s",
		EnableSemanticMetrics:       true,
		EnableTracePropagation:      true,
		EnableWorkSpanJobKindSuffix: true,
	})

	s.config = &river.Config{
		Schema:          SchemaName,
		Logger:          slog.New(riverLogHandler{Handler: slog.Default().With("component", "river").Handler()}),
		ErrorHandler:    jobErrorHandler{},
		MaxAttempts:     3,
		SoftStopTimeout: 5 * time.Second,
		// Finished jobs hold raw provider payloads in their arguments, so their retention is stated here rather
		// than left to River's defaults.
		CompletedJobRetentionPeriod: 24 * time.Hour,
		CancelledJobRetentionPeriod: 24 * time.Hour,
		DiscardedJobRetentionPeriod: 7 * 24 * time.Hour,
		FetchPollInterval:           cfg.Jobs.FetchPollInterval,
		FetchCooldown:               cfg.Jobs.FetchCooldown,
		// The telemetry middleware starts each job's work span in a new trace, linked to the span that
		// inserted the job. The execution context is restored inside it, so the span carries the job's identity.
		Middleware: []rivertype.Middleware{
			telemetryMiddleware,
			&accessContextMiddleware{db: db},
		},
		Queues: map[string]river.QueueConfig{
			river.QueueDefault:   {MaxWorkers: 20},
			jobs.AgentTurnsQueue: {MaxWorkers: cfg.AI.Agents.MaxWorkers},
			jobs.SituationsQueue: {MaxWorkers: 4},
		},
	}
	return s, nil
}

func (s *JobService) Register(def jobs.Definition) error {
	if s.client != nil {
		return fmt.Errorf("job service is already initialized")
	}

	workers := river.NewWorkers()
	kinds := make([]string, 0, len(def.Workers))
	for _, d := range def.Workers {
		if addErr := d.Register(workers); addErr != nil {
			return fmt.Errorf("register worker %q: %w", d.Kind(), addErr)
		}
		kinds = append(kinds, d.Kind())
	}
	sort.Strings(kinds)

	s.config.Workers = workers
	s.config.PeriodicJobs = def.PeriodicJobs

	client, clientErr := river.NewClient(riverpgxv5.New(s.pool), s.config)
	if clientErr != nil {
		return fmt.Errorf("create river client: %w", clientErr)
	}
	s.client = client
	slog.Info("initialized job service", "kinds", kinds)
	return nil
}

var ErrNotInitialized = fmt.Errorf("job service is not initialized")

func (s *JobService) getClient() (*riverClient, error) {
	if s.client == nil {
		return nil, ErrNotInitialized
	}
	return s.client, nil
}

func (s *JobService) Run(ctx context.Context, ready chan<- struct{}) error {
	client, clientErr := s.getClient()
	if clientErr != nil {
		return clientErr
	}
	clientCtx := execution.NewRootContext(ctx, execution.KindSystem, execution.SourceJob)
	if startErr := client.Start(clientCtx); startErr != nil {
		return fmt.Errorf("start river client: %w", startErr)
	}
	close(ready)
	<-client.Stopped()
	return nil
}

// StopTimeout is how long running jobs have to finish once shutdown starts. Jobs still running then are
// cancelled.
func (s *JobService) StopTimeout() time.Duration {
	return 20 * time.Second
}

func (s *JobService) Shutdown(ctx context.Context) error {
	if client, _ := s.getClient(); client != nil {
		return s.client.Stop(ctx)
	}
	return nil
}

func (s *JobService) extractContextPgxTx(ctx context.Context) (bool, pgx.Tx, error) {
	if tx := ent.TxFromContext(ctx); tx != nil {
		pgxTx, pgErr := ent.ExtractPgxTx(tx)
		return true, pgxTx, pgErr
	}
	return false, nil, nil
}

func (s *JobService) Insert(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	if prepareErr := jobs.SetContextualArgs(ctx, args); prepareErr != nil {
		return nil, fmt.Errorf("prepare job %q: %w", args.Kind(), prepareErr)
	}
	client, clientErr := s.getClient()
	if clientErr != nil {
		return nil, clientErr
	}
	if isTx, pgxTx, txErr := s.extractContextPgxTx(ctx); isTx {
		if txErr != nil {
			return nil, fmt.Errorf("extract pgx tx: %w", txErr)
		}
		return client.InsertTx(ctx, pgxTx, args, opts)
	}
	return client.Insert(ctx, args, opts)
}

func (s *JobService) InsertMany(ctx context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
	for i, param := range params {
		if prepareErr := jobs.SetContextualArgs(ctx, param.Args); prepareErr != nil {
			return nil, fmt.Errorf("prepare job %q at batch index %d: %w", param.Args.Kind(), i, prepareErr)
		}
	}
	client, clientErr := s.getClient()
	if clientErr != nil {
		return nil, clientErr
	}
	if isTx, pgxTx, txErr := s.extractContextPgxTx(ctx); isTx {
		if txErr != nil {
			return nil, fmt.Errorf("extract pgx tx: %w", txErr)
		}
		return client.InsertManyTx(ctx, pgxTx, params)
	}
	return client.InsertMany(ctx, params)
}

func (s *JobService) Cancel(ctx context.Context, jobID int64) error {
	client, clientErr := s.getClient()
	if clientErr != nil {
		return clientErr
	}
	if isTx, pgxTx, txErr := s.extractContextPgxTx(ctx); isTx {
		if txErr != nil {
			return fmt.Errorf("extract pgx tx: %w", txErr)
		}
		if _, cancelErr := client.JobCancelTx(ctx, pgxTx, jobID); cancelErr != nil {
			return fmt.Errorf("cancel job: %w", cancelErr)
		}
		return nil
	}
	if _, cancelErr := client.JobCancel(ctx, jobID); cancelErr != nil {
		return fmt.Errorf("cancel job: %w", cancelErr)
	}
	return nil
}

// deleteJobsChunkSize is how many jobs DeleteTenantJobs deletes in one statement.
const deleteJobsChunkSize = 1000

// lockTenantJobs locks the tenant's jobs and reads their states. Raw SQL: River's job list can't lock rows, and
// its bulk delete skips rows that are locked, such as a job River is claiming. The lock holds each job in the
// state read: River can't claim a locked job, and a worker can't record a locked job's outcome, until the
// transaction ends. The jobs are locked in the order River's scheduler locks due jobs (priority, scheduled_at,
// id), so the two can't deadlock on a pair of jobs.
const lockTenantJobs = "SELECT id, state FROM " + SchemaName + ".river_job WHERE metadata @> $1::jsonb " +
	"ORDER BY priority, scheduled_at, id FOR UPDATE"

// DeleteTenantJobs deletes the tenant's jobs in every state except running, and asks its running jobs to cancel.
// A running job's record ends as cancelled once its worker stops, unless the worker finishes first. It runs in
// the transaction in ctx, which must be the system's.
func (s *JobService) DeleteTenantJobs(ctx context.Context, tenantID int) (cancelled int, deleted int, deleteErr error) {
	if !execution.GetContext(ctx).IsSystem() {
		return 0, 0, fmt.Errorf("%w: only the system can delete a tenant's jobs", errs.ErrForbidden)
	}
	isTx, pgxTx, txErr := s.extractContextPgxTx(ctx)
	if !isTx {
		return 0, 0, fmt.Errorf("deleting a tenant's jobs needs a transaction")
	}
	if txErr != nil {
		return 0, 0, fmt.Errorf("extract pgx tx: %w", txErr)
	}
	client, clientErr := s.getClient()
	if clientErr != nil {
		return 0, 0, clientErr
	}
	rows, queryErr := pgxTx.Query(ctx, lockTenantJobs, execution.TenantMetadataFilter(tenantID))
	if queryErr != nil {
		return 0, 0, fmt.Errorf("lock jobs: %w", queryErr)
	}
	type lockedJob struct {
		ID    int64
		State rivertype.JobState
	}
	locked, collectErr := pgx.CollectRows(rows, pgx.RowToStructByPos[lockedJob])
	if collectErr != nil {
		return 0, 0, fmt.Errorf("lock jobs: %w", collectErr)
	}
	var runningIDs, otherIDs []int64
	for _, job := range locked {
		if job.State == rivertype.JobStateRunning {
			runningIDs = append(runningIDs, job.ID)
		} else {
			otherIDs = append(otherIDs, job.ID)
		}
	}
	for chunk := range slices.Chunk(otherIDs, deleteJobsChunkSize) {
		deleteJobs := river.NewJobDeleteManyParams().
			IDs(chunk...).
			First(len(chunk))
		deletedJobs, deleteManyErr := client.JobDeleteManyTx(ctx, pgxTx, deleteJobs)
		if deleteManyErr != nil {
			return 0, 0, fmt.Errorf("delete jobs: %w", deleteManyErr)
		}
		deleted += len(deletedJobs.Jobs)
	}
	for _, jobID := range runningIDs {
		if _, cancelErr := client.JobCancelTx(ctx, pgxTx, jobID); cancelErr != nil {
			return 0, 0, fmt.Errorf("cancel job: %w", cancelErr)
		}
	}
	return len(runningIDs), deleted, nil
}
