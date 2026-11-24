package integrations

import (
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*ProviderHttpClient, error) {
		cfg := do.MustInvoke[rez.Config](i)
		return NewProviderHTTPClient(cfg.Integrations.AllowPrivateProviderUrls), nil
	}),

	do.Lazy(func(i do.Injector) (*Registry, error) {
		intgDefs := do.MustInvoke[[]rez.IntegrationDefinition](i)
		return NewRegistry(intgDefs...)
	}),
)
