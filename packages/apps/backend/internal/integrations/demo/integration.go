package demoprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/watches"
)

const (
	integrationName = "demo"
	ProviderName    = "demo"
)

var capabilities = []string{
	"demo_data",
	"event_sync",
	integrations.CapabilityCodeChanges,
	integrations.CapabilityEnvironments,
	integrations.CapabilityWatchMetrics,
}

type Integration struct {
	available      bool
	webhookHandler http.Handler
	environments   rez.EnvironmentResolver
}

func MakeIntegration(cfg rez.Config, provEvents rez.ProviderEventPipelineService, environments rez.EnvironmentResolver) (*Integration, error) {
	i := &Integration{
		available:      cfg.App.DebugMode,
		webhookHandler: newWebhookHandler(provEvents),
		environments:   environments,
	}

	return i, nil
}

func (i *Integration) Name() string {
	return integrationName
}

func (i *Integration) DisplayName() string {
	return "Demo Data Provider"
}

func (i *Integration) Description() string {
	return "Provides demo data for testing purposes"
}

func (i *Integration) Provider() string {
	return ProviderName
}

func (i *Integration) Capabilities() []string {
	return capabilities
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

func (i *Integration) WebhookHandler() http.Handler {
	return i.webhookHandler
}

func (i *Integration) ValidateInstallationConfig(c []byte) (rez.IntegrationInstallationConfig, error) {
	var cfg InstallationConfig
	return &cfg, json.Unmarshal(c, &cfg)
}

func (i *Integration) ValidateUserSettings(settings []byte) error {
	return nil
}

func (i *Integration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	return &InstalledIntegration{intg: intg}, nil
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
	return capabilities
}

type InstallationConfig struct{}

func (i *InstallationConfig) Encode() ([]byte, error) {
	return json.Marshal(i)
}

func (i *InstallationConfig) InstallationTargetRef() rez.ProviderResourceRef {
	return rez.ProviderResourceRef{
		Provider:          ProviderName,
		ProviderNamespace: integrationName,
		ResourceRef:       "demo",
	}
}

const (
	demoWatchDatasource       = "demo:search-api-metrics"
	demoSearchAPIRequestQuery = `sum(increase(http_requests_total{service="search-api"}[5m]))`
	demoSearchAPIErrorQuery   = `sum(increase(http_requests_total{service="search-api", status=~"5.."}[5m]))`
)

var _ integrations.WatchMetricReader = (*InstalledIntegration)(nil)

func demoSearchAPIErrorRatio() schematypes.WatchErrorRatioRead {
	return schematypes.WatchErrorRatioRead{
		RequestMetric: "http_requests_total",
		ServiceMatchers: []schematypes.WatchLabelMatcher{
			{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: "search-api"},
		},
		Errors: schematypes.WatchErrorDefinition{
			Kind: schematypes.WatchErrorLabelMatch,
			ErrorMatchers: []schematypes.WatchLabelMatcher{
				{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."},
			},
		},
	}
}

// matchesDemoSearchAPISeries reports whether the definition reads the scripted Search API series. The error
// metric is not compared, since label-match errors do not read it.
func matchesDemoSearchAPISeries(def schematypes.WatchErrorRatioRead) bool {
	want := demoSearchAPIErrorRatio()
	return def.RequestMetric == want.RequestMetric &&
		slices.Equal(def.ServiceMatchers, want.ServiceMatchers) &&
		def.Errors.Kind == want.Errors.Kind &&
		slices.Equal(def.Errors.ErrorMatchers, want.Errors.ErrorMatchers)
}

// demoSearchAPIBucketCounts returns scripted request and error counts for one 5-minute Search API bucket
// relative to the demo integration's installation time. Baseline and post-spike buckets hold a 0.5% error
// rate; the four buckets after rollout finish rise to 3.0%–4.5% so the watch confirms a regression.
func demoSearchAPIBucketCounts(installedAt, bucketStart time.Time) (requests float64, errors float64) {
	schedule := demoSearchAPIRolloutSchedule(installedAt)
	requests = 1200
	switch {
	case bucketStart.Before(schedule.startedAt):
		return requests, 6
	case bucketStart.Before(schedule.finishedAt):
		return requests, 9
	case bucketStart.Before(schedule.finishedAt.Add(5 * time.Minute)):
		return requests, 42
	case bucketStart.Before(schedule.finishedAt.Add(10 * time.Minute)):
		return requests, 54
	case bucketStart.Before(schedule.finishedAt.Add(15 * time.Minute)):
		return requests, 48
	case bucketStart.Before(schedule.finishedAt.Add(20 * time.Minute)):
		return requests, 36
	case bucketStart.Before(schedule.finishedAt.Add(25 * time.Minute)):
		return requests, 15
	default:
		return requests, 6
	}
}

func (ii *InstalledIntegration) WatchDatasource() (string, error) {
	return demoWatchDatasource, nil
}

func (ii *InstalledIntegration) VerifyWatchMetric(_ context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	result := schematypes.WatchVerification{
		CheckedAt:  params.End,
		Datasource: demoWatchDatasource,
	}
	if !matchesDemoSearchAPISeries(params.Definition) {
		result.Failure = schematypes.WatchVerificationNoRequestSeries
		return &integrations.WatchMetricVerification{Result: result}, nil
	}

	windowStart := params.End.Add(-watches.VerificationWindow)
	var requests, errors float64
	for start := windowStart; start.Before(params.End); start = start.Add(watches.BucketSize) {
		bucketRequests, bucketErrors := demoSearchAPIBucketCounts(ii.intg.CreatedAt, start)
		requests += bucketRequests
		errors += bucketErrors
	}
	result.SeriesCount = 1
	result.Requests = requests
	result.Errors = errors
	reads := []integrations.ReadRecord{
		{Query: demoSearchAPIRequestQuery, Start: windowStart, End: params.End},
		{Query: demoSearchAPIErrorQuery, Start: windowStart, End: params.End},
	}
	return &integrations.WatchMetricVerification{Result: result, Reads: reads}, nil
}

func (ii *InstalledIntegration) ReadWatchBuckets(_ context.Context, params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	if params.Datasource != demoWatchDatasource {
		return nil, integrations.ErrWatchDatasourceChanged
	}

	result := &integrations.WatchBucketReadResult{
		RequestRead: &integrations.ReadRecord{Query: demoSearchAPIRequestQuery, Start: params.Start, End: params.End},
		ErrorRead:   &integrations.ReadRecord{Query: demoSearchAPIErrorQuery, Start: params.Start, End: params.End},
	}
	matched := matchesDemoSearchAPISeries(params.Definition)
	for start := params.Start; start.Before(params.End); start = start.Add(watches.BucketSize) {
		bucket := integrations.WatchBucketCounts{
			Start: start,
			End:   start.Add(watches.BucketSize),
		}
		if !matched {
			bucket.Missing = true
		} else {
			bucket.Requests, bucket.Errors = demoSearchAPIBucketCounts(ii.intg.CreatedAt, start)
		}
		result.Buckets = append(result.Buckets, bucket)
	}
	return result, nil
}
