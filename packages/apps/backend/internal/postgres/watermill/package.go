package watermill

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/samber/do/v2"

	"github.com/rezible/rezible/pkg/messages"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*MessageOutbox, error) {
		return NewMessageOutbox(do.MustInvoke[*pgxpool.Pool](i)), nil
	}),
	do.Bind[*MessageOutbox, messages.Outbox](),
)
