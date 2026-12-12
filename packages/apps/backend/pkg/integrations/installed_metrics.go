package integrations

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rezible/rezible/pkg/errs"
)

// MetricQuerier reads metrics on demand. Results are returned to the caller and
// are never ingested as provider events.
type MetricQuerier interface {
	ListMetricNames(ctx context.Context, params MetricNamesParams) (*MetricNamesResult, error)
	// QueryMetricRange runs the query over the range. When the query was sent and failed, the result is still
	// returned beside the error, with the read as sent and no series.
	QueryMetricRange(ctx context.Context, params MetricRangeParams) (*MetricRangeResult, error)
	// ListAlertingRules lists the source's alerting rules with the alert name, asking the source for only those.
	ListAlertingRules(ctx context.Context, alertName string) ([]AlertingRule, error)
	// CheckMetricsAvailable returns why the installation cannot read metrics, or nil, without calling the
	// provider.
	CheckMetricsAvailable() error
}

// AlertingRule is an alerting rule a metrics source reports.
type AlertingRule struct {
	Name string
	// Query is the rule's expression as the source reports it.
	Query string
}

type MetricNamesParams struct {
	Service string // the value of the installation's metric service label
	Start   time.Time
	End     time.Time
}

type MetricRangeParams struct {
	Query string // PromQL, not bound to a service
	Start time.Time
	End   time.Time
	Step  time.Duration // 0 uses the minimum step for the range
	// KeepFirst are label sets whose matching series are kept before the others; see SeriesMatches.
	KeepFirst []map[string]string
}

type MetricPoint struct {
	Time  time.Time
	Value float64
}

type MetricSeries struct {
	Labels map[string]string
	Points []MetricPoint
}

type MetricRangeResult struct {
	Series []MetricSeries
	Read   ReadRecord
}

type MetricNamesResult struct {
	Names []string
	Read  ReadRecord
}

// Limits on metric reads. A request outside them is errs.ErrInvalidInput naming the limit; the others adjust the
// result, and the result's ReadRecord.Limits says so.
const (
	MaxMetricSeries = 20
	MaxMetricNames  = 200
)

// SeriesMatches reports whether a series matches a label set: they share at least one label, and every label
// they share has the same value.
func SeriesMatches(series, labels map[string]string) bool {
	shared := false
	for name, value := range labels {
		seriesValue, present := series[name]
		if !present {
			continue
		}
		if seriesValue != value {
			return false
		}
		shared = true
	}
	return shared
}

func (p MetricNamesParams) Validate() error {
	if serviceErr := validateReadService(p.Service); serviceErr != nil {
		return serviceErr
	}
	return validateReadRange(p.Start, p.End)
}

func (p MetricRangeParams) Validate() error {
	if strings.TrimSpace(p.Query) == "" {
		return fmt.Errorf("%w: query is required", errs.ErrInvalidInput)
	}
	if p.Step < 0 {
		return fmt.Errorf("%w: step must not be negative", errs.ErrInvalidInput)
	}
	return validateReadRange(p.Start, p.End)
}
