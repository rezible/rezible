package grafana

import (
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Integration, error) {
		return MakeIntegration(
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[*integrations.ProviderHttpClient](i),
		)
	}),
)
