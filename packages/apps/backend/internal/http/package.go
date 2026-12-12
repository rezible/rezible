package http

import (
	rez "github.com/rezible/rezible"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (HealthCheckFunc, error) {
		return i.HealthCheckWithContext, nil
	}),

	do.Lazy(func(i do.Injector) (*Server, error) {
		return NewServer(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[UserAuthProvider](i),
			do.MustInvoke[oapiv1.API](i),
			do.MustInvoke[MCPHandler](i),
			do.MustInvoke[WebhookHandlers](i),
			do.MustInvoke[HealthCheckFunc](i),
			do.MustInvoke[ReadyCheckFunc](i),
		)
	}),
)
