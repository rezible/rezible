package app

import (
	"context"
	"errors"
	"fmt"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/internal/http/adminpanel"
	"github.com/rezible/rezible/pkg/execution"
)

var ErrTenantDeletionUnconfirmed = errors.New("tenant deletion requires confirmation with the organization's accounts id")

type TenantDeletionOutcome struct {
	Summary  *rez.TenantSummary
	Deletion *rez.TenantDeletion
}

func RunAdminPanel(ctx context.Context) error {
	return runApplication(ctx, func(ctx context.Context, a *Application) error {
		return a.With(func(cfg rez.Config) error {
			return adminpanel.Run(ctx, cfg.AdminPanel, a.mustInvoke[rez.Database]())
		})
	})
}

func DeleteTenant(ctx context.Context, tenantID int, confirm string) (*TenantDeletionOutcome, error) {
	var outcome *TenantDeletionOutcome
	runErr := runApplication(ctx, func(ctx context.Context, a *Application) error {
		// Registering the workers builds the job client that cancels the tenant's running jobs.
		if prepareErr := a.prepare(); prepareErr != nil {
			return prepareErr
		}
		var deleteErr error
		outcome, deleteErr = deleteTenant(ctx, a, tenantID, confirm)
		return deleteErr
	})
	return outcome, runErr
}

func deleteTenant(ctx context.Context, a *Application, tenantID int, confirm string) (*TenantDeletionOutcome, error) {
	ctx = execution.NewSystemContext(ctx)
	tenants := a.mustInvoke[rez.TenantService]()
	summary, describeErr := tenants.DescribeTenant(ctx, tenantID)
	if describeErr != nil {
		return nil, describeErr
	}
	outcome := &TenantDeletionOutcome{Summary: summary}
	if confirm == "" || confirm != summary.AuthProviderID {
		return outcome, ErrTenantDeletionUnconfirmed
	}
	deletion, deleteErr := tenants.DeleteTenant(ctx, tenantID)
	if deleteErr != nil {
		return outcome, fmt.Errorf("delete tenant %d: %w", tenantID, deleteErr)
	}
	outcome.Deletion = deletion
	return outcome, nil
}
