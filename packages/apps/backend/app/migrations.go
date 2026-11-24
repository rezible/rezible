package app

import (
	"context"
	"errors"
	"fmt"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/internal/postgres"
	"github.com/rezible/rezible/internal/postgres/migrations"
	"github.com/rezible/rezible/internal/postgres/pgtestdb"
)

type MigrationStatusResult struct {
	Applied []string
	Pending []string
}

func ApplyMigrations(ctx context.Context) error {
	return runApplication(ctx, func(ctx context.Context, a *Application) error {
		return a.With(func(cfg rez.PostgresConfig) error {
			return postgres.ApplyMigrations(ctx, cfg)
		})
	})
}

// CreateMigration plans the next migration against a scratch database replayed from the migration directory,
// so the workspace's own database, with whatever drift it has, never shapes the generated SQL.
func CreateMigration(ctx context.Context, name string) ([]string, error) {
	if nameErr := postgres.ValidateMigrationName(name); nameErr != nil {
		return nil, nameErr
	}
	ctx = cliContext(ctx)
	cfg, cfgErr := loadConfig(ctx)
	if cfgErr != nil {
		return nil, cfgErr
	}
	scratch, scratchErr := pgtestdb.New(cfg.Postgres)
	if scratchErr != nil {
		return nil, fmt.Errorf("create scratch database: %w", scratchErr)
	}
	files, planErr := postgres.PlanMigration(ctx, scratch.Config(), name)
	return files, errors.Join(planErr, scratch.Shutdown())
}

// RegenerateInitMigration plans 0001_init.sql against a scratch database whose application schema has been
// emptied, so the plan creates every table.
func RegenerateInitMigration(ctx context.Context) error {
	ctx = cliContext(ctx)
	cfg, cfgErr := loadConfig(ctx)
	if cfgErr != nil {
		return cfgErr
	}
	scratch, scratchErr := pgtestdb.New(cfg.Postgres)
	if scratchErr != nil {
		return fmt.Errorf("create scratch database: %w", scratchErr)
	}
	regenerateErr := postgres.RegenerateInitMigration(ctx, scratch.Config())
	return errors.Join(regenerateErr, scratch.Shutdown())
}

func MigrationStatus(ctx context.Context) (*MigrationStatusResult, error) {
	ctx = cliContext(ctx)
	cfg, cfgErr := loadConfig(ctx)
	if cfgErr != nil {
		return nil, cfgErr
	}
	applied, pending, statusErr := postgres.MigrationStatus(ctx, cfg.Postgres)
	if statusErr != nil {
		return nil, statusErr
	}
	return &MigrationStatusResult{Applied: applied, Pending: pending}, nil
}

func UpdateMigrationsChecksum() error {
	return migrations.UpdateChecksum()
}
