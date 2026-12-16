package evals

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rezible/rezible/pkg/integrations"
)

// ScenarioMetrics are a scenario's metrics source: the alerting rules it reports, and the series its
// expressions return.
type ScenarioMetrics struct {
	Rules  []ScenarioAlertingRule `json:"rules"`
	Series []ScenarioMetricSeries `json:"series"`
}

type ScenarioAlertingRule struct {
	Name  string `json:"name"`
	Query string `json:"query"`
}

// ScenarioMetricSeries is one series the expression returns: its labels, and its values over spans of time. At
// a time no span covers, the expression returns no value.
type ScenarioMetricSeries struct {
	Expression string                `json:"expression"`
	Labels     map[string]string     `json:"labels"`
	Values     []ScenarioMetricValue `json:"values"`
}

// ScenarioMetricValue is the series' value from From until To.
type ScenarioMetricValue struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Value float64   `json:"value"`
}

func (m *ScenarioMetrics) validate() error {
	if m == nil {
		return nil
	}
	for index, rule := range m.Rules {
		if strings.TrimSpace(rule.Name) == "" || strings.TrimSpace(rule.Query) == "" {
			return fmt.Errorf("rule %d: a rule needs a name and a query", index+1)
		}
	}
	for index, series := range m.Series {
		if strings.TrimSpace(series.Expression) == "" {
			return fmt.Errorf("series %d: no expression", index+1)
		}
		for valueIndex, value := range series.Values {
			if !value.To.After(value.From) {
				return fmt.Errorf("series %d, value %d: to is not after from", index+1, valueIndex+1)
			}
		}
	}
	return nil
}

// valueAt is the series' value at the time, if a span covers it.
func (s ScenarioMetricSeries) valueAt(at time.Time) (float64, bool) {
	for _, value := range s.Values {
		if !at.Before(value.From) && at.Before(value.To) {
			return value.Value, true
		}
	}
	return 0, false
}

// installedMetrics is an evaluation installation whose scenario has metrics: it reads them, and the scenario's
// logs when it has any, as the organization's sources.
type installedMetrics struct {
	*installedLogs
	metrics ScenarioMetrics
}

var _ integrations.MetricQuerier = (*installedMetrics)(nil)

func (ii *installedMetrics) Capabilities() []string {
	return append(slices.Clone(staticCapabilities), integrations.ConfiguredCapabilities(ii)...)
}

func (ii *installedMetrics) CheckMetricsAvailable() error {
	return nil
}

func (ii *installedMetrics) ListMetricNames(context.Context, integrations.MetricNamesParams) (*integrations.MetricNamesResult, error) {
	return &integrations.MetricNamesResult{Names: []string{}}, nil
}

func (ii *installedMetrics) ListAlertingRules(_ context.Context, alertName string) ([]integrations.AlertingRule, error) {
	var rules []integrations.AlertingRule
	for _, rule := range ii.metrics.Rules {
		if rule.Name == alertName {
			rules = append(rules, integrations.AlertingRule{Name: rule.Name, Query: rule.Query})
		}
	}
	return rules, nil
}

// QueryMetricRange evaluates the query at each step from the start to the end: each series the query names has
// a point wherever one of its spans covers the step.
func (ii *installedMetrics) QueryMetricRange(_ context.Context, params integrations.MetricRangeParams) (*integrations.MetricRangeResult, error) {
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}
	step, stepLimit := integrations.ReadStep(params.Start, params.End, params.Step)
	read := integrations.ReadRecord{
		DataSourceUID: "evaluation-metrics",
		Query:         params.Query,
		Start:         params.Start,
		End:           params.End,
		Step:          step,
		RanAt:         ii.clock.Now(),
	}
	if stepLimit != "" {
		read.Limits = append(read.Limits, stepLimit)
	}
	var series []integrations.MetricSeries
	for _, scenarioSeries := range ii.metrics.Series {
		if scenarioSeries.Expression != params.Query {
			continue
		}
		var points []integrations.MetricPoint
		for at := params.Start; !at.After(params.End); at = at.Add(step) {
			if value, covered := scenarioSeries.valueAt(at); covered {
				points = append(points, integrations.MetricPoint{Time: at, Value: value})
			}
		}
		if len(points) > 0 {
			series = append(series, integrations.MetricSeries{Labels: scenarioSeries.Labels, Points: points})
		}
	}
	return &integrations.MetricRangeResult{Series: series, Read: read}, nil
}
