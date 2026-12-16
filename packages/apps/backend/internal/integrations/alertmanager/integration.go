package alertmanager

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/integrations"
)

const (
	ProviderName    = "alertmanager"
	integrationName = "alertmanager"
	sourceAlerts    = "alerts"
)

var capabilities = []string{"alerts", integrations.CapabilityEnvironments}

type Integration struct {
	webhookHandler http.Handler
}

func MakeIntegration(clock rez.Clock, events rez.ProviderEventPipelineService, installations rez.IntegrationInstallationLookup, environments rez.EnvironmentResolver) (*Integration, error) {
	i := &Integration{
		webhookHandler: newWebhookHandler(clock, events, installations, environments),
	}
	return i, nil
}

func (i *Integration) Name() string {
	return integrationName
}

func (i *Integration) DisplayName() string {
	return "Alertmanager"
}

func (i *Integration) Description() string {
	return "Receive Prometheus alerts from an Alertmanager webhook receiver"
}

func (i *Integration) Provider() string {
	return ProviderName
}

func (i *Integration) Capabilities() []string {
	return capabilities
}

func (i *Integration) MaxInstalls() *int {
	return nil
}

func (i *Integration) IsAvailable() (bool, error) {
	return true, nil
}

func (i *Integration) OAuthInstallRequired() bool {
	return false
}

func (i *Integration) InstallationLinks() []rez.IntegrationInstallationLink {
	return nil
}

// DeliversProviderEvents marks the integration as sending events as they happen. Alertmanager posts alerts to the installation's webhook.
func (i *Integration) DeliversProviderEvents() {}

func (i *Integration) WebhookHandler() http.Handler {
	return i.webhookHandler
}

// NewInstallationConfig ignores client input: installing asks for nothing. It allocates the new installation's
// reference.
func (i *Integration) NewInstallationConfig([]byte) (rez.IntegrationInstallationConfig, error) {
	return &InstallationConfig{installationRef: uuid.NewString()}, nil
}

func (i *Integration) ValidateUserSettings(settings []byte) error {
	_, parseErr := parseInstallationSettings(settings, integrations.SubmittedSettings)
	return parseErr
}

func (i *Integration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	config := &InstallationConfig{installationRef: intg.ProviderInstallationRef}
	return &InstalledIntegration{intg: intg, config: config}, nil
}

type InstalledIntegration struct {
	intg   *ent.Integration
	config *InstallationConfig
}

func (ii *InstalledIntegration) Integration() *ent.Integration {
	return ii.intg
}

func (ii *InstalledIntegration) Config() rez.IntegrationInstallationConfig {
	return ii.config
}

func (ii *InstalledIntegration) Capabilities() []string {
	return append(slices.Clone(capabilities), integrations.ConfiguredCapabilities(ii)...)
}

// InstallationConfig is empty. Alertmanager has no provider-side identity, so each installation gets a random
// reference to satisfy the unique provider installation reference. It is never encoded and nothing reads it
// after install; the installation's identity is its integration ID.
type InstallationConfig struct {
	installationRef string
}

func (c *InstallationConfig) Encode() ([]byte, error) {
	return json.Marshal(struct{}{})
}

func (c *InstallationConfig) InstallationTargetRef() rez.ProviderResourceRef {
	return rez.ProviderResourceRef{
		Provider:          ProviderName,
		ProviderNamespace: integrationName,
		ResourceRef:       c.installationRef,
	}
}
