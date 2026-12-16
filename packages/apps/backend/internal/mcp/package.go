package mcp

import (
	"github.com/samber/do/v2"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/frontend"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Server, error) {
		audience, audienceErr := do.MustInvoke[rez.Config](i).App.McpResourceUri()
		if audienceErr != nil {
			return nil, audienceErr
		}
		return NewServer(
			do.MustInvoke[rez.HttpRequestAuthenticator](i),
			do.MustInvoke[rez.OperationalLearningService](i),
			do.MustInvoke[rez.SituationBriefService](i),
			do.MustInvoke[rez.EntityHealthService](i),
			do.MustInvoke[rez.AgentAccessTokenService](i),
			do.MustInvoke[frontend.Links](i),
			audience,
		)
	}),
)
