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
	msgs rez.MessageQueue
}

func NewTenantService(db rez.Database, jobs rez.JobService, msgs rez.MessageQueue) *TenantService {
	return &TenantService{db: db, jobs: jobs, msgs: msgs}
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

// DeleteTenant deletes the tenant's jobs and outbox messages, then the tenant, whose rows every tenant-scoped
// table deletes by cascade. Work for the tenant committed afterwards is dropped by the job and message workers.
func (s *TenantService) DeleteTenant(ctx context.Context, tenantID int) (*rez.TenantDeletion, error) {
	if !execution.GetContext(ctx).IsSystem() {
		return nil, fmt.Errorf("%w: only the system can delete a tenant", errs.ErrForbidden)
	}
	deletion, deleteErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*rez.TenantDeletion, error) {
		cancelledJobs, deletedJobs, jobsErr := s.jobs.DeleteTenantJobs(ctx, tenantID)
		if jobsErr != nil {
			return nil, fmt.Errorf("delete jobs: %w", jobsErr)
		}
		deletedMessages, messagesErr := s.msgs.DeleteTenantMessages(ctx, tenantID)
		if messagesErr != nil {
			return nil, fmt.Errorf("delete messages: %w", messagesErr)
		}
		if tenantErr := tx.Tenant.DeleteOneID(tenantID).Exec(ctx); tenantErr != nil {
			return nil, fmt.Errorf("delete tenant: %w", tenantErr)
		}
		return &rez.TenantDeletion{
			CancelledJobs:   cancelledJobs,
			DeletedJobs:     deletedJobs,
			DeletedMessages: deletedMessages,
		}, nil
	})
	if deleteErr != nil {
		return nil, deleteErr
	}
	slog.InfoContext(ctx, "deleted tenant",
		"tenant_id", tenantID,
		"cancelled_jobs", deletion.CancelledJobs,
		"deleted_jobs", deletion.DeletedJobs,
		"deleted_messages", deletion.DeletedMessages,
	)
	return deletion, nil
}
