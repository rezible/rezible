package app

import (
	"context"
	"fmt"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/organization"
	apiv1 "github.com/rezible/rezible/internal/api/v1"
	demoprovider "github.com/rezible/rezible/internal/integrations/demo"
	"github.com/rezible/rezible/pkg/execution"
)

func SetupDemo(ctx context.Context) error {
	return runApplication(ctx, func(ctx context.Context, a *Application) error {
		return a.runLifecycleFunc(ctx, func(ctx context.Context) error {
			sess, seedErr := seedDevelopmentIdentity(ctx, a)
			if seedErr != nil {
				return fmt.Errorf("seed development identity: %w", seedErr)
			}
			if sess == nil {
				var sessErr error
				sess, sessErr = createDevelopmentSession(ctx, a)
				if sessErr != nil {
					return fmt.Errorf("seed development identity: %w", sessErr)
				}
			}
			return seedDemoData(execution.NewUserContext(ctx, sess), a)
		})
	})
}

func createDevelopmentSession(ctx context.Context, a *Application) (*ent.UserAuthSession, error) {
	svc := a.mustInvoke[rez.AuthSessionService]()
	sess, sessionErr := svc.CreateFromUserAuthResponse(execution.NewSystemContext(ctx), apiv1.DevelopmentAuthSession())
	if sessionErr != nil {
		return nil, fmt.Errorf("http development session: %w", sessionErr)
	}
	return sess, nil
}

// seedDevelopmentIdentity makes the development user an admin of an organization that has finished setup, when
// the auth skip mode is on. It returns the created session, or nil when dev skip mode is off.
func seedDevelopmentIdentity(ctx context.Context, a *Application) (*ent.UserAuthSession, error) {
	if !a.mustInvoke[rez.Config]().HttpServer.Auth.EnableDevSkipMode {
		return nil, nil
	}

	sess, sessErr := createDevelopmentSession(ctx, a)
	if sessErr != nil {
		return nil, fmt.Errorf("seed development identity: %w", sessErr)
	}
	tenantCtx := execution.NewTenantContext(ctx, sess.TenantID)

	orgs := a.mustInvoke[rez.OrganizationService]()
	org, orgErr := orgs.Get(tenantCtx, organization.ID(sess.OrganizationID))
	if orgErr != nil {
		return nil, fmt.Errorf("load development organization: %w", orgErr)
	}
	if org.Edges.Preferences == nil || org.Edges.Preferences.InitialSetupAt.IsZero() {
		_, setupErr := orgs.SetPreferences(tenantCtx, org.ID, func(m *ent.OrganizationPreferencesMutation) {
			m.SetInitialSetupAt(time.Now().UTC())
		})
		if setupErr != nil {
			return nil, fmt.Errorf("complete development organization setup: %w", setupErr)
		}
	}

	return sess, nil
}

// seedDemoData installs the demo integration for the user in ctx and seeds its demo data into the user's
// organization.
func seedDemoData(ctx context.Context, a *Application) error {
	return a.mustInvoke[*demoprovider.Seeder]().Seed(ctx)
}
