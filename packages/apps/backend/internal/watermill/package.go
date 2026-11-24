package watermill

import (
	"github.com/jackc/pgx/v5/pgxpool"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/messages"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (rez.MessageQueueConfig, error) {
		return do.MustInvoke[rez.Config](i).MessageQueue, nil
	}),

	do.Lazy(func(i do.Injector) (*GoChannelTransport, error) {
		return NewGoChannelTransport(), nil
	}),
	do.Bind[*GoChannelTransport, messages.Transport](),

	do.Lazy(func(i do.Injector) (*MessageQueue, error) {
		return NewMessageQueue(
			do.MustInvoke[rez.MessageQueueConfig](i),
			do.MustInvoke[messages.Transport](i),
			do.MustInvoke[*pgxpool.Pool](i),
		)
	}),
	do.Bind[*MessageQueue, rez.MessageQueue](),
	do.Bind[*MessageQueue, messages.Registrar](),
)
