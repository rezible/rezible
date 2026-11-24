package river

import (
	"github.com/jackc/pgx/v5/pgxpool"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*JobService, error) {
		return NewJobService(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[*pgxpool.Pool](i),
			do.MustInvoke[rez.Database](i),
		)
	}),
	do.Bind[*JobService, rez.JobService](),
	do.Bind[*JobService, jobs.Registrar](),
)
