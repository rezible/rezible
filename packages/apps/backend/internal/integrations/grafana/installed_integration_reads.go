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
	"time"

	"github.com/rezible/rezible/pkg/integrations"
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
	service := ii.settings.logServiceName(params.Service)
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
	searchErr := integrations.MeasureRead(ctx, ProviderName, "search_logs", func(ctx context.Context) (int, error) {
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
	service := ii.settings.logServiceName(params.Service)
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
	countErr := integrations.MeasureRead(ctx, ProviderName, "count_logs", func(ctx context.Context) (int, error) {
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
	values := url.Values{
		"match[]": {selector},
		"start":   {formatTime(params.Start)},
		"end":     {formatTime(params.End)},
	}
	read := integrations.ReadRecord{
		DataSourceUID: ds.uid,
		Query:         selector,
		Start:         params.Start,
		End:           params.End,
		RanAt:         ii.clock.Now(),
	}

	var names []string
	listErr := integrations.MeasureRead(ctx, ProviderName, "list_metric_names", func(ctx context.Context) (int, error) {
		if getErr := ii.client.get(ctx, ds, "/api/v1/label/__name__/values", values, &names); getErr != nil {
			return 0, fmt.Errorf("list metric names: %w", getErr)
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
	values := url.Values{
		"query": {params.Query},
		"start": {formatTime(params.Start)},
		"end":   {formatTime(params.End)},
		"step":  {formatStep(step)},
	}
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
	queryErr := integrations.MeasureRead(ctx, ProviderName, "query_metric_range", func(ctx context.Context) (int, error) {
		var data queryData
		if getErr := ii.client.get(ctx, ds, "/api/v1/query_range", values, &data); getErr != nil {
			return 0, fmt.Errorf("query metric range: %w", getErr)
		}
		var matrix []matrixSeries
		if decodeErr := data.decode("matrix", &matrix); decodeErr != nil {
			return 0, fmt.Errorf("query metric range: %w", decodeErr)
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
	listErr := integrations.MeasureRead(ctx, ProviderName, "list_alerting_rules", func(ctx context.Context) (int, error) {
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
