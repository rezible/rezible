package slackincidents

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/samber/do/v2"

	rez "github.com/rezible/rezible"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/pkg/frontend"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Integration, error) {
		app := MakeApp(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[frontend.Links](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.OrganizationService](i),
			do.MustInvoke[rez.IncidentDetailsService](i),
			do.MustInvoke[rez.IncidentManagementService](i),
			lazyIncidentBriefs{injector: i},
		)
		return app.MakeIntegration(do.MustInvoke[*slackintegration.AppServiceDependencies](i))
	}),
)

// lazyIncidentBriefs resolves the brief service when a brief is first composed. The brief reads situation
// briefs, whose services depend on the integration registry this integration is part of, so resolving it while
// the registry is built would be circular.
type lazyIncidentBriefs struct {
	injector do.Injector
}

func (l lazyIncidentBriefs) GetIncidentBrief(ctx context.Context, incidentID uuid.UUID) (*rez.IncidentBrief, error) {
	briefs, invokeErr := do.Invoke[rez.IncidentBriefService](l.injector)
	if invokeErr != nil {
		return nil, fmt.Errorf("resolve incident brief service: %w", invokeErr)
	}
	return briefs.GetIncidentBrief(ctx, incidentID)
}
