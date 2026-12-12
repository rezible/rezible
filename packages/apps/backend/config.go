package rez

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"slices"
	"time"
)

func DefaultConfig() Config {
	return Config{
		App: AppConfig{
			DebugMode:       false,
			FrontendDomain:  "",
			FrontendApiPath: "/api",
			ApiDomain:       "",
			SingleTenant: AppSingleTenantConfig{
				Enabled: false,
				OrgName: "Default",
			},
		},
		Alerts: AlertsConfig{
			FlapGrace:                5 * time.Minute,
			DefaultResolutionTimeout: 12 * time.Hour,
		},
		AI: AiConfig{
			Agents: AiAgentsConfig{
				MaxWorkers:    4,
				WorkerTimeout: 15 * time.Minute,
			},
		},
		HttpServer: HttpServerConfig{
			Host:     cmp.Or(os.Getenv("HOST"), "0.0.0.0"),
			Port:     cmp.Or(os.Getenv("PORT"), "7002"),
			BasePath: "",
			Auth:     HttpAuthConfig{},
		},
		Documents: DocumentsConfig{
			ServerUrl: "http://localhost:7002",
		},
		Postgres: PostgresConfig{
			Host:     "postgres",
			Port:     5432,
			Database: "rezible",
			SSLMode:  "require",
		},
		MessageQueue: MessageQueueConfig{},
		Redis:        RedisConfig{Address: "localhost:6379"},
		Telemetry: TelemetryConfig{
			ServiceName: cmp.Or(os.Getenv("OTEL_SERVICE_NAME"), "rezible"),
			Logging: LoggingConfig{
				Console: LoggingConsoleConfig{
					Enabled: true,
					Level:   "info",
					Json:    true,
				},
			},
			Tracing: TracingConfig{
				Enabled: false,
			},
			Metrics: MetricsConfig{
				Enabled:  false,
				Interval: 30 * time.Second,
			},
		},
		Integrations: IntegrationsConfig{},
		AdminPanel: AdminPanelConfig{
			Address: "127.0.0.1:7004",
		},
	}
}

type Config struct {
	AdminPanel   AdminPanelConfig   `cfg:",squash"`
	App          AppConfig          `cfg:"app"`
	AI           AiConfig           `cfg:"ai"`
	Alerts       AlertsConfig       `cfg:"alerts"`
	HttpServer   HttpServerConfig   `cfg:"http"`
	Documents    DocumentsConfig    `cfg:"documents"`
	Integrations IntegrationsConfig `cfg:"integrations"`
	Jobs         JobsConfig         `cfg:"jobs"`
	MessageQueue MessageQueueConfig `cfg:"messagequeue"`
	Postgres     PostgresConfig     `cfg:"postgres"`
	Redis        RedisConfig        `cfg:"redis"`
	Situations   SituationsConfig   `cfg:"situations"`
	Telemetry    TelemetryConfig    `cfg:"telemetry"`
}

func (cfg Config) Format() string {
	redacted := cfg
	// TODO: redact values based on struct tag?
	return fmt.Sprintf("%+v", redacted)
}

type (
	AppConfig struct {
		DebugMode       bool                  `cfg:"debug_mode"`
		FrontendDomain  string                `cfg:"frontend_domain" validate:"required"`
		FrontendApiPath string                `cfg:"frontend_api_path" default:"/api"`
		ApiDomain       string                `cfg:"api_domain" validate:"required"`
		SingleTenant    AppSingleTenantConfig `cfg:"singletenant"`
		// EnableUnfinishedFeatures serves the API operations of features that are not finished.
		EnableUnfinishedFeatures bool `cfg:"enable_unfinished_features"`
	}
	AppSingleTenantConfig struct {
		Enabled bool   `cfg:"enabled"`
		OrgName string `cfg:"default_org_name"`
	}
)

func (a AppConfig) GetFrontendUrl(paths ...string) (*url.URL, error) {
	fePath, pathErr := url.JoinPath("/", paths...)
	if pathErr != nil {
		return nil, pathErr
	}
	return url.Parse("https://" + a.FrontendDomain + fePath)
}

// McpResourceUri is the canonical public URI of the MCP endpoint, which the server mounts beside the versioned
// API under the frontend's API path. It is the audience of tokens for the endpoint.
func (a AppConfig) McpResourceUri() (string, error) {
	resource, urlErr := a.GetFrontendUrl(a.FrontendApiPath, "mcp")
	if urlErr != nil {
		return "", fmt.Errorf("mcp resource uri: %w", urlErr)
	}
	return resource.String(), nil
}

type (
	AlertsConfig struct {
		// FlapGrace is how long an alert episode stays open after its last window ends.
		FlapGrace time.Duration `cfg:"flap_grace" validate:"gte=0"`
		// DefaultResolutionTimeout is a new definition's resolution timeout when its source sets none.
		DefaultResolutionTimeout time.Duration `cfg:"default_resolution_timeout" validate:"gte=0"`
	}
)

type (
	AiConfig struct {
		Providers AiProvidersConfig `cfg:"providers"`
		Models    AiModelsConfig    `cfg:"models"`
		Agents    AiAgentsConfig    `cfg:"agents"`
	}
	AiModelsConfig struct {
		Default          string `cfg:"default"`
		Investigation    string `cfg:"investigation"`
		Chat             string `cfg:"chat"`
		SituationJudge   string `cfg:"situation_judge"`
		ThreadClassifier string `cfg:"thread_classifier"`
	}
	AiProvidersConfig struct {
		GoogleAI  AiProviderConfigGoogleAI  `cfg:"googleai"`
		Anthropic AiProviderConfigAnthropic `cfg:"anthropic"`
	}
	AiAgentsConfig struct {
		MaxWorkers    int           `cfg:"max_workers" validate:"min=1"`
		WorkerTimeout time.Duration `cfg:"worker_timeout" validate:"gt=0"`
	}
	AiProviderConfigGoogleAI struct {
		Enabled bool   `cfg:"enabled"`
		APIKey  string `cfg:"api_key"`
	}
	AiProviderConfigAnthropic struct {
		Enabled bool   `cfg:"enabled"`
		APIKey  string `cfg:"api_key"`
	}
)

// Names lists each model the configuration names, without duplicates.
// FieldEncryptionKey decodes FieldEncryptionKeyHex.
func (c PostgresConfig) FieldEncryptionKey() ([]byte, error) {
	key, keyErr := hex.DecodeString(c.FieldEncryptionKeyHex)
	if keyErr != nil {
		return nil, fmt.Errorf("decode field encryption key: %w", keyErr)
	}
	return key, nil
}

func (c AiModelsConfig) Names() []string {
	var names []string
	for _, name := range []string{c.Default, c.Investigation, c.Chat, c.SituationJudge, c.ThreadClassifier} {
		if name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

type (
	SituationsConfig struct {
		// ModelJudge has a model decide the candidate situations the rules leave needing a decision.
		ModelJudge bool `cfg:"model_judge"`
	}
)

// AdminPanelConfig configures the admin panel, which `rezible admin panel` serves. Its variables keep the
// REZIBLE_ADMIN_PANEL_ prefix rather than a section, and only the panel requires them.
type AdminPanelConfig struct {
	Username string `cfg:"rezible_admin_panel_username"`
	Password string `cfg:"rezible_admin_panel_password"`
	// Address is the panel's listen address, which must stay private to the deployment.
	Address string `cfg:"rezible_admin_panel_address"`
}

type (
	HttpServerConfig struct {
		Host     string `cfg:"host"`
		Port     string `cfg:"port"`
		BasePath string `cfg:"base_path"`

		Auth HttpAuthConfig `cfg:"auth"`
	}

	HttpAuthConfig struct {
		SessionSecret     []byte             `cfg:"session_secret" validate:"required"`
		EnableDevSkipMode bool               `cfg:"enable_dev_skip_mode"`
		Oidc              HttpAuthOidcConfig `cfg:"oidc"`
	}

	HttpAuthOidcConfig struct {
		Issuer       string `cfg:"issuer" validate:"required"`
		ClientID     string `cfg:"client_id" validate:"required"`
		ClientSecret string `cfg:"client_secret" validate:"required"`
		RedirectUrl  string `cfg:"redirect_url"`
	}
)

type (
	DocumentsConfig struct {
		ServerUrl     string `cfg:"server_url" validate:"required"`
		SessionKeyHex string `cfg:"session_key_hex" validate:"required,len=64"`
	}
)

type (
	IntegrationsConfig struct {
		// AllowPrivateProviderUrls lets admin-supplied provider URLs reach loopback and private networks.
		AllowPrivateProviderUrls bool `cfg:"allow_private_provider_urls"`

		Slack  IntegrationsConfigSlack  `cfg:"slack" validate:"omitempty"`
		Github IntegrationsConfigGithub `cfg:"github" validate:"omitempty"`
	}
	IntegrationsConfigSlack struct {
		// ApiUrl is the Slack Web API base URL, ending in a slash. Empty uses Slack's own; set it for GovSlack
		// or a local stand-in.
		ApiUrl    string                     `cfg:"api_url" validate:"omitempty,url"`
		Agent     IntegrationsConfigSlackApp `cfg:"agent" validate:"omitempty"`
		Incidents IntegrationsConfigSlackApp `cfg:"incidents" validate:"omitempty"`
	}
	IntegrationsConfigSlackApp struct {
		Enabled bool `cfg:"enabled"`

		OAuthClientId     string `cfg:"oauth_client_id" validate:"required_if=Enabled true"`
		OAuthClientSecret string `cfg:"oauth_client_secret" validate:"required_if=Enabled true"`

		WebhookSigningSecret string `cfg:"webhook_signing_secret" validate:"required_if=EnableSocketMode false"`

		EnableSocketMode bool   `cfg:"socketmode_enabled"`
		AppToken         string `cfg:"app_token" validate:"required_if=EnableSocketMode true"`
		BotToken         string `cfg:"bot_token" validate:"required_if=EnableSocketMode true"`
	}
	IntegrationsConfigGithub struct {
		Enabled       bool   `cfg:"enabled"`
		WebhookSecret string `cfg:"webhook_secret" validate:"required"`
		App           struct {
			AppID         int64  `cfg:"app_id"`
			Slug          string `cfg:"slug"`
			ClientID      string `cfg:"client_id"`
			ClientSecret  string `cfg:"client_secret"`
			PrivateKeyPEM string `cfg:"private_key_pem"`
		} `cfg:"app"`
	}
)

type (
	// JobsConfig tunes how often job workers look for work that arrived without a notification, such as
	// retried or newly due jobs. Zero values keep River's defaults (1s and 100ms); tests shorten them.
	JobsConfig struct {
		FetchPollInterval time.Duration `cfg:"fetch_poll_interval"`
		FetchCooldown     time.Duration `cfg:"fetch_cooldown"`
	}
)

type (
	MessageQueueConfig struct {
		Namespace string `cfg:"namespace"`
	}
)

type (
	PostgresConfig struct {
		Host         string             `cfg:"host"`
		Port         uint16             `cfg:"port"`
		Database     string             `cfg:"database"`
		AppRole      PostgresRoleConfig `cfg:"role_app"`
		AdminRole    PostgresRoleConfig `cfg:"role_admin"`
		SSLMode      string             `cfg:"sslmode"`
		PoolMaxConns int32              `cfg:"pool_max_conns"`
		// FieldEncryptionKeyHex is the 32-byte key, hex-encoded, that sensitive database fields such as
		// provider installation configs are encrypted at rest under.
		FieldEncryptionKeyHex string `cfg:"field_encryption_key_hex" validate:"required,len=64,hexadecimal"`
	}
	PostgresRoleConfig struct {
		Name     string `cfg:"name"`
		Password string `cfg:"password"`
	}
)

type (
	RedisConfig struct {
		Enabled  bool   `cfg:"enabled"`
		Address  string `cfg:"address"`
		Username string `cfg:"username"`
		Password string `cfg:"password"`
		Database int    `cfg:"database"`
		TLS      bool   `cfg:"tls"`
	}
)

type (
	TelemetryConfig struct {
		ServiceName string `cfg:"service_name"`
		// OtlpEndpoint is the OTLP gRPC collector URL for traces and metrics, such as http://localhost:4317.
		// An http scheme connects without TLS. When empty, the exporters read the OTEL_EXPORTER_OTLP_* variables.
		OtlpEndpoint string        `cfg:"otlp_endpoint"`
		Logging      LoggingConfig `cfg:"logging"`
		Tracing      TracingConfig `cfg:"tracing"`
		Metrics      MetricsConfig `cfg:"metrics"`
	}

	LoggingConfig struct {
		Console   LoggingConsoleConfig `cfg:"console"`
		AddSource bool                 `cfg:"add_source"`
	}

	LoggingConsoleConfig struct {
		Enabled bool   `cfg:"enabled"`
		Level   string `cfg:"level"`
		Json    bool   `cfg:"json"`
		Color   bool   `cfg:"color"`
	}

	TracingConfig struct {
		Enabled bool   `cfg:"enabled"`
		Level   string `cfg:"level"`
		// CaptureAiContent exports prompts, tool results and provider data recorded on AI spans.
		CaptureAiContent bool `cfg:"capture_ai_content"`
	}

	MetricsConfig struct {
		Enabled  bool          `cfg:"enabled"`
		Interval time.Duration `cfg:"interval"`
	}
)
