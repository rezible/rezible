package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/integrations"
)

// EvaluationProviderName names the evaluation integration and the provider of every event a scenario ingests.
const EvaluationProviderName = "evaluation"

// staticCapabilities make changes available to the agent, so list_changes reads whatever deployments a scenario
// ingests, and give the installation a default environment for its events.
var staticCapabilities = []string{integrations.CapabilityDeployments, integrations.CapabilityEnvironments}

// Integration is installed in each agent evaluation's tenant. Its event processor passes a scenario's events
// into the pipeline, and an installation whose scenario has logs reads them.
type Integration struct {
	clock     rez.Clock
	available bool
}

// NewIntegration makes the evaluation integration; only agent evaluation scenarios make it available.
func NewIntegration(clock rez.Clock, available bool) *Integration {
	return &Integration{clock: clock, available: available}
}

func (i *Integration) Name() string {
	return EvaluationProviderName
}

func (i *Integration) DisplayName() string {
	return "Evaluation"
}

func (i *Integration) Description() string {
	return "Sets up an agent evaluation scenario's environment."
}

func (i *Integration) Provider() string {
	return EvaluationProviderName
}

// Capabilities include logs and metrics, which an installation reads when its scenario has them.
func (i *Integration) Capabilities() []string {
	return append(slices.Clone(staticCapabilities), integrations.CapabilityLogs, integrations.CapabilityMetrics)
}

func (i *Integration) MaxInstalls() *int {
	return new(1)
}

func (i *Integration) IsAvailable() (bool, error) {
	return i.available, nil
}

func (i *Integration) OAuthInstallRequired() bool {
	return false
}

func (i *Integration) InstallationLinks() []rez.IntegrationInstallationLink {
	return nil
}

// NewInstallationConfig keeps a supplied ref, or gives a new installation its own.
func (i *Integration) NewInstallationConfig(raw []byte) (rez.IntegrationInstallationConfig, error) {
	cfg, cfgErr := decodeIntegrationConfig(raw)
	if cfgErr != nil {
		return nil, cfgErr
	}
	if cfg.InstallationRef == "" {
		cfg.InstallationRef = uuid.NewString()
	}
	return cfg, nil
}

func decodeIntegrationConfig(raw []byte) (*integrationConfig, error) {
	var cfg integrationConfig
	if decodeErr := json.Unmarshal(raw, &cfg); decodeErr != nil {
		return nil, fmt.Errorf("decode installation config: %w", decodeErr)
	}
	return &cfg, nil
}

func (i *Integration) ValidateUserSettings([]byte) error {
	return nil
}

// GetInstalledIntegration returns an installation that reads logs only when its scenario has logs, and metrics
// only when it has metrics, so a scenario without them has no such source.
func (i *Integration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	config, cfgErr := decodeIntegrationConfig(intg.InstallationConfig)
	if cfgErr != nil {
		return nil, cfgErr
	}
	if targetErr := integrations.CheckSavedTarget(intg, config); targetErr != nil {
		return nil, targetErr
	}
	installed := &installedIntegration{intg: intg, config: config}
	if len(config.Logs) == 0 && config.Metrics == nil {
		return installed, nil
	}
	logs := &installedLogs{installedIntegration: installed, clock: i.clock, logs: config.Logs}
	if config.Metrics != nil {
		return &installedMetrics{installedLogs: logs, metrics: *config.Metrics}, nil
	}
	return logs, nil
}

type installedIntegration struct {
	intg   *ent.Integration
	config rez.IntegrationInstallationConfig
}

func (ii *installedIntegration) Integration() *ent.Integration {
	return ii.intg
}

func (ii *installedIntegration) Config() rez.IntegrationInstallationConfig {
	return ii.config
}

func (ii *installedIntegration) Capabilities() []string {
	return append(slices.Clone(staticCapabilities), integrations.ConfiguredCapabilities(ii)...)
}

type integrationConfig struct {
	InstallationRef string `json:"installation_ref"`
	// Logs are the scenario's, unexpanded.
	Logs    []ScenarioLog    `json:"logs,omitempty"`
	Metrics *ScenarioMetrics `json:"metrics,omitempty"`
}

func (c *integrationConfig) Encode() ([]byte, error) {
	return json.Marshal(c)
}

func (c *integrationConfig) InstallationTargetRef() rez.ProviderResourceRef {
	return rez.ProviderResourceRef{
		Provider:          EvaluationProviderName,
		ProviderNamespace: EvaluationProviderName,
		ResourceRef:       c.InstallationRef,
	}
}

// EventProcessor passes a scenario event through: the provider event's attributes are a ScenarioEvent, already
// in Rezible's shape. It has no dependencies.
type EventProcessor struct{}

func (p EventProcessor) ProcessProviderEvent(_ context.Context, prov rez.ProviderEvent) (ent.NormalizedEvents, error) {
	var event ScenarioEvent
	if decodeErr := json.Unmarshal(prov.Attributes, &event); decodeErr != nil {
		return nil, fmt.Errorf("decode scenario event: %w", decodeErr)
	}
	if event.OccurredAt == nil {
		return nil, fmt.Errorf("scenario event %s has no occurred_at", prov.ProviderEventRef)
	}
	attributes, completeErr := completeEntityRefs(event.Attributes, prov.ProviderNamespace, event.EnvironmentScope)
	if completeErr != nil {
		return nil, fmt.Errorf("scenario event %s: %w", prov.ProviderEventRef, completeErr)
	}
	normalized := &ent.NormalizedEvent{
		Provider:            EvaluationProviderName,
		ProviderNamespace:   prov.ProviderNamespace,
		ProviderResourceRef: event.ResourceRef,
		ProviderEventSource: prov.ProviderEventSource,
		ProviderEventRef:    prov.ProviderEventRef,
		Kind:                event.Kind,
		OccurredAt:          event.OccurredAt.UTC(),
		ReceivedAt:          prov.ReceivedAt,
		Attributes:          attributes,
	}
	return ent.NormalizedEvents{normalized}, nil
}

// completeEntityRefs gives every object in the attributes that has a resource_ref and no provider this
// integration's provider and the namespace, so a scenario writes an entity reference by its resource ref alone,
// and adds the environment scope ingestion resolved, when there is one.
func completeEntityRefs(raw json.RawMessage, namespace string, envScope *rez.EventEnvironmentScope) ([]byte, error) {
	var attributes any
	if decodeErr := json.Unmarshal(raw, &attributes); decodeErr != nil {
		return nil, fmt.Errorf("decode attributes: %w", decodeErr)
	}
	if fields, isObject := attributes.(map[string]any); isObject && envScope != nil {
		fields["environment_scope"] = envScope
	}
	var complete func(value any)
	complete = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			if _, isRef := node["resource_ref"]; isRef {
				if provider, _ := node["provider"].(string); provider == "" {
					node["provider"] = EvaluationProviderName
					node["provider_namespace"] = namespace
				}
			}
			for _, child := range node {
				complete(child)
			}
		case []any:
			for _, child := range node {
				complete(child)
			}
		}
	}
	complete(attributes)
	return json.Marshal(attributes)
}
