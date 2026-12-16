package slackincidents

import (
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
		)
		return app.MakeIntegration(do.MustInvoke[*slackintegration.AppServiceDependencies](i))
	}),
)
