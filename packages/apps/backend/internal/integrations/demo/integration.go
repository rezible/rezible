package demoprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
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

// staticCapabilities are reported by every installation.
var staticCapabilities = []string{
	"demo_data",
	"event_sync",
	integrations.CapabilityCodeChanges,
	integrations.CapabilityDeployments,
	integrations.CapabilityEnvironments,
}

type Integration struct {
	webhookHandler http.Handler
	environments   rez.EnvironmentResolver
}

func MakeIntegration(provEvents rez.ProviderEventPipelineService, environments rez.EnvironmentResolver) (*Integration, error) {
	i := &Integration{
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

// Capabilities include watch metrics, which the demo's scripted series provide.
func (i *Integration) Capabilities() []string {
	return append(slices.Clone(staticCapabilities), integrations.CapabilityWatchMetrics)
}

func (i *Integration) MaxInstalls() *int {
	return new(1)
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

func (i *Integration) WebhookHandler() http.Handler {
	return i.webhookHandler
}

// NewInstallationConfig accepts the demo's empty configuration. Its target is the one stable demo reference.
func (i *Integration) NewInstallationConfig(c []byte) (rez.IntegrationInstallationConfig, error) {
	return decodeInstallationConfig(c)
}

func decodeInstallationConfig(c []byte) (*InstallationConfig, error) {
	var cfg InstallationConfig
	if decodeErr := json.Unmarshal(c, &cfg); decodeErr != nil {
		return nil, fmt.Errorf("decode demo installation config: %w", decodeErr)
	}
	return &cfg, nil
}

func (i *Integration) ValidateUserSettings(settings []byte) error {
	return nil
}

func (i *Integration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	cfg, cfgErr := decodeInstallationConfig(intg.InstallationConfig)
	if cfgErr != nil {
		return nil, cfgErr
	}
	if targetErr := integrations.CheckSavedTarget(intg, cfg); targetErr != nil {
		return nil, targetErr
	}
	return &InstalledIntegration{intg: intg, config: cfg}, nil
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
	return append(slices.Clone(staticCapabilities), integrations.ConfiguredCapabilities(ii)...)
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

// The demo installation serves http_requests_total series labelled service and status: the Search API's, with
// scripted traffic, an idle standby's, which never receives a request, and a legacy instance's, whose counter
// resets every scrape so each increase is negative. It has no separate error counter.
const (
	demoWatchDatasource  = "demo:search-api-metrics"
	demoRequestMetric    = "http_requests_total"
	demoSearchAPI        = "search-api"
	demoIdleService      = "search-api-standby"
	demoResettingService = "search-api-legacy"
	demoStatusLabel      = "status"
)

var _ integrations.WatchMetricReader = (*InstalledIntegration)(nil)

func demoSearchAPIErrorRatio() schematypes.RequestErrorRatioRead {
	return schematypes.RequestErrorRatioRead{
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
func matchesDemoSearchAPISeries(def schematypes.RequestErrorRatioRead) bool {
	want := demoSearchAPIErrorRatio()
	return def.RequestMetric == want.RequestMetric &&
		slices.Equal(def.ServiceMatchers, want.ServiceMatchers) &&
		def.Errors.Kind == want.Errors.Kind &&
		slices.Equal(def.Errors.ErrorMatchers, want.Errors.ErrorMatchers)
}

// demoMatchedService is the demo service whose request series the definition's request selector matches, if any.
func demoMatchedService(def schematypes.RequestErrorRatioRead) (string, bool) {
	if def.RequestMetric != demoRequestMetric || len(def.ServiceMatchers) != 1 {
		return "", false
	}
	matcher := def.ServiceMatchers[0]
	if matcher.Label != "service" || matcher.Op != schematypes.WatchMatcherOpEq {
		return "", false
	}
	switch matcher.Value {
	case demoSearchAPI, demoIdleService, demoResettingService:
	default:
		return "", false
	}
	return matcher.Value, true
}

// demoErrorCheck is why the definition's errors cannot be read from the demo series, as a verification failure and
// its detail; empty when they can.
func demoErrorCheck(def schematypes.RequestErrorRatioRead) (schematypes.WatchVerificationFailure, string) {
	if def.Errors.Kind == schematypes.WatchErrorSeparateCounter {
		return schematypes.WatchVerificationUnknownErrorMetric, def.Errors.ErrorMetric
	}
	labels := make([]string, len(def.Errors.ErrorMatchers))
	carried := true
	for i, matcher := range def.Errors.ErrorMatchers {
		labels[i] = matcher.Label
		carried = carried && matcher.Label == demoStatusLabel
	}
	if !carried {
		return schematypes.WatchVerificationErrorLabelAbsent, strings.Join(labels, ", ")
	}
	return "", ""
}

// demoBucketCounts is one bucket's counts of the service's series: the Search API's scripted counts, with errors
// only for its 5xx status matcher, none for the idle standby, and a negative request count for the legacy instance.
func demoBucketCounts(def schematypes.RequestErrorRatioRead, service string, installedAt, bucketStart time.Time) (float64, float64) {
	switch service {
	case demoIdleService:
		return 0, 0
	case demoResettingService:
		return -1, 0
	}
	requests, errors := demoSearchAPIBucketCounts(installedAt, bucketStart)
	if !slices.Equal(def.Errors.ErrorMatchers, demoSearchAPIErrorRatio().Errors.ErrorMatchers) {
		errors = 0
	}
	return requests, errors
}

// demoValidCount reports whether a count can be one: finite and not negative.
func demoValidCount(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}

// demoQueries are the request and error queries of the definition over buckets, as the demo records them.
func demoQueries(def schematypes.RequestErrorRatioRead) (string, string) {
	selector := func(metric string, matchers []schematypes.WatchLabelMatcher) string {
		parts := make([]string, 0, len(matchers))
		for _, matcher := range matchers {
			op := "="
			if matcher.Op == schematypes.WatchMatcherOpRegex {
				op = "=~"
			}
			parts = append(parts, matcher.Label+op+strconv.Quote(matcher.Value))
		}
		return "sum(increase(" + metric + "{" + strings.Join(parts, ", ") + "}[5m]))"
	}
	requestQuery := selector(def.RequestMetric, def.ServiceMatchers)
	if def.Errors.Kind == schematypes.WatchErrorSeparateCounter {
		return requestQuery, selector(def.Errors.ErrorMetric, def.ServiceMatchers)
	}
	return requestQuery, selector(def.RequestMetric, append(slices.Clone(def.ServiceMatchers), def.Errors.ErrorMatchers...))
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

// VerifyWatchMetric checks the definition against the demo series as Grafana checks it against Prometheus: no
// matched series fails, and matched series without requests are zero traffic, checked like any other.
func (ii *InstalledIntegration) VerifyWatchMetric(_ context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	result := schematypes.WatchVerification{
		CheckedAt:  params.End,
		Datasource: demoWatchDatasource,
	}
	service, matched := demoMatchedService(params.Definition)
	if !matched {
		result.Failure = schematypes.WatchVerificationNoRequestSeries
		return &integrations.WatchMetricVerification{Result: result}, nil
	}

	// The service's one request series, with an instance label a sample drops, as Grafana's would.
	series := map[string]string{"service": service, demoStatusLabel: "200", "instance": service + "-0"}
	sample := integrations.SampleSeriesLabels(params.Definition, []map[string]string{series})

	windowStart := params.End.Add(-watches.VerificationWindow)
	var requests, errors float64
	for start := windowStart; start.Before(params.End); start = start.Add(watches.BucketSize) {
		bucketRequests, bucketErrors := demoBucketCounts(params.Definition, service, ii.intg.CreatedAt, start)
		requests += bucketRequests
		errors += bucketErrors
	}
	requestQuery, errorQuery := demoQueries(params.Definition)
	reads := []integrations.ReadRecord{{Query: requestQuery, Start: windowStart, End: params.End}}
	// As in Grafana, an invalid request sample fails before the series are counted.
	if !demoValidCount(requests) {
		result.Failure = schematypes.WatchVerificationInvalidSamples
		return &integrations.WatchMetricVerification{Result: result, SeriesSample: sample, Reads: reads}, nil
	}
	result.SeriesCount = 1
	result.Requests = requests
	if failure, detail := demoErrorCheck(params.Definition); failure != "" {
		result.Failure, result.FailureDetail = failure, detail
		return &integrations.WatchMetricVerification{Result: result, SeriesSample: sample, Reads: reads}, nil
	}
	result.Errors = errors
	reads = append(reads, integrations.ReadRecord{Query: errorQuery, Start: windowStart, End: params.End})
	return &integrations.WatchMetricVerification{Result: result, SeriesSample: sample, Reads: reads}, nil
}

func (ii *InstalledIntegration) ReadWatchBuckets(_ context.Context, params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	if params.Datasource != demoWatchDatasource {
		return nil, integrations.ErrWatchDatasourceChanged
	}

	requestQuery, errorQuery := demoQueries(params.Definition)
	result := &integrations.WatchBucketReadResult{
		RequestRead: &integrations.ReadRecord{Query: requestQuery, Start: params.Start, End: params.End},
		ErrorRead:   &integrations.ReadRecord{Query: errorQuery, Start: params.Start, End: params.End},
	}
	service, matched := demoMatchedService(params.Definition)
	for start := params.Start; start.Before(params.End); start = start.Add(watches.BucketSize) {
		bucket := integrations.WatchBucketCounts{
			Start: start,
			End:   start.Add(watches.BucketSize),
		}
		requests, errors := demoBucketCounts(params.Definition, service, ii.intg.CreatedAt, start)
		switch {
		case !matched:
			bucket.Missing = true
		case !demoValidCount(requests) || !demoValidCount(errors):
			bucket.Invalid = true
		default:
			bucket.Requests, bucket.Errors = requests, errors
		}
		result.Buckets = append(result.Buckets, bucket)
	}
	return result, nil
}
