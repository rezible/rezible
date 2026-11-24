package oidc

import (
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*UserAuthProvider, error) {
		return NewUserAuthProvider(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[rez.AuthSessionService](i),
			do.MustInvoke[rez.AppAuthSessionCookie](i),
		)
	}),
)
