package app

import (
	"context"
	"fmt"
	"io"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/internal/http"
	demoprovider "github.com/rezible/rezible/internal/integrations/demo"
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

// ServeOptions choose how Serve runs the server.
type ServeOptions struct {
	// Demo seeds the demo organization before serving, and signs every request without a session or bearer token
	// in as its admin.
	Demo bool
}

func Serve(ctx context.Context, opts ServeOptions) error {
	var profiles []Package
	if opts.Demo {
		profiles = append(profiles, demoProfile)
	}
	return runApplication(ctx, func(ctx context.Context, a *Application) error {
		if prepareErr := a.prepare(); prepareErr != nil {
			return prepareErr
		}
		if opts.Demo {
			if seedErr := a.mustInvoke[*demoprovider.Seeder]().SeedDemoOrganization(ctx); seedErr != nil {
				return fmt.Errorf("seed demo organization: %w", seedErr)
			}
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
