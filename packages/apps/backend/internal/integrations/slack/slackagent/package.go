package slackagent

import (
	rez "github.com/rezible/rezible"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Integration, error) {
		app := MakeApp(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.IntegrationInstallationLookup](i),
			do.MustInvoke[rez.UserService](i),
			do.MustInvoke[rez.AiAgentSessionService](i),
			do.MustInvoke[rez.EventsService](i),
			do.MustInvoke[rez.SituationService](i),
			do.MustInvoke[rez.KnowledgeGraphQueryService](i),
			do.MustInvoke[rezai.AiClassifyAgentThreadResponseWorkflow](i),
		)
		return app.MakeIntegration(do.MustInvoke[*slackintegration.AppServiceDependencies](i))
	}),
)
