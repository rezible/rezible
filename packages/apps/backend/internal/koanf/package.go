package koanf

import (
	"context"

	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

func Package(ctx context.Context) func(do.Injector) {
	return do.Package(
		do.Lazy(func(i do.Injector) (rez.Config, error) {
			return LoadConfig(ctx, Options{
				LoadEnvironment: true,
			})
		}),
	)
}
