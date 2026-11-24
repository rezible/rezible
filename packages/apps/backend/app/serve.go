package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/internal/http"
	"github.com/rezible/rezible/internal/koanf"
	"github.com/rezible/rezible/pkg/execution"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
)

func cliContext(ctx context.Context) context.Context {
	return execution.NewRootContext(ctx, execution.KindAnonymous, execution.SourceCLI)
}

func loadConfig(ctx context.Context) (rez.Config, error) {
	return koanf.LoadConfig(cliContext(ctx), koanf.Options{LoadEnvironment: true})
}

func Serve(ctx context.Context) error {
	cfg, cfgErr := loadConfig(ctx)
	if cfgErr != nil {
		return fmt.Errorf("load config: %w", cfgErr)
	}
	var profiles []Package
	if cfg.HttpServer.Auth.EnableDevSkipMode {
		profiles = append(profiles, devAuthSkipProfile)
	}
	return runApplication(ctx, func(ctx context.Context, a *Application) error {
		if prepareErr := a.prepare(); prepareErr != nil {
			return prepareErr
		}
		if a.mustInvoke[rez.Config]().HttpServer.Auth.EnableDevSkipMode {
			slog.WarnContext(ctx, "Auth dev skip mode is on: every API request runs as the development admin")
		}
		if _, seedErr := seedDevelopmentIdentity(ctx, a); seedErr != nil {
			return fmt.Errorf("seed development identity: %w", seedErr)
		}
		return a.With(func(server *http.Server) error {
			return a.RunLifecycle(ctx, server)
		})
	}, profiles...)
}

func FormatConfig(ctx context.Context) (string, error) {
	cfg, cfgErr := loadConfig(ctx)
	if cfgErr != nil {
		return "", cfgErr
	}
	return cfg.Format(), nil
}

func PrintSpec(w io.Writer, asJSON bool) error {
	specFmt := oapiv1.SpecFormatYAML
	if asJSON {
		specFmt = oapiv1.SpecFormatJSON
	}
	spec, marshalErr := oapiv1.GetEncodedSpec(specFmt)
	if marshalErr != nil {
		return fmt.Errorf("encoded spec: %w", marshalErr)
	}
	if _, writeErr := w.Write(spec); writeErr != nil {
		return fmt.Errorf("writing spec: %w", writeErr)
	}
	return nil
}
