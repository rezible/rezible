package main

import (
	"context"
	"fmt"
	"io"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent/organization"
	"github.com/rezible/rezible/pkg/execution"
)

// deleteTenant deletes the tenant when confirm is its organization's accounts id. Otherwise it describes the
// organization, deletes nothing and fails.
func deleteTenant(ctx context.Context, app *Application, w io.Writer, tenantID int, confirm string) error {
	ctx = execution.NewSystemContext(ctx)
	tenantCtx := execution.NewTenantContext(ctx, tenantID)
	orgs := app.mustInvoke[rez.OrganizationService]()
	org, orgErr := orgs.Get(tenantCtx, organization.TenantID(tenantID))
	if orgErr != nil {
		return fmt.Errorf("read organization of tenant %d: %w", tenantID, orgErr)
	}
	users, countErr := app.mustInvoke[rez.Database]().Client(tenantCtx).User.Query().Count(tenantCtx)
	if countErr != nil {
		return fmt.Errorf("count users: %w", countErr)
	}
	if confirm == "" || confirm != org.AuthProviderID {
		if _, printErr := fmt.Fprintf(w, "Tenant %d: organization %q, accounts id %s, %d users.\n",
			tenantID, org.Name, org.AuthProviderID, users); printErr != nil {
			return printErr
		}
		return fmt.Errorf("nothing deleted: --confirm must be the organization's accounts id")
	}

	deletion, deleteErr := app.mustInvoke[rez.TenantService]().DeleteTenant(ctx, tenantID)
	if deleteErr != nil {
		return fmt.Errorf("delete tenant %d: %w", tenantID, deleteErr)
	}
	_, printErr := fmt.Fprintf(w, "Deleted tenant %d: organization %q, accounts id %s, %d users and all its data; "+
		"%d jobs deleted and %d running jobs cancelled; %d outbox messages deleted.\n",
		tenantID, org.Name, org.AuthProviderID, users,
		deletion.DeletedJobs, deletion.CancelledJobs, deletion.DeletedMessages)
	return printErr
}
