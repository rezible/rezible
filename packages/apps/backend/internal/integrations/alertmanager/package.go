package alertmanager

import (
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Integration, error) {
		return MakeIntegration(
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.ProviderEventPipelineService](i),
			do.MustInvoke[rez.IntegrationInstallationLookup](i),
			do.MustInvoke[rez.EnvironmentResolver](i),
		)
	}),
)
