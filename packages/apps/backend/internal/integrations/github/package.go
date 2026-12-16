package github

import (
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Integration, error) {
		return MakeIntegration(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[rez.ProviderEventPipelineService](i),
			do.MustInvoke[rez.IntegrationInstallationLookup](i),
			do.MustInvoke[rez.IntegrationInstallationRemover](i),
			do.MustInvoke[rez.JobService](i),
		)
	}),
)
