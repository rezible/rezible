package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"github.com/rezible/rezible/app"
	"github.com/urfave/cli/v3"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if runErr := makeApplicationCli().Run(ctx, os.Args); runErr != nil {
		log.Fatalf("run: %v", runErr)
	}
}

func makeApplicationCli() *cli.Command {
	return &cli.Command{
		Name:  "rezible",
		Usage: "backend server control",
		Commands: []*cli.Command{
			serveCommand,
			printConfigCommand,
			printSpecCommand,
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
		Flags: []cli.Flag{&cli.BoolFlag{
			Name:  "demo",
			Usage: "seed the demo organization and sign every request without a session in as its admin",
		}},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return app.Serve(ctx, app.ServeOptions{Demo: cmd.Bool("demo")})
		},
	}

	printConfigCommand = &cli.Command{
		Name:  "print-config",
		Usage: "print loaded configuration",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			formatted, cfgErr := app.FormatConfig(ctx)
			if cfgErr != nil {
				return cfgErr
			}
			_, printErr := fmt.Fprintln(cmd.Writer, formatted)
			return printErr
		},
	}

	printSpecCommand = &cli.Command{
		Name:  "spec",
		Usage: "Print the OpenAPI spec",
		Flags: []cli.Flag{&cli.BoolFlag{Name: "json"}},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return app.PrintSpec(cmd.Writer, cmd.Bool("json"))
		},
	}
)

var adminCommands = &cli.Command{
	Name:  "admin",
	Usage: "operator commands, run from the deploy environment",
	Commands: []*cli.Command{
		{
			Name:  "panel",
			Usage: "Run the admin panel on its private listener",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return app.RunAdminPanel(ctx)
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
						outcome, deleteErr := app.DeleteTenant(ctx, cmd.IntArg("tenant-id"), cmd.String("confirm"))
						if outcome != nil && outcome.Deletion != nil {
							s := outcome.Summary
							d := outcome.Deletion
							_, printErr := fmt.Fprintf(cmd.Writer, "Deleted tenant %d: organization %q, accounts id %s, %d users and all its data; "+
								"%d jobs deleted and %d running jobs asked to cancel.\n",
								s.TenantID, s.OrganizationName, s.AuthProviderID, s.UserCount,
								d.DeletedJobs, d.CancelledJobs)
							return errors.Join(printErr, deleteErr)
						}
						if errors.Is(deleteErr, app.ErrTenantDeletionUnconfirmed) && outcome != nil && outcome.Summary != nil {
							s := outcome.Summary
							if _, printErr := fmt.Fprintf(cmd.Writer, "Tenant %d: organization %q, accounts id %s, %d users.\n",
								s.TenantID, s.OrganizationName, s.AuthProviderID, s.UserCount); printErr != nil {
								return errors.Join(printErr, deleteErr)
							}
							refusalErr := fmt.Errorf("nothing deleted: --confirm must be the organization's accounts id")
							if deleteErr != app.ErrTenantDeletionUnconfirmed {
								return errors.Join(refusalErr, deleteErr)
							}
							return refusalErr
						}
						return deleteErr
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
				return app.ApplyMigrations(ctx)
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
				files, createErr := app.CreateMigration(ctx, cmd.StringArg("name"))
				if createErr != nil {
					return createErr
				}
				if len(files) == 0 {
					_, writeErr := fmt.Fprintln(cmd.Writer, "no schema changes")
					return writeErr
				}
				for _, file := range files {
					if _, writeErr := fmt.Fprintln(cmd.Writer, file); writeErr != nil {
						return writeErr
					}
				}
				return nil
			},
		},
		{
			Name:  "regenerate-init",
			Usage: "Replace every migration with a single 0001_init.sql planned from the schema",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return app.RegenerateInitMigration(ctx)
			},
		},
		{
			Name:  "status",
			Usage: "Show applied and pending migrations",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				status, statusErr := app.MigrationStatus(ctx)
				if statusErr != nil {
					return statusErr
				}
				for _, group := range []struct {
					name  string
					files []string
				}{{"Applied", status.Applied}, {"Pending", status.Pending}} {
					if _, writeErr := fmt.Fprintln(cmd.Writer, group.name+":"); writeErr != nil {
						return writeErr
					}
					for _, file := range group.files {
						if _, writeErr := fmt.Fprintln(cmd.Writer, "  "+file); writeErr != nil {
							return writeErr
						}
					}
				}
				return nil
			},
		},
		{
			Name:  "update-checksum",
			Usage: "Update the database migrations checksum file",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return app.UpdateMigrationsChecksum()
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
			targets, listErr := app.ListEvalTargets()
			if listErr != nil {
				return listErr
			}
			table := tabwriter.NewWriter(cmd.Writer, 0, 0, 3, ' ', 0)
			for _, target := range targets {
				_, _ = fmt.Fprintf(table, "%s\t%s\t%s\n", target.Name, target.Kind, target.Description)
			}
			return table.Flush()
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
			&cli.BoolFlag{Name: "verbose", Usage: "include application logs at the configured console level"},
			&cli.StringFlag{Name: "out", Usage: "directory for the results (default .evals/<target>-<time>)"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return app.RunEval(ctx, app.RunEvalOptions{
				Target:  cmd.StringArg("target"),
				Runs:    cmd.Int("runs"),
				OutDir:  cmd.String("out"),
				Verbose: cmd.Bool("verbose"),
				Writer:  cmd.Writer,
			})
		},
	}
)
