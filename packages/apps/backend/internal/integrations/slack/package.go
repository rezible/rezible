package slackintegration

import (
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*AppServiceDependencies, error) {
		return &AppServiceDependencies{
			MessageQueue:                 do.MustInvoke[rez.MessageQueue](i),
			Installations:                do.MustInvoke[rez.IntegrationInstallationLookup](i),
			UserService:                  do.MustInvoke[rez.UserService](i),
			ProviderEventPipelineService: do.MustInvoke[rez.ProviderEventPipelineService](i),
		}, nil
	}),
)
