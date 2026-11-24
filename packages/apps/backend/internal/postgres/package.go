package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

func Package(ctx context.Context) func(do.Injector) {
	return do.Package(
		do.Lazy(func(i do.Injector) (rez.PostgresConfig, error) {
			return do.MustInvoke[rez.Config](i).Postgres, nil
		}),

		do.Lazy(func(i do.Injector) (*ConnectionPool, error) {
			return MakePgxPool(ctx, do.MustInvoke[rez.PostgresConfig](i), false)
		}),

		do.Lazy(func(i do.Injector) (*pgxpool.Pool, error) {
			return do.MustInvoke[*ConnectionPool](i).Pool, nil
		}),

		do.Lazy(func(i do.Injector) (*DatabaseClient, error) {
			key, keyErr := do.MustInvoke[rez.PostgresConfig](i).FieldEncryptionKey()
			if keyErr != nil {
				return nil, keyErr
			}
			client, clientErr := NewPgxPoolDatabaseClient(
				do.MustInvoke[*ConnectionPool](i),
				key,
			)
			if clientErr != nil {
				return nil, clientErr
			}
			if checkErr := client.RequireUpToDateMigrations(ctx); checkErr != nil {
				return nil, checkErr
			}
			return client, nil
		}),
		do.Bind[*DatabaseClient, rez.Database](),
	)
}
