package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/internal/postgres/migrations"
)

var migrationName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func withSQLDatabase(ctx context.Context, cfg rez.PostgresConfig, admin bool, fn func(*sql.DB) error) error {
	pool, poolErr := MakePgxPool(ctx, cfg, admin)
	if poolErr != nil {
		return fmt.Errorf("pgx pool: %w", poolErr)
	}
	db := stdlib.OpenDBFromPool(pool.Pool)
	runErr := fn(db)
	return errors.Join(runErr, db.Close(), pool.Shutdown())
}

func ValidateMigrationName(name string) error {
	if !migrationName.MatchString(name) {
		return fmt.Errorf("invalid migration name %q: use lowercase snake_case", name)
	}
	return nil
}

func ApplyMigrations(ctx context.Context, cfg rez.PostgresConfig) error {
	return withSQLDatabase(ctx, cfg, true, func(db *sql.DB) error {
		return migrations.Apply(ctx, db)
	})
}

func MigrationStatus(ctx context.Context, cfg rez.PostgresConfig) (applied, pending []string, statusErr error) {
	runErr := withSQLDatabase(ctx, cfg, true, func(db *sql.DB) error {
		var queryErr error
		applied, pending, queryErr = migrations.Status(ctx, db)
		return queryErr
	})
	return applied, pending, runErr
}

func PlanMigration(ctx context.Context, cfg rez.PostgresConfig, name string) ([]string, error) {
	if nameErr := ValidateMigrationName(name); nameErr != nil {
		return nil, nameErr
	}
	dirPath, dirErr := migrations.LocalDir()
	if dirErr != nil {
		return nil, dirErr
	}
	var files []string
	planErr := withSQLDatabase(ctx, cfg, false, func(db *sql.DB) error {
		var genErr error
		files, genErr = migrations.Plan(ctx, db, dirPath, name)
		return genErr
	})
	return files, planErr
}

func RegenerateInitMigration(ctx context.Context, cfg rez.PostgresConfig) error {
	return withSQLDatabase(ctx, cfg, true, func(db *sql.DB) error {
		schemaName := pgx.Identifier{migrations.SchemaName}.Sanitize()
		if _, emptyErr := db.ExecContext(ctx, fmt.Sprintf("DROP SCHEMA %[1]s CASCADE; CREATE SCHEMA %[1]s", schemaName)); emptyErr != nil {
			return fmt.Errorf("empty scratch schema: %w", emptyErr)
		}
		return migrations.RegenerateInit(ctx, db)
	})
}
