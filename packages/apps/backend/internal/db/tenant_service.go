package db

import (
	"context"
	"fmt"
	"log/slog"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/organization"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

// TenantService does the system's work on whole tenants.
type TenantService struct {
	db   rez.Database
	jobs rez.JobService
}

func NewTenantService(db rez.Database, jobs rez.JobService) *TenantService {
	return &TenantService{db: db, jobs: jobs}
}

func (s *TenantService) DescribeTenant(ctx context.Context, tenantID int) (*rez.TenantSummary, error) {
	if !execution.GetContext(ctx).IsSystem() {
		return nil, fmt.Errorf("%w: only the system can describe a tenant", errs.ErrForbidden)
	}
	client := s.db.Client(ctx)
	org, orgErr := client.Organization.Query().
		Where(organization.TenantID(tenantID)).
		Only(ctx)
	if orgErr != nil {
		return nil, fmt.Errorf("read organization of tenant %d: %w", tenantID, orgErr)
	}
	users, countErr := client.User.Query().
		Where(user.TenantID(tenantID)).
		Count(ctx)
	if countErr != nil {
		return nil, fmt.Errorf("count users of tenant %d: %w", tenantID, countErr)
	}
	return &rez.TenantSummary{
		TenantID:         tenantID,
		OrganizationName: org.Name,
		AuthProviderID:   org.AuthProviderID,
		UserCount:        users,
	}, nil
}

// DeleteTenant deletes the tenant's jobs, then the tenant, whose rows every tenant-scoped table and the message
// outbox delete by cascade. A job for the tenant committed afterwards is cancelled when it is due to run, and
// the outbox refuses a message for the deleted tenant.
func (s *TenantService) DeleteTenant(ctx context.Context, tenantID int) (*rez.TenantDeletion, error) {
	if !execution.GetContext(ctx).IsSystem() {
		return nil, fmt.Errorf("%w: only the system can delete a tenant", errs.ErrForbidden)
	}
	var deletion *rez.TenantDeletion
	var deleteErr error
	for attempt := 1; attempt <= tenantDeletionAttempts; attempt++ {
		deletion, deleteErr = s.deleteTenantInTx(ctx, tenantID)
		// The deletion locks rows in every tenant table and the job queue, so a concurrent write can deadlock
		// with it. Postgres then aborts one transaction; an aborted deletion changed nothing and runs again,
		// unless it joined the caller's transaction, which is aborted with it.
		if deleteErr == nil || !s.db.IsTransientError(deleteErr) || ent.TxFromContext(ctx) != nil {
			break
		}
		slog.WarnContext(ctx, "tenant deletion aborted by a concurrent write",
			"tenant_id", tenantID,
			"attempt", attempt,
			"error", deleteErr,
		)
	}
	if deleteErr != nil {
		return nil, deleteErr
	}
	slog.InfoContext(ctx, "deleted tenant",
		"tenant_id", tenantID,
		"cancelled_jobs", deletion.CancelledJobs,
		"deleted_jobs", deletion.DeletedJobs,
	)
	return deletion, nil
}

// tenantDeletionAttempts is how many times DeleteTenant runs a deletion that a concurrent write aborted.
const tenantDeletionAttempts = 3

func (s *TenantService) deleteTenantInTx(ctx context.Context, tenantID int) (*rez.TenantDeletion, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*rez.TenantDeletion, error) {
		cancelledJobs, deletedJobs, jobsErr := s.jobs.DeleteTenantJobs(ctx, tenantID)
		if jobsErr != nil {
			return nil, fmt.Errorf("delete jobs: %w", jobsErr)
		}
		if tenantErr := tx.Tenant.DeleteOneID(tenantID).Exec(ctx); tenantErr != nil {
			return nil, fmt.Errorf("delete tenant: %w", tenantErr)
		}
		return &rez.TenantDeletion{
			CancelledJobs: cancelledJobs,
			DeletedJobs:   deletedJobs,
		}, nil
	})
}
