package github

import (
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/integrations"
)

const (
	ProviderName       = "github"
	integrationName    = "github"
	sourcePushEvent    = "push"
	sourcePullEvent    = "pull_request"
	sourceRepositories = "repositories"
)

type Integration struct {
	cfg            rez.IntegrationsConfigGithub
	events         rez.ProviderEventPipelineService
	installations  rez.IntegrationInstallationLookup
	webhookHandler http.Handler
	// newClient makes an installation's API client, checking authorize before each request when it is set.
	newClient func(ii *InstalledIntegration, authorize authorizeRequest) (*githubClient, error)
	// newSetupClients makes the clients that find the installations a user may connect.
	newSetupClients func(accessToken string) (*setupClients, error)
}

func MakeIntegration(cfg rez.Config, events rez.ProviderEventPipelineService, installations rez.IntegrationInstallationLookup, remover rez.IntegrationInstallationRemover, js rez.JobService) (*Integration, error) {
	i := &Integration{
		cfg:            cfg.Integrations.Github,
		events:         events,
		installations:  installations,
		webhookHandler: http.NotFoundHandler(),
	}
	i.newClient = func(ii *InstalledIntegration, authorize authorizeRequest) (*githubClient, error) {
		return newAppClient(i.cfg, ii, authorize)
	}
	i.newSetupClients = func(accessToken string) (*setupClients, error) {
		return newSetupClients(i.cfg, accessToken)
	}

	if i.cfg.Enabled {
		i.webhookHandler = newWebhookHandler(i.cfg.WebhookSecret, events, installations, remover, js)
	}

	return i, nil
}

func (i *Integration) Name() string {
	return integrationName
}

func (i *Integration) DisplayName() string {
	return "Github"
}

func (i *Integration) Description() string {
	return "Watch for change events & extract repository information"
}

func (i *Integration) Provider() string {
	return ProviderName
}

// staticCapabilities are reported by every installation: code changes arrive by webhook, independent of
// repository access.
var staticCapabilities = []string{"event_sync", integrations.CapabilityCodeChanges}

func (i *Integration) Capabilities() []string {
	return append(slices.Clone(staticCapabilities), integrations.CapabilityRepositories)
}

func (i *Integration) MaxInstalls() *int {
	return nil
}

func (i *Integration) InstallationLinks() []rez.IntegrationInstallationLink {
	if i.cfg.App.Slug == "" {
		return nil
	}
	installUrl := url.URL{
		Scheme: "https",
		Host:   "github.com",
		Path:   path.Join("/apps", i.cfg.App.Slug, "installations/new"),
	}
	installLink := rez.IntegrationInstallationLink{
		Kind:  "install_app",
		Label: "Install the Rezible GitHub App",
		URL:   installUrl.String(),
	}
	return []rez.IntegrationInstallationLink{installLink}
}

func (i *Integration) IsAvailable() (bool, error) {
	return i.cfg.Enabled, nil
}

// InstallsExclusiveTarget marks a GitHub organization as connectable by one tenant at a time.
func (i *Integration) InstallsExclusiveTarget() {}

// DeliversProviderEvents marks the integration as sending events as they happen. GitHub posts push and pull request events to the app's webhook.
func (i *Integration) DeliversProviderEvents() {}

func (i *Integration) WebhookHandler() http.Handler {
	return i.webhookHandler
}

// DecodeInstallationConfig validates a stored option. Its target is the organization's numeric ID.
func (i *Integration) DecodeInstallationConfig(raw []byte) (rez.IntegrationInstallationConfig, error) {
	return parseInstallationConfig(raw)
}

func (i *Integration) ValidateUserSettings(settings []byte) error {
	_, decodeErr := integrations.DecodeUserSettings[struct{}](settings, integrations.SubmittedSettings)
	return decodeErr
}

func (i *Integration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	return i.newInstalledIntegration(intg)
}

// InstalledIntegration wraps an *ent.Integration for a specific tenant installation.
type InstalledIntegration struct {
	intg        *ent.Integration
	config      *InstallationConfig
	integration *Integration
}

func (i *Integration) newInstalledIntegration(intg *ent.Integration) (*InstalledIntegration, error) {
	cfg, cfgErr := parseInstallationConfig(intg.InstallationConfig)
	if cfgErr != nil {
		return nil, fmt.Errorf("validate config: %w", cfgErr)
	}
	if targetErr := integrations.CheckSavedTarget(intg, cfg); targetErr != nil {
		return nil, targetErr
	}
	return &InstalledIntegration{intg: intg, config: cfg, integration: i}, nil
}

func (ii *InstalledIntegration) Integration() *ent.Integration {
	return ii.intg
}

func (ii *InstalledIntegration) Config() rez.IntegrationInstallationConfig {
	return ii.config
}

func (ii *InstalledIntegration) Capabilities() []string {
	return append(slices.Clone(staticCapabilities), integrations.ConfiguredCapabilities(ii)...)
}
