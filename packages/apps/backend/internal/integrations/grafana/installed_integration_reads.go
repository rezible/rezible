package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/watches"
)

var (
	errNoLogsDataSource    = errors.New("no logs data source configured")
	errNoMetricsDataSource = errors.New("no metrics data source configured")
)

var (
	_ integrations.LogQuerier    = (*InstalledIntegration)(nil)
	_ integrations.MetricQuerier = (*InstalledIntegration)(nil)
)

func (ii *InstalledIntegration) logsDataSource() (dataSource, error) {
	if ii.settings.LogsDataSourceUID == "" {
		return dataSource{}, errNoLogsDataSource
	}
	return dataSource{kind: "loki", uid: ii.settings.LogsDataSourceUID}, nil
}

func (ii *InstalledIntegration) CheckLogsAvailable() error {
	_, dsErr := ii.logsDataSource()
	return dsErr
}

func (ii *InstalledIntegration) LogServiceName(service integrations.LogService) integrations.LogServiceName {
	return ii.settings.logServiceName(service)
}

func (ii *InstalledIntegration) metricsDataSource() (dataSource, error) {
	if ii.settings.MetricsDataSourceUID == "" {
		return dataSource{}, errNoMetricsDataSource
	}
	return dataSource{kind: "prometheus", uid: ii.settings.MetricsDataSourceUID}, nil
}

func (ii *InstalledIntegration) CheckMetricsAvailable() error {
	_, dsErr := ii.metricsDataSource()
	return dsErr
}

func (ii *InstalledIntegration) SearchLogs(ctx context.Context, params integrations.LogSearchParams) (*integrations.LogSearchResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	ds, dsErr := ii.logsDataSource()
	if dsErr != nil {
		return nil, dsErr
	}
	limit := params.EffectiveLimit()
	service := ii.LogServiceName(params.Service)
	query := ii.settings.logSelector(service.Value, params.Contains)
	values := url.Values{
		"query":     {query},
		"start":     {formatTime(params.Start)},
		"end":       {formatTime(params.End)},
		"limit":     {strconv.Itoa(limit)},
		"direction": {"backward"},
	}
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         query,
		Start:         params.Start,
		End:           params.End,
		RanAt:         ii.clock.Now(),
		ExploreURL:    ii.client.exploreURL(ds, query, params.Start, params.End),
	}

	var lines []integrations.LogLine
	searchErr := measureRead(ctx, "search_logs", func(ctx context.Context) (int, error) {
		var data queryData
		if getErr := ii.client.get(ctx, ds, "/loki/api/v1/query_range", values, &data); getErr != nil {
			return 0, fmt.Errorf("search logs: %w", getErr)
		}
		var streams []lokiStream
		if decodeErr := data.decode("streams", &streams); decodeErr != nil {
			return 0, fmt.Errorf("search logs: %w", decodeErr)
		}
		lines, read.Limits = mergeLogStreams(streams, limit)
		return len(lines), nil
	})
	if searchErr != nil {
		return nil, searchErr
	}
	return &integrations.LogSearchResult{Service: service, Lines: lines, Read: read}, nil
}

// mergeLogStreams merges lines across streams, newest first, keeping at most limit lines.
func mergeLogStreams(streams []lokiStream, limit int) ([]integrations.LogLine, []string) {
	lines := make([]integrations.LogLine, 0)
	for _, stream := range streams {
		for _, entry := range stream.Values {
			line := integrations.LogLine{
				Time:   entry.time,
				Line:   entry.line,
				Labels: stream.Stream,
			}
			lines = append(lines, line)
		}
	}
	sort.SliceStable(lines, func(a, b int) bool {
		return lines[a].Time.After(lines[b].Time)
	})

	var limits []string
	if len(lines) >= limit {
		lines = lines[:limit]
		limits = append(limits, fmt.Sprintf("reached the limit of %d lines; more may exist", limit))
	}
	truncated := 0
	for i := range lines {
		runes := []rune(lines[i].Line)
		if len(runes) > integrations.MaxLogLineLength {
			lines[i].Line = string(runes[:integrations.MaxLogLineLength])
			truncated++
		}
	}
	if truncated > 0 {
		limits = append(limits, fmt.Sprintf("truncated %d lines longer than %d characters", truncated, integrations.MaxLogLineLength))
	}
	return lines, limits
}

func (ii *InstalledIntegration) CountLogs(ctx context.Context, params integrations.LogCountParams) (*integrations.LogCountResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	ds, dsErr := ii.logsDataSource()
	if dsErr != nil {
		return nil, dsErr
	}
	step, stepLimit := integrations.ReadStep(params.Start, params.End, params.Step)
	service := ii.LogServiceName(params.Service)
	selector := ii.settings.logSelector(service.Value, params.Contains)
	query := fmt.Sprintf("sum(count_over_time(%s [%s]))", selector, formatDuration(step))
	values := url.Values{
		"query": {query},
		"start": {formatTime(params.Start)},
		"end":   {formatTime(params.End)},
		"step":  {formatStep(step)},
	}
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         query,
		Start:         params.Start,
		End:           params.End,
		Step:          step,
		RanAt:         ii.clock.Now(),
		ExploreURL:    ii.client.exploreURL(ds, query, params.Start, params.End),
	}
	if stepLimit != "" {
		read.Limits = append(read.Limits, stepLimit)
	}

	// The sum is a single series, absent when no line matched.
	points := make([]integrations.MetricPoint, 0)
	countErr := measureRead(ctx, "count_logs", func(ctx context.Context) (int, error) {
		var data queryData
		if getErr := ii.client.get(ctx, ds, "/loki/api/v1/query_range", values, &data); getErr != nil {
			return 0, fmt.Errorf("count logs: %w", getErr)
		}
		var series []matrixSeries
		if decodeErr := data.decode("matrix", &series); decodeErr != nil {
			return 0, fmt.Errorf("count logs: %w", decodeErr)
		}
		if len(series) > 0 {
			points = series[0].points()
		}
		return len(points), nil
	})
	if countErr != nil {
		return nil, countErr
	}
	return &integrations.LogCountResult{Service: service, Points: points, Read: read}, nil
}

func (ii *InstalledIntegration) ListMetricNames(ctx context.Context, params integrations.MetricNamesParams) (*integrations.MetricNamesResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	ds, dsErr := ii.metricsDataSource()
	if dsErr != nil {
		return nil, dsErr
	}
	selector := ii.settings.metricSelector(params.Service)
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         selector,
		Start:         params.Start,
		End:           params.End,
		RanAt:         ii.clock.Now(),
	}

	var names []string
	listErr := measureRead(ctx, "list_metric_names", func(ctx context.Context) (int, error) {
		var namesErr error
		names, namesErr = ii.listMetricNames(ctx, ds, selector, params.Start, params.End)
		if namesErr != nil {
			return 0, fmt.Errorf("list metric names: %w", namesErr)
		}
		slices.Sort(names)
		if len(names) > integrations.MaxMetricNames {
			read.Limits = append(read.Limits, fmt.Sprintf("kept the first %d of %d metric names, sorted by name", integrations.MaxMetricNames, len(names)))
			names = names[:integrations.MaxMetricNames]
		}
		return len(names), nil
	})
	if listErr != nil {
		return nil, listErr
	}
	return &integrations.MetricNamesResult{Names: names, Read: read}, nil
}

func (ii *InstalledIntegration) QueryMetricRange(ctx context.Context, params integrations.MetricRangeParams) (*integrations.MetricRangeResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	ds, dsErr := ii.metricsDataSource()
	if dsErr != nil {
		return nil, dsErr
	}
	step, stepLimit := integrations.ReadStep(params.Start, params.End, params.Step)
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         params.Query,
		Start:         params.Start,
		End:           params.End,
		Step:          step,
		RanAt:         ii.clock.Now(),
		ExploreURL:    ii.client.exploreURL(ds, params.Query, params.Start, params.End),
	}
	if stepLimit != "" {
		read.Limits = append(read.Limits, stepLimit)
	}

	var series []integrations.MetricSeries
	queryErr := measureRead(ctx, "query_metric_range", func(ctx context.Context) (int, error) {
		matrix, rangeErr := ii.queryRange(ctx, ds, params.Query, params.Start, params.End, step)
		if rangeErr != nil {
			return 0, fmt.Errorf("query metric range: %w", rangeErr)
		}

		keptFirst := func(s matrixSeries) bool {
			return slices.ContainsFunc(params.KeepFirst, func(labels map[string]string) bool {
				return integrations.SeriesMatches(s.Metric, labels)
			})
		}
		slices.SortFunc(matrix, func(a, b matrixSeries) int {
			if first := keptFirst(a); first != keptFirst(b) {
				if first {
					return -1
				}
				return 1
			}
			return strings.Compare(a.labelSet(), b.labelSet())
		})
		if len(matrix) > integrations.MaxMetricSeries {
			order := "ordered by labels"
			if len(params.KeepFirst) > 0 {
				order = "matching series first, then ordered by labels"
			}
			read.Limits = append(read.Limits, fmt.Sprintf("kept the first %d of %d series, %s", integrations.MaxMetricSeries, len(matrix), order))
			matrix = matrix[:integrations.MaxMetricSeries]
		}
		series = make([]integrations.MetricSeries, len(matrix))
		points := 0
		for i, s := range matrix {
			series[i] = integrations.MetricSeries{Labels: s.Metric, Points: s.points()}
			points += len(s.Values)
		}
		return points, nil
	})
	if queryErr != nil {
		return &integrations.MetricRangeResult{Read: read}, queryErr
	}
	return &integrations.MetricRangeResult{Series: series, Read: read}, nil
}

// queryRange runs a Prometheus range query, evaluated every step from start to end.
func (ii *InstalledIntegration) queryRange(ctx context.Context, ds dataSource, query string, start, end time.Time, step time.Duration) ([]matrixSeries, error) {
	values := url.Values{
		"query": {query},
		"start": {formatTime(start)},
		"end":   {formatTime(end)},
		"step":  {formatStep(step)},
	}
	var data queryData
	if getErr := ii.client.get(ctx, ds, "/api/v1/query_range", values, &data); getErr != nil {
		return nil, getErr
	}
	var matrix []matrixSeries
	if decodeErr := data.decode("matrix", &matrix); decodeErr != nil {
		return nil, decodeErr
	}
	return matrix, nil
}

// listMetricNames lists the names of the metrics with series matching the selector between start and end.
func (ii *InstalledIntegration) listMetricNames(ctx context.Context, ds dataSource, selector string, start, end time.Time) ([]string, error) {
	values := url.Values{
		"match[]": {selector},
		"start":   {formatTime(start)},
		"end":     {formatTime(end)},
	}
	var names []string
	if getErr := ii.client.get(ctx, ds, "/api/v1/label/__name__/values", values, &names); getErr != nil {
		return nil, getErr
	}
	return names, nil
}

// rulesData is the data of a Prometheus rules response.
type rulesData struct {
	Groups []struct {
		Rules []struct {
			Name  string `json:"name"`
			Query string `json:"query"`
			Type  string `json:"type"`
		} `json:"rules"`
	} `json:"groups"`
}

func (ii *InstalledIntegration) ListAlertingRules(ctx context.Context, alertName string) ([]integrations.AlertingRule, error) {
	ds, dsErr := ii.metricsDataSource()
	if dsErr != nil {
		return nil, dsErr
	}
	values := url.Values{
		"type":        {"alert"},
		"rule_name[]": {alertName},
	}
	var rules []integrations.AlertingRule
	listErr := measureRead(ctx, "list_alerting_rules", func(ctx context.Context) (int, error) {
		var data rulesData
		if getErr := ii.client.get(ctx, ds, "/api/v1/rules", values, &data); getErr != nil {
			return 0, fmt.Errorf("list alerting rules: %w", getErr)
		}
		for _, group := range data.Groups {
			for _, rule := range group.Rules {
				if rule.Type == "alerting" {
					rules = append(rules, integrations.AlertingRule{Name: rule.Name, Query: rule.Query})
				}
			}
		}
		return len(rules), nil
	})
	if listErr != nil {
		return nil, listErr
	}
	return rules, nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// formatStep formats a whole-second step as the seconds both APIs accept.
func formatStep(step time.Duration) string {
	return strconv.FormatInt(int64(step/time.Second), 10)
}

// formatDuration formats a whole-second step as a LogQL range duration.
func formatDuration(step time.Duration) string {
	return formatStep(step) + "s"
}

// queryData is the data of a Loki or Prometheus query response.
type queryData struct {
	ResultType string          `json:"resultType"`
	Result     json.RawMessage `json:"result"`
}

func (d queryData) decode(resultType string, result any) error {
	if d.ResultType != resultType {
		return fmt.Errorf("expected a %s result, got %q", resultType, d.ResultType)
	}
	if decodeErr := json.Unmarshal(d.Result, result); decodeErr != nil {
		return fmt.Errorf("decode %s result: %w", resultType, decodeErr)
	}
	return nil
}

type lokiStream struct {
	Stream map[string]string `json:"stream"`
	Values []lokiEntry       `json:"values"`
}

// lokiEntry is a `[nanoseconds, line]` pair. Later elements, such as structured metadata, are ignored.
type lokiEntry struct {
	time time.Time
	line string
}

func (e *lokiEntry) UnmarshalJSON(raw []byte) error {
	var parts []json.RawMessage
	if decodeErr := json.Unmarshal(raw, &parts); decodeErr != nil {
		return decodeErr
	}
	if len(parts) < 2 {
		return fmt.Errorf("log entry has %d elements", len(parts))
	}
	var timestamp string
	if decodeErr := json.Unmarshal(parts[0], &timestamp); decodeErr != nil {
		return fmt.Errorf("log entry time: %w", decodeErr)
	}
	nanos, parseErr := strconv.ParseInt(timestamp, 10, 64)
	if parseErr != nil {
		return fmt.Errorf("log entry time: %w", parseErr)
	}
	if decodeErr := json.Unmarshal(parts[1], &e.line); decodeErr != nil {
		return fmt.Errorf("log entry line: %w", decodeErr)
	}
	e.time = time.Unix(0, nanos).UTC()
	return nil
}

type matrixSeries struct {
	Metric map[string]string `json:"metric"`
	Values []matrixSample    `json:"values"`
}

// labelSet is the series' labels in a stable order, for sorting.
func (s matrixSeries) labelSet() string {
	names := make([]string, 0, len(s.Metric))
	for name := range s.Metric {
		names = append(names, name)
	}
	slices.Sort(names)
	pairs := make([]string, len(names))
	for i, name := range names {
		pairs[i] = name + "=" + strconv.Quote(s.Metric[name])
	}
	return "{" + strings.Join(pairs, ", ") + "}"
}

func (s matrixSeries) points() []integrations.MetricPoint {
	points := make([]integrations.MetricPoint, len(s.Values))
	for i, sample := range s.Values {
		points[i] = integrations.MetricPoint(sample)
	}
	return points
}

// matrixSample is a `[unix seconds, "value"]` pair.
type matrixSample integrations.MetricPoint

func (p *matrixSample) UnmarshalJSON(raw []byte) error {
	var parts []json.RawMessage
	if decodeErr := json.Unmarshal(raw, &parts); decodeErr != nil {
		return decodeErr
	}
	if len(parts) != 2 {
		return fmt.Errorf("sample has %d elements", len(parts))
	}
	var seconds float64
	if decodeErr := json.Unmarshal(parts[0], &seconds); decodeErr != nil {
		return fmt.Errorf("sample time: %w", decodeErr)
	}
	var value string
	if decodeErr := json.Unmarshal(parts[1], &value); decodeErr != nil {
		return fmt.Errorf("sample value: %w", decodeErr)
	}
	parsed, parseErr := strconv.ParseFloat(value, 64)
	if parseErr != nil {
		return fmt.Errorf("sample value: %w", parseErr)
	}
	p.Time = time.UnixMilli(int64(math.Round(seconds * 1000))).UTC()
	p.Value = parsed
	return nil
}

// vectorSample is one series of an instant query result.
type vectorSample struct {
	Metric map[string]string
	Value  float64
}

func (s *vectorSample) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Metric map[string]string `json:"metric"`
		Value  matrixSample      `json:"value"`
	}
	if decodeErr := json.Unmarshal(raw, &wire); decodeErr != nil {
		return decodeErr
	}
	s.Metric = wire.Metric
	s.Value = wire.Value.Value
	return nil
}

var _ integrations.WatchMetricReader = (*InstalledIntegration)(nil)

// watchQueries builds a watch metric definition's PromQL. Every value is quoted, so no field of the definition
// can add to the query.
type watchQueries struct {
	definition schematypes.RequestErrorRatioRead
}

// selector selects the metric's series with the service matchers and the extra matchers.
func (q watchQueries) selector(metric string, extra []schematypes.WatchLabelMatcher) string {
	matchers := make([]string, 0, len(q.definition.ServiceMatchers)+len(extra))
	for _, group := range [][]schematypes.WatchLabelMatcher{q.definition.ServiceMatchers, extra} {
		for _, matcher := range group {
			op := "="
			if matcher.Op == schematypes.WatchMatcherOpRegex {
				op = "=~"
			}
			matchers = append(matchers, matcher.Label+op+strconv.Quote(matcher.Value))
		}
	}
	return metric + "{" + strings.Join(matchers, ", ") + "}"
}

// requestSelector selects the request series.
func (q watchQueries) requestSelector() string {
	return q.selector(q.definition.RequestMetric, nil)
}

// errorSelector selects the error series: the request series that match the error matchers, or the error counter
// with the service matchers.
func (q watchQueries) errorSelector() string {
	if q.definition.Errors.Kind == schematypes.WatchErrorSeparateCounter {
		return q.selector(q.definition.Errors.ErrorMetric, nil)
	}
	return q.selector(q.definition.RequestMetric, q.definition.Errors.ErrorMatchers)
}

// increase is the total increase of the selected series over the window ending at each evaluation time.
func (q watchQueries) increase(selector string, window time.Duration) string {
	return fmt.Sprintf("sum(increase(%s[%s]))", selector, formatPromDuration(window))
}

// formatPromDuration formats a whole-minute window as a PromQL duration.
func formatPromDuration(window time.Duration) string {
	return strconv.FormatInt(int64(window/time.Minute), 10) + "m"
}

// WatchDatasource is the metrics data source's UID, which changes whenever the installation's settings name
// another data source.
func (ii *InstalledIntegration) WatchDatasource() (string, error) {
	ds, dsErr := ii.metricsDataSource()
	if dsErr != nil {
		return "", dsErr
	}
	return watchDatasourceKey(ds), nil
}

// watchDatasourceKey names the data source a watch's verification and reads are bound to.
func watchDatasourceKey(ds dataSource) string {
	return ds.kind + ":" + ds.uid
}

// readFailureReason is the safe reason a read failed: the provider's message, the query and the URL stay in the
// error, for logs.
func readFailureReason(readErr error) integrations.WatchReadFailureReason {
	var status *statusError
	switch {
	case errors.Is(readErr, errReadTimeout):
		return integrations.WatchReadTimeout
	case errors.Is(readErr, integrations.ErrResponseTooLarge):
		return integrations.WatchReadResponseTooLarge
	case errors.As(readErr, &status):
		return integrations.WatchReadRejected
	default:
		return integrations.WatchReadUnavailable
	}
}

// validCount reports whether a count the provider returned can be one: finite and not negative.
func validCount(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}

func (ii *InstalledIntegration) VerifyWatchMetric(ctx context.Context, params integrations.WatchMetricVerifyParams) (*integrations.WatchMetricVerification, error) {
	// Label names are written into the query unquoted, so the definition is checked here too.
	if validateErr := validateWatchDefinition(params.Definition); validateErr != nil {
		return nil, validateErr
	}
	ds, dsErr := ii.metricsDataSource()
	if dsErr != nil {
		return nil, dsErr
	}
	queries := watchQueries{definition: params.Definition}
	start := params.End.Add(-watches.VerificationWindow)
	verification := &integrations.WatchMetricVerification{
		Result: schematypes.WatchVerification{CheckedAt: ii.clock.Now(), Datasource: watchDatasourceKey(ds)},
	}
	fail := func(failure schematypes.WatchVerificationFailure, detail string) (*integrations.WatchMetricVerification, error) {
		verification.Result.Failure = failure
		verification.Result.FailureDetail = detail
		return verification, nil
	}
	failRead := func(readErr error) (*integrations.WatchMetricVerification, error) {
		verification.ReadErr = readErr
		return fail(schematypes.WatchVerificationReadFailed, string(readFailureReason(readErr)))
	}

	// The request series are read unsummed, so they can be counted and their labels checked.
	requestQuery := fmt.Sprintf("increase(%s[%s])", queries.requestSelector(), formatPromDuration(watches.VerificationWindow))
	requestSeries, requestRead, requestErr := ii.queryInstant(ctx, ds, "verify_watch_requests", requestQuery, start, params.End)
	verification.Reads = append(verification.Reads, requestRead)
	if requestErr != nil {
		return failRead(requestErr)
	}
	seriesLabels := make([]map[string]string, len(requestSeries))
	for i, series := range requestSeries {
		seriesLabels[i] = series.Metric
	}
	verification.SeriesSample = integrations.SampleSeriesLabels(params.Definition, seriesLabels)
	// The total is assigned only once it is valid, so a failed result always serializes.
	var requests float64
	for _, series := range requestSeries {
		if !validCount(series.Value) {
			return fail(schematypes.WatchVerificationInvalidSamples, "")
		}
		requests += series.Value
	}
	if !validCount(requests) {
		return fail(schematypes.WatchVerificationInvalidSamples, "")
	}
	verification.Result.Requests = requests
	verification.Result.SeriesCount = len(requestSeries)
	// Matched series without requests in the hour are zero traffic, not missing series: the checks below still run.
	if len(requestSeries) == 0 {
		return fail(schematypes.WatchVerificationNoRequestSeries, "")
	}

	switch params.Definition.Errors.Kind {
	case schematypes.WatchErrorLabelMatch:
		labels := make([]string, len(params.Definition.Errors.ErrorMatchers))
		for i, matcher := range params.Definition.Errors.ErrorMatchers {
			labels[i] = matcher.Label
		}
		// Series without requests in the hour count, so a service with no errors yet still verifies.
		if !anySeriesHasLabels(requestSeries, labels) {
			return fail(schematypes.WatchVerificationErrorLabelAbsent, strings.Join(labels, ", "))
		}
	case schematypes.WatchErrorSeparateCounter:
		exists, existsRead, existsErr := ii.metricExists(ctx, ds, params.Definition.Errors.ErrorMetric, start, params.End)
		verification.Reads = append(verification.Reads, existsRead)
		if existsErr != nil {
			return failRead(existsErr)
		}
		if !exists {
			return fail(schematypes.WatchVerificationUnknownErrorMetric, params.Definition.Errors.ErrorMetric)
		}
	}

	errorQuery := queries.increase(queries.errorSelector(), watches.VerificationWindow)
	errorSeries, errorRead, errorErr := ii.queryInstant(ctx, ds, "verify_watch_errors", errorQuery, start, params.End)
	verification.Reads = append(verification.Reads, errorRead)
	if errorErr != nil {
		return failRead(errorErr)
	}
	// The sum is one series, absent before the first error.
	if len(errorSeries) > 0 {
		if !validCount(errorSeries[0].Value) {
			return fail(schematypes.WatchVerificationInvalidSamples, "")
		}
		verification.Result.Errors = errorSeries[0].Value
	}
	return verification, nil
}

// validateWatchDefinition checks the definition its queries use: label names are written into the query unquoted.
func validateWatchDefinition(definition schematypes.RequestErrorRatioRead) error {
	return watches.ValidateErrorRatioRead(definition)
}

// anySeriesHasLabels reports whether one series carries all the labels.
func anySeriesHasLabels(series []vectorSample, labels []string) bool {
	for _, s := range series {
		carriesAll := true
		for _, label := range labels {
			if _, present := s.Metric[label]; !present {
				carriesAll = false
				break
			}
		}
		if carriesAll {
			return true
		}
	}
	return false
}

func (ii *InstalledIntegration) ReadWatchBuckets(ctx context.Context, params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	if validateErr := validateWatchDefinition(params.Definition); validateErr != nil {
		return nil, validateErr
	}
	ds, dsErr := ii.metricsDataSource()
	if dsErr != nil {
		return nil, dsErr
	}
	if watchDatasourceKey(ds) != params.Datasource {
		return nil, integrations.ErrWatchDatasourceChanged
	}
	queries := watchQueries{definition: params.Definition}
	result := &integrations.WatchBucketReadResult{}
	for start := params.Start; start.Before(params.End); start = start.Add(watches.BucketSize) {
		bucket := integrations.WatchBucketCounts{Start: start, End: start.Add(watches.BucketSize)}
		result.Buckets = append(result.Buckets, bucket)
	}

	requests, requestRead, requestErr := ii.readBucketSums(ctx, ds, "read_watch_requests", queries.increase(queries.requestSelector(), watches.BucketSize), params)
	result.RequestRead = &requestRead
	if requestErr != nil {
		result.FailureReason = readFailureReason(requestErr)
		return result, requestErr
	}
	errorCounts, errorRead, errorErr := ii.readBucketSums(ctx, ds, "read_watch_errors", queries.increase(queries.errorSelector(), watches.BucketSize), params)
	result.ErrorRead = &errorRead
	if errorErr != nil {
		result.FailureReason = readFailureReason(errorErr)
		return result, errorErr
	}

	for i := range result.Buckets {
		bucket := &result.Buckets[i]
		requestCount, hasRequests := requests[bucket.End.Unix()]
		if !hasRequests {
			bucket.Missing = true
			continue
		}
		errorCount := errorCounts[bucket.End.Unix()]
		if !validCount(requestCount) || !validCount(errorCount) {
			bucket.Invalid = true
			continue
		}
		bucket.Requests = requestCount
		bucket.Errors = errorCount
	}
	return result, nil
}

// readBucketSums runs a summed query over the buckets, evaluated at each bucket's end, and returns its values by
// bucket end in unix seconds. A bucket the query returned no value for is absent.
func (ii *InstalledIntegration) readBucketSums(ctx context.Context, ds dataSource, operation, query string, params integrations.WatchBucketReadParams) (map[int64]float64, integrations.ReadRecord, error) {
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         query,
		Start:         params.Start,
		End:           params.End,
		Step:          watches.BucketSize,
		RanAt:         ii.clock.Now(),
		ExploreURL:    ii.client.exploreURL(ds, query, params.Start, params.End),
	}
	sums := make(map[int64]float64)
	readErr := measureRead(ctx, operation, func(ctx context.Context) (int, error) {
		firstEnd := params.Start.Add(watches.BucketSize)
		matrix, rangeErr := ii.queryRange(ctx, ds, query, firstEnd, params.End, watches.BucketSize)
		if rangeErr != nil {
			return 0, fmt.Errorf("read watch buckets: %w", rangeErr)
		}
		for _, series := range matrix {
			for _, point := range series.points() {
				sums[point.Time.Unix()] += point.Value
			}
		}
		return len(sums), nil
	})
	return sums, read, readErr
}

// queryInstant runs an instant query at end, recording the window it covers from start.
func (ii *InstalledIntegration) queryInstant(ctx context.Context, ds dataSource, operation, query string, start, end time.Time) ([]vectorSample, integrations.ReadRecord, error) {
	values := url.Values{
		"query": {query},
		"time":  {formatTime(end)},
	}
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         query,
		Start:         start,
		End:           end,
		RanAt:         ii.clock.Now(),
		ExploreURL:    ii.client.exploreURL(ds, query, start, end),
	}
	var vector []vectorSample
	readErr := measureRead(ctx, operation, func(ctx context.Context) (int, error) {
		var data queryData
		if getErr := ii.client.get(ctx, ds, "/api/v1/query", values, &data); getErr != nil {
			return 0, fmt.Errorf("query metric: %w", getErr)
		}
		if decodeErr := data.decode("vector", &vector); decodeErr != nil {
			return 0, fmt.Errorf("query metric: %w", decodeErr)
		}
		return len(vector), nil
	})
	return vector, read, readErr
}

// metricExists reports whether the installation has series of the metric in the window.
func (ii *InstalledIntegration) metricExists(ctx context.Context, ds dataSource, metric string, start, end time.Time) (bool, integrations.ReadRecord, error) {
	selector := "{__name__=" + strconv.Quote(metric) + "}"
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         selector,
		Start:         start,
		End:           end,
		RanAt:         ii.clock.Now(),
	}
	var names []string
	readErr := measureRead(ctx, "verify_watch_error_metric", func(ctx context.Context) (int, error) {
		var namesErr error
		names, namesErr = ii.listMetricNames(ctx, ds, selector, start, end)
		if namesErr != nil {
			return 0, fmt.Errorf("list metric names: %w", namesErr)
		}
		return len(names), nil
	})
	if readErr != nil {
		return false, read, readErr
	}
	for _, name := range names {
		if name == metric {
			return true, read, nil
		}
	}
	return false, read, nil
}

type readMetrics struct {
	duration   metric.Float64Histogram
	resultSize metric.Int64Histogram
}

var loadReadMetrics = sync.OnceValues(func() (*readMetrics, error) {
	meter := otel.Meter("github.com/rezible/rezible")
	duration, durationErr := meter.Float64Histogram("rezible.backend.provider.read.duration",
		metric.WithDescription("Provider read duration"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10))
	resultSize, resultSizeErr := meter.Int64Histogram("rezible.backend.provider.read.result_size",
		metric.WithDescription("Items returned by successful provider reads"),
		metric.WithUnit("{item}"))
	if instrumentsErr := errors.Join(durationErr, resultSizeErr); instrumentsErr != nil {
		return nil, instrumentsErr
	}
	return &readMetrics{duration: duration, resultSize: resultSize}, nil
})

// measureRead runs one provider read as the unit of work "provider.read" and records its measurements.
// read returns how many items it returned.
func measureRead(ctx context.Context, operation string, read func(context.Context) (int, error)) error {
	metrics, metricsErr := loadReadMetrics()
	if metricsErr != nil {
		return fmt.Errorf("provider read metrics: %w", metricsErr)
	}

	providerAttr := attribute.String("provider", ProviderName)
	operationAttr := attribute.String("operation", operation)
	var items int
	started := time.Now()
	readErr := execution.Do(ctx, "provider.read", func(ctx context.Context) error {
		var itemsErr error
		items, itemsErr = read(ctx)
		return itemsErr
	}, providerAttr, operationAttr)
	duration := time.Since(started)

	// The provider may have been called whatever the outcome.
	rezai.AddRead(ctx)
	outcome := "succeeded"
	if readErr != nil {
		outcome = "failed"
	}
	metrics.duration.Record(ctx, duration.Seconds(), metric.WithAttributes(providerAttr, operationAttr, attribute.String("outcome", outcome)))
	if readErr == nil {
		metrics.resultSize.Record(ctx, int64(items), metric.WithAttributes(providerAttr, operationAttr))
	}
	return readErr
}
