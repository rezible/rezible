package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/internal/http"
	"github.com/rezible/rezible/internal/http/adminpanel"
	"github.com/rezible/rezible/internal/postgres/migrations"
	"github.com/rezible/rezible/pkg/execution"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/urfave/cli/v3"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if runErr := makeApplicationCli().Run(ctx, os.Args); runErr != nil {
		log.Fatalf("run: %v", runErr)
	}
}

// runApplication builds the application with the profiles, runs fn with it, and shuts it down.
// Each command builds its own, so a command's profiles apply before anything is resolved.
func runApplication(ctx context.Context, fn func(context.Context, *Application) error, profiles ...Package) error {
	app := NewApplication(profiles...)
	appCtx, initErr := app.Init(ctx, true)
	if initErr != nil {
		return fmt.Errorf("init application: %w", initErr)
	}
	runErr := fn(appCtx, app)
	return errors.Join(runErr, app.Shutdown(appCtx))
}

func makeApplicationCli() *cli.Command {
	return &cli.Command{
		Name:  "rezible",
		Usage: "backend server control",
		Commands: []*cli.Command{
			serveCommand,
			printConfigCommand,
			printSpecCommand,
			setupDemoCommand,
			migrationsCommands,
			adminCommands,
			aiCommands,
		},
	}
}

var (
	serveCommand = &cli.Command{
		Name:  "serve",
		Usage: "Run rezible server",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runApplication(ctx, func(ctx context.Context, app *Application) error {
				if prepareErr := app.prepare(); prepareErr != nil {
					return prepareErr
				}
				if app.mustInvoke[rez.Config]().HttpServer.Auth.EnableDevSkipMode {
					slog.WarnContext(ctx, "Auth dev skip mode is on: every API request runs as the development admin")
				}
				if seedErr := seedDevelopmentIdentity(ctx, app); seedErr != nil {
					return fmt.Errorf("seed development identity: %w", seedErr)
				}
				return app.With(func(server *http.Server) error {
					return app.RunLifecycle(ctx, server)
				})
			})
		},
	}

	printConfigCommand = &cli.Command{
		Name:  "print-config",
		Usage: "print loaded configuration",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runApplication(ctx, func(ctx context.Context, app *Application) error {
				return app.With(func(cfg rez.Config) error {
					_, printErr := fmt.Fprintln(cmd.Writer, cfg.Format())
					return printErr
				})
			})
		},
	}

	printSpecCommand = &cli.Command{
		Name:  "spec",
		Usage: "Print the OpenAPI spec",
		Flags: []cli.Flag{&cli.BoolFlag{Name: "json"}},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			specFmt := oapiv1.SpecFormatYAML
			if cmd.Bool("json") {
				specFmt = oapiv1.SpecFormatJSON
			}
			spec, marshalErr := oapiv1.GetEncodedSpec(specFmt)
			if marshalErr != nil {
				return fmt.Errorf("encoded spec: %w", marshalErr)
			}
			if _, writeErr := cmd.Writer.Write(spec); writeErr != nil {
				return fmt.Errorf("writing spec: %w", writeErr)
			}
			return nil
		},
	}
)

var setupDemoCommand = &cli.Command{
	Name:  "setup-demo",
	Usage: "Create a local incident workspace for the development user",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		return runApplication(ctx, func(ctx context.Context, app *Application) error {
			return app.runLifecycleFunc(ctx, func(ctx context.Context) error {
				if seedErr := seedDevelopmentIdentity(ctx, app); seedErr != nil {
					return fmt.Errorf("seed development identity: %w", seedErr)
				}
				sess, sessErr := createDevelopmentSession(ctx, app)
				if sessErr != nil {
					return fmt.Errorf("seed development identity: %w", sessErr)
				}
				return seedDemoData(execution.NewUserContext(ctx, sess), app)
			})
		})
	},
}

var adminCommands = &cli.Command{
	Name:  "admin",
	Usage: "operator commands, run from the deploy environment",
	Commands: []*cli.Command{
		{
			Name:  "panel",
			Usage: "Run the admin panel on its private listener",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return runApplication(ctx, func(ctx context.Context, app *Application) error {
					return app.With(func(cfg rez.Config) error {
						return adminpanel.Run(ctx, cfg.AdminPanel, app.mustInvoke[rez.Database]())
					})
				})
			},
		},
		{
			Name:  "tenants",
			Usage: "tenant control",
			Commands: []*cli.Command{
				{
					Name:  "delete",
					Usage: "Delete a tenant and all its data, jobs and messages",
					Arguments: []cli.Argument{&cli.IntArg{
						Name:      "tenant-id",
						UsageText: "the tenant to delete",
					}},
					Flags: []cli.Flag{&cli.StringFlag{
						Name:  "confirm",
						Usage: "the organization's accounts id; without it, the tenant is described and nothing is deleted",
					}},
					Action: func(ctx context.Context, cmd *cli.Command) error {
						return runApplication(ctx, func(ctx context.Context, app *Application) error {
							// Registering the workers builds the job client that cancels the tenant's running jobs.
							if prepareErr := app.prepare(); prepareErr != nil {
								return prepareErr
							}
							return deleteTenant(ctx, app, cmd.Writer, cmd.IntArg("tenant-id"), cmd.String("confirm"))
						})
					},
				},
			},
		},
	},
}

var migrationsCommands = &cli.Command{
	Name:  "migrations",
	Usage: "database migrations control",
	Commands: []*cli.Command{
		{
			Name:  "apply",
			Usage: "Apply pending database migrations",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.Args().Len() != 0 {
					return fmt.Errorf("migrations apply takes no arguments")
				}
				return withMigrationDatabase(ctx, migrations.Apply)
			},
		},
		{
			Name:  "create",
			Usage: "Create a new database migration",
			Arguments: []cli.Argument{&cli.StringArg{
				Name:      "name",
				UsageText: "name of the migration",
				Config:    cli.StringConfig{TrimSpace: true},
			}},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				name := cmd.StringArg("name")
				if !migrationName.MatchString(name) {
					return fmt.Errorf("invalid migration name %q: use lowercase snake_case", name)
				}
				return runApplication(ctx, func(ctx context.Context, app *Application) error {
					return app.With(func(cfg rez.PostgresConfig) error {
						return createMigration(ctx, cfg, name, cmd.Writer)
					})
				})
			},
		},
		{
			Name:  "regenerate-init",
			Usage: "Replace every migration with a single 0001_init.sql planned from the schema",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return runApplication(ctx, func(ctx context.Context, app *Application) error {
					return app.With(func(cfg rez.PostgresConfig) error {
						return regenerateInitMigration(ctx, cfg)
					})
				})
			},
		},
		{
			Name:  "status",
			Usage: "Show applied and pending migrations",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return outputMigrationStatus(ctx, cmd.Writer)
			},
		},
		{
			Name:  "update-checksum",
			Usage: "Update the database migrations checksum file",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return migrations.UpdateChecksum()
			},
		},
	},
}

var (
	aiCommands = &cli.Command{
		Name:  "ai",
		Usage: "commands for working with rezible ai",
		Commands: []*cli.Command{
			{
				Name:  "evals",
				Usage: "evaluate AI workflows and agents",
				Commands: []*cli.Command{
					evalsListCommand,
					evalsRunCommand,
				},
			},
		},
	}
	evalsListCommand = &cli.Command{
		Name:  "list",
		Usage: "List evaluation targets",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runApplication(ctx, func(ctx context.Context, app *Application) error {
				return printEvalTargets(cmd.Writer, app)
			})
		},
	}
	evalsRunCommand = &cli.Command{
		Name:  "run",
		Usage: "Run an evaluation target several times and summarize the results",
		Arguments: []cli.Argument{
			&cli.StringArg{
				Name:      "target",
				UsageText: "target name",
				Config:    cli.StringConfig{TrimSpace: true},
			},
		},
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "runs", Value: 3, Usage: "how many times to run the target"},
			&cli.StringFlag{Name: "out", Usage: "directory for the results (default .evals/<target>-<time>)"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			er := newEvalRunner(cmd.StringArg("target"), cmd.Int("runs"), cmd.String("out"))
			return er.run(ctx, cmd.Writer)
		},
	}
)
