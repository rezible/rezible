package app

import (
	"context"
	"time"

	"github.com/samber/do/v2"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/messages"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"

	apiv1 "github.com/rezible/rezible/internal/api/v1"
	"github.com/rezible/rezible/internal/db"
	"github.com/rezible/rezible/internal/db/evals"
	"github.com/rezible/rezible/internal/db/eventprojection"
	"github.com/rezible/rezible/internal/genkit"
	"github.com/rezible/rezible/internal/http"
	"github.com/rezible/rezible/internal/http/oidc"
	"github.com/rezible/rezible/internal/integrations/alertmanager"
	demoprovider "github.com/rezible/rezible/internal/integrations/demo"
	"github.com/rezible/rezible/internal/integrations/github"
	"github.com/rezible/rezible/internal/integrations/grafana"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/internal/integrations/slack/slackagent"
	"github.com/rezible/rezible/internal/integrations/slack/slackincidents"
	"github.com/rezible/rezible/internal/integrations/webhook"
	"github.com/rezible/rezible/internal/koanf"
	"github.com/rezible/rezible/internal/mcp"
	"github.com/rezible/rezible/internal/postgres"
	"github.com/rezible/rezible/internal/postgres/pgtestdb"
	"github.com/rezible/rezible/internal/postgres/river"
	pgwatermill "github.com/rezible/rezible/internal/postgres/watermill"
	"github.com/rezible/rezible/internal/watermill"
)

func applicationPackages(ctx context.Context) Package {
	return do.Package(
		koanf.Package(ctx),
		postgres.Package(ctx),
		river.Package,
		pgwatermill.Package,
		watermill.Package,
		genkit.Package(ctx),
		pkgClock,
		db.Package,
		eventprojection.Package,
		evals.Package,
		integrations.Package,
		frontend.Package,
		alertmanager.Package,
		demoprovider.Package,
		github.Package,
		grafana.Package,
		webhook.Package,
		slackintegration.Package,
		slackagent.Package,
		slackincidents.Package,
		pkgIntegrations,
		apiv1.Package,
		mcp.Package,
		oidc.Package,
		http.Package,
		pkgHttpGlue,
		pkgJobs,
		pkgMessages,
	)
}

// AppProfile adjusts the application for one way of running it. It is a package of overrides, applied once when
// the application is built and before anything is resolved.
type AppProfile = Package

// override replaces the provider of T.
func override[T any](provider Provider[T]) AppProfile {
	return func(i do.Injector) {
		do.Override(i, provider)
	}
}

// overrideValue replaces the provider of T with a value.
func overrideValue[T any](value T) AppProfile {
	return func(i do.Injector) {
		do.OverrideValue(i, value)
	}
}

// testDatabaseProfile runs against a fresh, migrated database that is dropped when the application shuts down.
var testDatabaseProfile = do.Package(
	do.Lazy(func(i do.Injector) (*pgtestdb.Database, error) {
		return pgtestdb.New(do.MustInvoke[rez.Config](i).Postgres)
	}),
	override(func(i do.Injector) (rez.PostgresConfig, error) {
		return do.MustInvoke[*pgtestdb.Database](i).Config(), nil
	}),
)

// noPeriodicJobsProfile schedules no periodic jobs, so only the work a run causes happens.
var noPeriodicJobsProfile = overrideValue[[]*jobs.PeriodicJob](nil)

// demoProfile signs every request without a session or bearer token in as the demo organization's admin, and
// registers the demo integration that supplies the organization's data.
var demoProfile = do.Package(
	override(func(i do.Injector) (oapiv1.SecurityProvider, error) {
		return demoprovider.NewSecurityProvider(
			do.MustInvoke[*apiv1.SecurityProvider](i),
			do.MustInvoke[rez.AuthSessionService](i),
			do.MustInvoke[rez.AppAuthSessionCookie](i),
		), nil
	}),
	override(func(i do.Injector) ([]rez.IntegrationDefinition, error) {
		return append(integrationDefinitions(i), do.MustInvoke[*demoprovider.Integration](i)), nil
	}),
)

func consoleLogLevelOverride(level string) AppProfile {
	return override(func(i do.Injector) (rez.TelemetryConfig, error) {
		cfg, configErr := do.Invoke[rez.Config](i)
		cfg.Telemetry.Logging.Console.Level = "warn"
		return cfg.Telemetry, configErr
	})
}

type systemClock struct{}

func (systemClock) Now() time.Time {
	return time.Now().UTC()
}

var pkgClock = do.Package(
	do.Lazy(func(do.Injector) (systemClock, error) {
		return systemClock{}, nil
	}),
	do.Bind[systemClock, rez.Clock](),
)

var pkgIntegrations = do.Package(
	do.Bind[*db.SituationService, demoprovider.ObservationProcessor](),

	do.Lazy(func(i do.Injector) ([]rez.IntegrationDefinition, error) {
		return integrationDefinitions(i), nil
	}),

	// Event processors have no dependencies, so the pipeline can be built before the integrations that use it.
	do.Lazy(func(do.Injector) (rez.ProviderEventProcessorRegistry, error) {
		return rez.ProviderEventProcessorRegistry{
			alertmanager.ProviderName:     alertmanager.EventProcessor{},
			demoprovider.ProviderName:     demoprovider.EventProcessor{},
			github.ProviderName:           github.EventProcessor{},
			grafana.ProviderName:          grafana.EventProcessor{},
			slackintegration.ProviderName: slackagent.EventProcessor{},
			webhook.ProviderName:          webhook.EventProcessor{},
			evals.EvaluationProviderName:  evals.EventProcessor{},
		}, nil
	}),
)

// integrationDefinitions are the integrations the application registers.
func integrationDefinitions(i do.Injector) []rez.IntegrationDefinition {
	return []rez.IntegrationDefinition{
		do.MustInvoke[*alertmanager.Integration](i),
		do.MustInvoke[*github.Integration](i),
		do.MustInvoke[*grafana.Integration](i),
		do.MustInvoke[*slackagent.Integration](i),
		do.MustInvoke[*slackincidents.Integration](i),
		do.MustInvoke[*webhook.Integration](i),
		do.MustInvoke[*evals.Integration](i),
	}
}

var pkgHttpGlue = do.Package(
	do.Bind[*oidc.UserAuthProvider, http.UserAuthProvider](),
	do.Bind[*mcp.Server, http.MCPHandler](),

	do.Lazy(func(i do.Injector) (http.WebhookHandlers, error) {
		return do.MustInvoke[*integrations.Registry](i).GetAvailableWebhookHandlers(), nil
	}),

	do.Lazy(func(i do.Injector) (http.ReadyCheckFunc, error) {
		pool := do.MustInvoke[*postgres.ConnectionPool](i)
		return func(ctx context.Context) map[string]error {
			return map[string]error{
				"postgres.ConnectionPool": pool.Ping(ctx),
			}
		}, nil
	}),
)

var pkgJobs = do.Package(
	do.Lazy(func(i do.Injector) ([]jobs.WorkerDefinition, error) {
		workers := append([]jobs.WorkerDefinition(nil), do.MustInvoke[db.JobWorkers](i)...)
		for _, intgProv := range do.MustInvoke[*integrations.Registry](i).All[jobs.WorkerProvider]() {
			workers = append(workers, intgProv.JobWorkers()...)
		}
		return workers, nil
	}),

	do.Lazy(func(i do.Injector) ([]*jobs.PeriodicJob, error) {
		return []*jobs.PeriodicJob{
			jobs.MakePeriodicIntervalJob[jobs.SyncScheduledIntegrationSources](time.Hour, &jobs.PeriodicJobOpts{RunOnStart: true}),
			jobs.MakePeriodicIntervalJob[jobs.DeleteExpiredAuthSessions](24*time.Hour, &jobs.PeriodicJobOpts{RunOnStart: true}),
			jobs.MakePeriodicIntervalJob[jobs.PruneAgentTranscripts](24*time.Hour, &jobs.PeriodicJobOpts{RunOnStart: true}),
			jobs.MakePeriodicIntervalJob[jobs.PruneEntityHealthEvidence](24*time.Hour, &jobs.PeriodicJobOpts{RunOnStart: true}),
		}, nil
	}),

	do.Lazy(func(i do.Injector) (jobs.Definition, error) {
		return jobs.Definition{
			Workers:      do.MustInvoke[[]jobs.WorkerDefinition](i),
			PeriodicJobs: do.MustInvoke[[]*jobs.PeriodicJob](i),
		}, nil
	}),
)

var pkgMessages = do.Package(
	do.Lazy(func(i do.Injector) (messages.Definition, error) {
		handlers := append([]rez.MessageEventHandler(nil), do.MustInvoke[db.MessageHandlers](i)...)
		for _, intgProv := range do.MustInvoke[*integrations.Registry](i).All[messages.MessageHandlerProvider]() {
			handlers = append(handlers, intgProv.MessageHandlers()...)
		}
		return messages.Definition{Handlers: handlers}, nil
	}),
)
