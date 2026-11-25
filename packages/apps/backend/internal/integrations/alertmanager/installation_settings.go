package alertmanager

import (
	"encoding/json"
	"fmt"
	"strings"

	mapset "github.com/deckarep/golang-set/v2"

	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
)

const (
	settingServiceLabels     = "service_labels"
	settingEnvironmentLabels = "environment_labels"
	settingSegmentLabels     = "segment_labels"
)

var (
	// defaultServiceLabels may name a service when the installation has no service_labels setting. `job` is
	// deliberately absent: in Prometheus it usually names a scrape job, not a service.
	defaultServiceLabels = []string{"service", "service_name", "app", "app_kubernetes_io_name"}
	// defaultEnvironmentLabels may name an alert's environment when the installation has no
	// environment_labels setting.
	defaultEnvironmentLabels = []string{"environment", "env"}
)

type installationSettings struct {
	// serviceLabels are tried in order; the first value that normalizes to a nonempty name wins. Empty
	// disables service attachment.
	serviceLabels []string
	// environmentLabels are tried in order; the first nonempty value wins. Empty reads no environment.
	environmentLabels []string
	// segmentLabels are the alert's segment candidates in order, finest first; each nonempty value is one.
	// Empty by default, so an installation states segments only when it chooses labels that name them.
	segmentLabels []string
}

// storedSettings are the settings as an admin stores them; a nil field is an absent setting.
type storedSettings struct {
	ServiceLabels     json.RawMessage `json:"service_labels"`
	EnvironmentLabels json.RawMessage `json:"environment_labels"`
	SegmentLabels     json.RawMessage `json:"segment_labels"`
}

// parseInstallationSettings parses an installation's settings from their source.
func parseInstallationSettings(settings []byte, source integrations.SettingsSource) (*installationSettings, error) {
	stored, decodeErr := integrations.DecodeUserSettings[storedSettings](settings, source)
	if decodeErr != nil {
		return nil, decodeErr
	}
	return stored.parse()
}

func (stored *storedSettings) parse() (*installationSettings, error) {
	serviceLabels, serviceErr := parseLabelNames(settingServiceLabels, stored.ServiceLabels, defaultServiceLabels)
	if serviceErr != nil {
		return nil, serviceErr
	}
	environmentLabels, environmentErr := parseLabelNames(settingEnvironmentLabels, stored.EnvironmentLabels, defaultEnvironmentLabels)
	if environmentErr != nil {
		return nil, environmentErr
	}
	segmentLabels, segmentErr := parseLabelNames(settingSegmentLabels, stored.SegmentLabels, []string{})
	if segmentErr != nil {
		return nil, segmentErr
	}
	settings := &installationSettings{
		serviceLabels:     serviceLabels,
		environmentLabels: environmentLabels,
		segmentLabels:     segmentLabels,
	}
	return settings, nil
}

// parseLabelNames parses a setting that lists label names, returning defaults when it is absent.
func parseLabelNames(setting string, raw json.RawMessage, defaults []string) ([]string, error) {
	if raw == nil {
		return defaults, nil
	}
	var labels []string
	if unmarshalErr := json.Unmarshal(raw, &labels); unmarshalErr != nil || labels == nil {
		return nil, fmt.Errorf("%w: %s must be a list of label names", errs.ErrInvalidInput, setting)
	}
	seen := mapset.NewThreadUnsafeSet[string]()
	for i, label := range labels {
		if strings.TrimSpace(label) == "" {
			return nil, fmt.Errorf("%w: %s[%d] must not be empty", errs.ErrInvalidInput, setting, i)
		}
		if !seen.Add(label) {
			return nil, fmt.Errorf("%w: %s contains %q more than once", errs.ErrInvalidInput, setting, label)
		}
	}
	return labels, nil
}
