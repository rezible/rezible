package eventprojection

import (
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*ProjectionService, error) {
		return NewProjectionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.KnowledgeGraphIngestionService](i),
			do.MustInvoke[rez.KnowledgeGraphQueryService](i),
			do.MustInvoke[rez.UserService](i),
			do.MustInvoke[rez.IncidentDetailsService](i),
			do.MustInvoke[rez.AlertService](i),
			do.MustInvoke[rez.ChangePointService](i),
			do.MustInvoke[rez.ChangeProposalService](i),
		)
	}),
	do.Bind[*ProjectionService, rez.EventProjectionService](),
)
