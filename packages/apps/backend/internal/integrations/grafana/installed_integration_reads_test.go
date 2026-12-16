package grafana

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/test"
)

func TestLogQueriesAreBoundToTheService(t *testing.T) {
	t.Run("search names the service label and escapes the text", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, lokiStreamsBody(t))
		installed := fake.install(testSettings)

		params := integrations.LogSearchParams{
			Service:  logService("checkout-api"),
			Start:    testStart,
			End:      testEnd,
			Contains: `say "hi" \ there`,
		}
		_, searchErr := installed.SearchLogs(t.Context(), params)

		require.NoError(t, searchErr)
		request := fake.onlyRequest()
		require.Equal(t, `{service_name="checkout-api"} |= "say \"hi\" \\ there"`, request.URL.Query().Get("query"))
		require.Equal(t, "backward", request.URL.Query().Get("direction"))
		require.Equal(t, "Bearer "+testToken, request.Header.Get("Authorization"))
	})

	t.Run("a service value cannot widen the selector", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, matrixBody(t))
		installed := fake.install(testSettings)

		params := integrations.LogCountParams{
			Service: logService(`checkout-api", service_name=~".+`),
			Start:   testStart,
			End:     testEnd,
		}
		_, countErr := installed.CountLogs(t.Context(), params)

		require.NoError(t, countErr)
		query := fake.onlyRequest().URL.Query().Get("query")
		require.Equal(t, `sum(count_over_time({service_name="checkout-api\", service_name=~\".+"} [12s]))`, query)
	})

	t.Run("the service is read by its logs alias under the current label", func(t *testing.T) {
		cases := map[string]struct {
			aliases []string
			want    integrations.LogServiceName
		}{
			"alias under the current label": {
				[]string{"logs:old_label:checkout", "logs:service_name:checkout-api"},
				integrations.LogServiceName{Value: "checkout-api", FromAlias: true},
			},
			"alias under an old label": {[]string{"logs:old_label:checkout"}, integrations.LogServiceName{Value: "Checkout API"}},
			"no alias":                 {nil, integrations.LogServiceName{Value: "Checkout API"}},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				fake := newFakeGrafana(t)
				fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, lokiStreamsBody(t))
				installed := fake.install(testSettings)

				service := integrations.LogService{DisplayName: "Checkout API", Aliases: tc.aliases}
				params := integrations.LogSearchParams{Service: service, Start: testStart, End: testEnd}
				searched, searchErr := installed.SearchLogs(t.Context(), params)

				require.NoError(t, searchErr)
				require.Equal(t, tc.want, searched.Service)
				require.Equal(t, fmt.Sprintf("{service_name=%q}", tc.want.Value), fake.onlyRequest().URL.Query().Get("query"))
			})
		}
	})

	t.Run("the configured label names the service", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, labelValuesBody(t))
		settings := map[string]any{
			"metrics_data_source_uid": "prometheus",
			"metric_service_label":    "app",
		}
		installed := fake.install(settings)

		params := integrations.MetricNamesParams{
			Service: "checkout-api",
			Start:   testStart,
			End:     testEnd,
		}
		_, listErr := installed.ListMetricNames(t.Context(), params)

		require.NoError(t, listErr)
		require.Equal(t, []string{`{app="checkout-api"}`}, fake.onlyRequest().URL.Query()["match[]"])
	})

	t.Run("an empty service is an error", func(t *testing.T) {
		fake := newFakeGrafana(t)
		installed := fake.install(testSettings)

		params := integrations.LogSearchParams{
			Service: logService(" "),
			Start:   testStart,
			End:     testEnd,
		}
		_, searchErr := installed.SearchLogs(t.Context(), params)

		require.ErrorIs(t, searchErr, errs.ErrInvalidInput)
		require.ErrorContains(t, searchErr, "service is required")
		require.Empty(t, fake.requests)
	})
}

// logService is a service known only by its display name.
func logService(displayName string) integrations.LogService {
	return integrations.LogService{DisplayName: displayName}
}

func TestReadLimits(t *testing.T) {
	t.Run("requests outside the limits are errors naming the limit", func(t *testing.T) {
		fake := newFakeGrafana(t)
		installed := fake.install(testSettings)

		tooLong := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testEnd.Add(-7 * time.Hour), End: testEnd}
		_, tooLongErr := installed.SearchLogs(t.Context(), tooLong)
		require.ErrorIs(t, tooLongErr, errs.ErrInvalidInput)
		require.ErrorContains(t, tooLongErr, "longer than the 6h0m0s limit")

		backwards := integrations.MetricRangeParams{Query: "up", Start: testEnd, End: testEnd}
		_, backwardsErr := installed.QueryMetricRange(t.Context(), backwards)
		require.ErrorIs(t, backwardsErr, errs.ErrInvalidInput)
		require.ErrorContains(t, backwardsErr, "end must be after start")

		tooMany := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd, Limit: 201}
		_, tooManyErr := installed.SearchLogs(t.Context(), tooMany)
		require.ErrorIs(t, tooManyErr, errs.ErrInvalidInput)
		require.ErrorContains(t, tooManyErr, "maximum of 200 lines")

		require.Empty(t, fake.requests)
	})

	t.Run("a search reaching its limit says so and keeps the newest lines", func(t *testing.T) {
		fake := newFakeGrafana(t)
		checkout := testStream{
			labels: map[string]string{"service_name": "checkout-api", "level": "error"},
			lines: map[time.Time]string{
				testEnd.Add(-3 * time.Minute): "oldest",
				testEnd.Add(-1 * time.Minute): "newest",
			},
		}
		checkoutInfo := testStream{
			labels: map[string]string{"service_name": "checkout-api", "level": "info"},
			lines: map[time.Time]string{
				testEnd.Add(-2 * time.Minute): "middle",
			},
		}
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, lokiStreamsBody(t, checkout, checkoutInfo))
		installed := fake.install(testSettings)

		params := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd, Limit: 2}
		result, searchErr := installed.SearchLogs(t.Context(), params)

		require.NoError(t, searchErr)
		require.Equal(t, "2", fake.onlyRequest().URL.Query().Get("limit"))
		require.Len(t, result.Lines, 2)
		require.Equal(t, "newest", result.Lines[0].Line)
		require.Equal(t, "middle", result.Lines[1].Line)
		require.Equal(t, "info", result.Lines[1].Labels["level"])
		require.Equal(t, []string{"reached the limit of 2 lines; more may exist"}, result.Read.Limits)
	})

	t.Run("long lines are truncated by rune", func(t *testing.T) {
		fake := newFakeGrafana(t)
		stream := testStream{
			labels: map[string]string{"service_name": "checkout-api"},
			lines: map[time.Time]string{
				testEnd.Add(-time.Minute): strings.Repeat("é", 2500),
			},
		}
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, lokiStreamsBody(t, stream))
		installed := fake.install(testSettings)

		params := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd}
		result, searchErr := installed.SearchLogs(t.Context(), params)

		require.NoError(t, searchErr)
		require.Equal(t, strings.Repeat("é", 2000), result.Lines[0].Line)
		require.Equal(t, []string{"truncated 1 lines longer than 2000 characters"}, result.Read.Limits)
	})

	t.Run("steps are raised to fit 300 points", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, matrixBody(t))
		fake.respond("prometheus", "/api/v1/query_range", http.StatusOK, matrixBody(t))
		installed := fake.install(testSettings)
		sixHours := testEnd.Add(-6 * time.Hour)

		countParams := integrations.LogCountParams{Service: logService("checkout-api"), Start: sixHours, End: testEnd, Step: time.Second}
		count, countErr := installed.CountLogs(t.Context(), countParams)
		require.NoError(t, countErr)

		rangeParams := integrations.MetricRangeParams{Query: "up", Start: sixHours, End: testEnd, Step: 10 * time.Second}
		metrics, rangeErr := installed.QueryMetricRange(t.Context(), rangeParams)
		require.NoError(t, rangeErr)

		require.Len(t, fake.requests, 2)
		require.Equal(t, "72", fake.requests[0].URL.Query().Get("step"))
		require.Equal(t, 72*time.Second, count.Read.Step)
		require.Equal(t, []string{"step raised from 1s to 1m12s to stay within 300 points"}, count.Read.Limits)
		require.Equal(t, "72", fake.requests[1].URL.Query().Get("step"))
		require.Equal(t, []string{"step raised from 10s to 1m12s to stay within 300 points"}, metrics.Read.Limits)
	})

	t.Run("series beyond 20 are dropped by label set", func(t *testing.T) {
		fake := newFakeGrafana(t)
		series := make([]testSeries, 0, 25)
		for i := 24; i >= 0; i-- {
			s := testSeries{
				labels: map[string]string{"__name__": "up", "instance": fmt.Sprintf("host-%02d", i)},
				points: map[time.Time]float64{testEnd: 1},
			}
			series = append(series, s)
		}
		fake.respond("prometheus", "/api/v1/query_range", http.StatusOK, matrixBody(t, series...))
		installed := fake.install(testSettings)

		params := integrations.MetricRangeParams{Query: "up", Start: testStart, End: testEnd}
		result, rangeErr := installed.QueryMetricRange(t.Context(), params)

		require.NoError(t, rangeErr)
		require.Len(t, result.Series, 20)
		require.Equal(t, "host-00", result.Series[0].Labels["instance"])
		require.Equal(t, "host-19", result.Series[19].Labels["instance"])
		require.Equal(t, []integrations.MetricPoint{{Time: testEnd, Value: 1}}, result.Series[0].Points)
		require.Equal(t, []string{"kept the first 20 of 25 series, ordered by labels"}, result.Read.Limits)
	})

	t.Run("series matching a kept label set come first", func(t *testing.T) {
		fake := newFakeGrafana(t)
		series := make([]testSeries, 0, 25)
		for i := range 25 {
			s := testSeries{
				labels: map[string]string{"__name__": "up", "instance": fmt.Sprintf("host-%02d", i)},
				points: map[time.Time]float64{testEnd: 1},
			}
			series = append(series, s)
		}
		fake.respond("prometheus", "/api/v1/query_range", http.StatusOK, matrixBody(t, series...))
		installed := fake.install(testSettings)

		keep := []map[string]string{{"instance": "host-23", "alertname": "HostDown"}, {"job": "node"}}
		params := integrations.MetricRangeParams{Query: "up", Start: testStart, End: testEnd, KeepFirst: keep}
		result, rangeErr := installed.QueryMetricRange(t.Context(), params)

		require.NoError(t, rangeErr)
		require.Len(t, result.Series, 20)
		require.Equal(t, "host-23", result.Series[0].Labels["instance"], "a match is kept though it sorts after the first 20")
		require.Equal(t, "host-00", result.Series[1].Labels["instance"], "a label set sharing no label matches nothing")
		require.Equal(t, []string{"kept the first 20 of 25 series, matching series first, then ordered by labels"}, result.Read.Limits)
	})

	t.Run("metric names beyond 200 are dropped in sorted order", func(t *testing.T) {
		fake := newFakeGrafana(t)
		names := make([]string, 0, 250)
		for i := 249; i >= 0; i-- {
			names = append(names, "metric_"+strconv.Itoa(1000+i))
		}
		fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, labelValuesBody(t, names...))
		installed := fake.install(testSettings)

		params := integrations.MetricNamesParams{Service: "checkout-api", Start: testStart, End: testEnd}
		result, listErr := installed.ListMetricNames(t.Context(), params)

		require.NoError(t, listErr)
		require.Len(t, result.Names, 200)
		require.Equal(t, "metric_1000", result.Names[0])
		require.Equal(t, "metric_1199", result.Names[199])
		require.Equal(t, []string{"kept the first 200 of 250 metric names, sorted by name"}, result.Read.Limits)
	})
}

func TestReadRecordDescribesTheQuery(t *testing.T) {
	t.Run("log count", func(t *testing.T) {
		fake := newFakeGrafana(t)
		counts := testSeries{
			labels: map[string]string{},
			points: map[time.Time]float64{testEnd: 7},
		}
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, matrixBody(t, counts))
		installed := fake.install(testSettings)

		params := integrations.LogCountParams{Service: logService("checkout-api"), Start: testStart, End: testEnd, Contains: "upstream timeout"}
		result, countErr := installed.CountLogs(t.Context(), params)

		require.NoError(t, countErr)
		sent := fake.onlyRequest().URL.Query()
		require.Equal(t, `sum(count_over_time({service_name="checkout-api"} |= "upstream timeout" [12s]))`, result.Read.Query)
		require.Equal(t, sent.Get("query"), result.Read.Query)
		require.Equal(t, testStart.Format(time.RFC3339Nano), sent.Get("start"))
		require.Equal(t, testEnd.Format(time.RFC3339Nano), sent.Get("end"))
		require.Equal(t, "loki", result.Read.DataSourceUID)
		require.Equal(t, testStart, result.Read.Start)
		require.Equal(t, testEnd, result.Read.End)
		require.Equal(t, 12*time.Second, result.Read.Step)
		require.Equal(t, testRanAt, result.Read.RanAt)
		require.Empty(t, result.Read.Limits)
		require.Equal(t, []integrations.MetricPoint{{Time: testEnd, Value: 7}}, result.Points)

		base, pane := decodeExploreURL(t, result.Read.ExploreURL)
		require.Equal(t, fake.server.URL+"/explore", base)
		expectedPane := map[string]any{
			"datasource": "loki",
			"queries": []any{
				map[string]any{
					"refId":      "A",
					"datasource": map[string]any{"type": "loki", "uid": "loki"},
					"expr":       result.Read.Query,
					"editorMode": "code",
				},
			},
			"range": map[string]any{
				"from": strconv.FormatInt(testStart.UnixMilli(), 10),
				"to":   strconv.FormatInt(testEnd.UnixMilli(), 10),
			},
		}
		require.Equal(t, expectedPane, pane)
	})

	t.Run("metric range", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("prometheus", "/api/v1/query_range", http.StatusOK, matrixBody(t))
		installed := fake.install(testSettings)
		query := `sum(rate(http_server_request_duration_seconds_count{service_name="checkout-api"}[5m]))`

		params := integrations.MetricRangeParams{Query: query, Start: testStart, End: testEnd, Step: time.Minute}
		result, rangeErr := installed.QueryMetricRange(t.Context(), params)

		require.NoError(t, rangeErr)
		require.Equal(t, query, fake.onlyRequest().URL.Query().Get("query"))
		require.Equal(t, query, result.Read.Query)
		require.Equal(t, time.Minute, result.Read.Step)
		require.Empty(t, result.Read.Limits)

		_, pane := decodeExploreURL(t, result.Read.ExploreURL)
		expectedPane := map[string]any{
			"datasource": "prometheus",
			"queries": []any{
				map[string]any{
					"refId":      "A",
					"datasource": map[string]any{"type": "prometheus", "uid": "prometheus"},
					"expr":       query,
					"editorMode": "code",
				},
			},
			"range": map[string]any{
				"from": strconv.FormatInt(testStart.UnixMilli(), 10),
				"to":   strconv.FormatInt(testEnd.UnixMilli(), 10),
			},
		}
		require.Equal(t, expectedPane, pane)
	})

	t.Run("metric names have no step or link", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, labelValuesBody(t, "up"))
		installed := fake.install(testSettings)

		params := integrations.MetricNamesParams{Service: "checkout-api", Start: testStart, End: testEnd}
		result, listErr := installed.ListMetricNames(t.Context(), params)

		require.NoError(t, listErr)
		require.Equal(t, `{service_name="checkout-api"}`, result.Read.Query)
		require.Zero(t, result.Read.Step)
		require.Empty(t, result.Read.ExploreURL)
	})
}

func TestGrafanaErrorsAreReported(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		contains string
	}{
		{
			name:     "grafana rejects the token",
			status:   http.StatusUnauthorized,
			body:     `{"message":"Invalid API key","traceID":""}`,
			contains: "grafana responded with status 401: Invalid API key",
		},
		{
			name:     "loki rejects the query",
			status:   http.StatusBadRequest,
			body:     `{"code":400,"status":"error","message":"parse error at line 1, col 2: syntax error"}`,
			contains: "grafana responded with status 400: parse error at line 1, col 2: syntax error",
		},
		{
			name:     "prometheus reports an error with a success status",
			status:   http.StatusOK,
			body:     `{"status":"error","errorType":"execution","error":"query timed out"}`,
			contains: "grafana responded with status 200: query timed out",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeGrafana(t)
			fake.respond("loki", "/loki/api/v1/query_range", tc.status, tc.body)
			installed := fake.install(testSettings)

			params := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd}
			_, searchErr := installed.SearchLogs(t.Context(), params)

			require.ErrorContains(t, searchErr, tc.contains)
		})
	}

	t.Run("a body that is not a provider error carries only its status", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusBadGateway, "<html>internal proxy page</html>")
		installed := fake.install(testSettings)

		params := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd}
		_, searchErr := installed.SearchLogs(t.Context(), params)

		require.EqualError(t, searchErr, "search logs: grafana responded with status 502")
	})

	t.Run("the token is redacted from provider messages", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusUnauthorized, `{"message":"invalid token `+testToken+`"}`)
		installed := fake.install(testSettings)

		params := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd}
		_, searchErr := installed.SearchLogs(t.Context(), params)

		require.ErrorContains(t, searchErr, "invalid token [redacted]")
		require.NotContains(t, searchErr.Error(), testToken)
	})

	t.Run("long messages are bounded", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("loki", "/loki/api/v1/query_range", http.StatusBadRequest, `{"message":"`+strings.Repeat("x", 1000)+`"}`)
		installed := fake.install(testSettings)

		params := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd}
		_, searchErr := installed.SearchLogs(t.Context(), params)

		require.ErrorContains(t, searchErr, strings.Repeat("x", 300)+"…")
		require.NotContains(t, searchErr.Error(), strings.Repeat("x", 301))
	})

	t.Run("a response over 5 MB is an error", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("prometheus", "/api/v1/query_range", http.StatusOK, strings.Repeat(" ", integrations.MaxTelemetryResponseBytes)+matrixBody(t))
		installed := fake.install(testSettings)

		params := integrations.MetricRangeParams{Query: "up", Start: testStart, End: testEnd}
		result, rangeErr := installed.QueryMetricRange(t.Context(), params)

		require.ErrorIs(t, rangeErr, integrations.ErrResponseTooLarge)
		require.NotNil(t, result, "a sent query that failed keeps its read")
		require.Equal(t, "prometheus", result.Read.DataSourceUID)
		require.NotEmpty(t, result.Read.ExploreURL)
		require.Empty(t, result.Series)
	})

	t.Run("a read without a data source is an error", func(t *testing.T) {
		fake := newFakeGrafana(t)
		installed := fake.install(map[string]any{})

		params := integrations.MetricRangeParams{Query: "up", Start: testStart, End: testEnd}
		_, rangeErr := installed.QueryMetricRange(t.Context(), params)

		require.EqualError(t, rangeErr, "no metrics data source configured")
	})

	t.Run("logs are unavailable without a logs data source", func(t *testing.T) {
		fake := newFakeGrafana(t)

		require.Error(t, fake.install(map[string]any{}).CheckLogsAvailable())
		require.NoError(t, fake.install(testSettings).CheckLogsAvailable())
		require.Empty(t, fake.requests)
	})
}

func TestAlertingRulesAreListedByName(t *testing.T) {
	fake := newFakeGrafana(t)
	fake.respond("prometheus", "/api/v1/rules", http.StatusOK, successBody(t, map[string]any{
		"groups": []any{map[string]any{
			"name": "checkout",
			"file": "/etc/prometheus/alerts.yaml",
			"rules": []any{
				map[string]any{"name": "CheckoutHighErrorRate", "query": "errors > 0.05", "type": "alerting"},
				map[string]any{"name": "CheckoutHighErrorRate", "query": "sum(errors)", "type": "recording"},
			},
		}},
	}))
	installed := fake.install(testSettings)

	rules, listErr := installed.ListAlertingRules(t.Context(), "CheckoutHighErrorRate")

	require.NoError(t, listErr)
	require.Equal(t, []integrations.AlertingRule{{Name: "CheckoutHighErrorRate", Query: "errors > 0.05"}}, rules)
	query := fake.onlyRequest().URL.Query()
	require.Equal(t, "alert", query.Get("type"))
	require.Equal(t, []string{"CheckoutHighErrorRate"}, query["rule_name[]"])

	t.Run("metrics are unavailable without a metrics data source", func(t *testing.T) {
		noDataSource := fake.install(map[string]any{})
		require.EqualError(t, noDataSource.CheckMetricsAvailable(), "no metrics data source configured")
		require.NoError(t, installed.CheckMetricsAvailable())
	})
}

func TestCapabilitiesFollowDataSources(t *testing.T) {
	fake := newFakeGrafana(t)
	cases := map[string]struct {
		settings     map[string]any
		capabilities []string
	}{
		"none":       {settings: map[string]any{}, capabilities: nil},
		"loki":       {settings: map[string]any{"logs_data_source_uid": "loki"}, capabilities: []string{integrations.CapabilityLogs}},
		"prometheus": {settings: map[string]any{"metrics_data_source_uid": "prometheus"}, capabilities: []string{integrations.CapabilityMetrics, integrations.CapabilityWatchMetrics}},
		"both": {
			settings:     map[string]any{"logs_data_source_uid": "loki", "metrics_data_source_uid": "prometheus"},
			capabilities: []string{integrations.CapabilityLogs, integrations.CapabilityMetrics, integrations.CapabilityWatchMetrics},
		},
	}
	search := integrations.LogSearchParams{Service: integrations.LogService{DisplayName: "checkout"}, Start: testRanAt.Add(-time.Hour), End: testRanAt}
	for name, tc := range cases {
		installed := fake.install(tc.settings)
		require.Equal(t, tc.capabilities, installed.Capabilities(), name)
		if !slices.Contains(tc.capabilities, integrations.CapabilityLogs) {
			_, searchErr := installed.SearchLogs(t.Context(), search)
			require.ErrorIs(t, searchErr, errNoLogsDataSource, "%s: an installation without logs cannot search them", name)
		}
	}
	require.Empty(t, fake.requests, "reporting capabilities calls no provider")
}

func TestReadsAreMeasured(t *testing.T) {
	metrics := test.RecordMetrics(t)
	measured := func(operation string) (reads int64, items float64) {
		attrs := []attribute.KeyValue{attribute.String("provider", ProviderName), attribute.String("operation", operation)}
		return metrics.Count("rezible.backend.provider.read.duration", attrs...), metrics.Sum("rezible.backend.provider.read.result_size", attrs...)
	}

	fake := newFakeGrafana(t)
	lines := testStream{
		labels: map[string]string{"service_name": "checkout-api"},
		lines:  map[time.Time]string{testEnd.Add(-2 * time.Minute): "first", testEnd.Add(-time.Minute): "second"},
	}
	fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, lokiStreamsBody(t, lines))
	fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, labelValuesBody(t, "a", "b", "c"))
	fake.respond("prometheus", "/api/v1/query_range", http.StatusOK, matrixBody(t,
		testSeries{labels: map[string]string{"pod": "a"}, points: map[time.Time]float64{testStart: 1, testEnd: 2}},
		testSeries{labels: map[string]string{"pod": "b"}, points: map[time.Time]float64{testEnd: 3}},
	))
	installed := fake.install(testSettings)

	_, searchErr := installed.SearchLogs(t.Context(), integrations.LogSearchParams{Service: logService("checkout-api"), Start: testStart, End: testEnd})
	require.NoError(t, searchErr)
	_, namesErr := installed.ListMetricNames(t.Context(), integrations.MetricNamesParams{Service: "checkout-api", Start: testStart, End: testEnd})
	require.NoError(t, namesErr)
	_, rangeErr := installed.QueryMetricRange(t.Context(), integrations.MetricRangeParams{Query: "up", Start: testStart, End: testEnd})
	require.NoError(t, rangeErr)

	fake.respond("loki", "/loki/api/v1/query_range", http.StatusOK, matrixBody(t,
		testSeries{points: map[time.Time]float64{testStart: 4, testEnd.Add(-time.Minute): 5, testEnd: 6, testEnd.Add(time.Minute): 7}},
	))
	_, countErr := installed.CountLogs(t.Context(), integrations.LogCountParams{Service: logService("checkout-api"), Start: testStart, End: testEnd})
	require.NoError(t, countErr)

	for operation, items := range map[string]float64{"search_logs": 2, "count_logs": 4, "list_metric_names": 3, "query_metric_range": 3} {
		reads, measuredItems := measured(operation)
		require.EqualValues(t, 1, reads, operation)
		require.Equal(t, items, measuredItems, operation)
	}

	t.Run("a read refused before reaching grafana is not measured", func(t *testing.T) {
		invalid := integrations.LogSearchParams{Service: logService("checkout-api"), Start: testEnd, End: testStart}
		_, invalidErr := installed.SearchLogs(t.Context(), invalid)
		require.ErrorIs(t, invalidErr, errs.ErrInvalidInput)

		noDataSource := fake.install(map[string]any{})
		_, noDataSourceErr := noDataSource.QueryMetricRange(t.Context(), integrations.MetricRangeParams{Query: "up", Start: testStart, End: testEnd})
		require.Error(t, noDataSourceErr)

		searches, _ := measured("search_logs")
		ranges, _ := measured("query_metric_range")
		require.EqualValues(t, 1, searches)
		require.EqualValues(t, 1, ranges)
	})
}

func watchDefinition(errors schematypes.WatchErrorDefinition) schematypes.RequestErrorRatioRead {
	return schematypes.RequestErrorRatioRead{
		RequestMetric: "http_requests_total",
		ServiceMatchers: []schematypes.WatchLabelMatcher{
			{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: `checkout"} or up{a="`},
			{Label: "env", Op: schematypes.WatchMatcherOpEq, Value: "production"},
		},
		Errors: errors,
	}
}

var (
	labelMatchErrors = schematypes.WatchErrorDefinition{
		Kind:          schematypes.WatchErrorLabelMatch,
		ErrorMatchers: []schematypes.WatchLabelMatcher{{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."}},
	}
	separateCounterErrors = schematypes.WatchErrorDefinition{
		Kind:        schematypes.WatchErrorSeparateCounter,
		ErrorMetric: "http_errors_total",
	}
)

const (
	watchRequestSelector      = `http_requests_total{service="checkout\"} or up{a=\"", env="production"}`
	watchLabelErrorSelector   = `http_requests_total{service="checkout\"} or up{a=\"", env="production", status=~"5.."}`
	watchCounterErrorSelector = `http_errors_total{service="checkout\"} or up{a=\"", env="production"}`
)

func TestVerifyWatchMetric(t *testing.T) {
	verificationRequests := "increase(" + watchRequestSelector + "[60m])"
	requestSeries := vectorBody(t,
		map[string]any{"service": "checkout", "status": "200", "value": 990.0},
		map[string]any{"service": "checkout", "status": "500", "value": 10.0},
		map[string]any{"service": "checkout", "status": "404", "value": 0.0},
	)

	t.Run("a label_match definition verifies against matching series", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respondToQuery("prometheus", "/api/v1/query", verificationRequests, http.StatusOK, requestSeries)
		errorQuery := "sum(increase(" + watchLabelErrorSelector + "[60m]))"
		fake.respondToQuery("prometheus", "/api/v1/query", errorQuery, http.StatusOK, vectorBody(t, map[string]any{"value": 10.0}))
		installed := fake.install(testSettings)

		params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(labelMatchErrors), End: testEnd}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

		require.NoError(t, verifyErr)
		require.True(t, verification.Result.Verified())
		require.Equal(t, 3, verification.Result.SeriesCount)
		require.Equal(t, 1000.0, verification.Result.Requests)
		require.Equal(t, 10.0, verification.Result.Errors)
		require.Equal(t, "prometheus:prometheus", verification.Result.Datasource, "a verification names the datasource it read")
		require.Len(t, verification.Reads, 2)
		require.Equal(t, testEnd.Add(-time.Hour), verification.Reads[0].Start)
	})

	t.Run("the sample shows at most five series with only the labels the definition names", func(t *testing.T) {
		var series []map[string]any
		for _, status := range []string{"200", "201", "204", "301", "404", "500", "503"} {
			series = append(series, map[string]any{"service": "checkout", "env": "production", "status": status, "pod": "checkout-" + status, "value": 1.0})
		}
		sample := func(errors schematypes.WatchErrorDefinition) []map[string]string {
			fake := newFakeGrafana(t)
			fake.respondToQuery("prometheus", "/api/v1/query", verificationRequests, http.StatusOK, vectorBody(t, series...))
			fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, labelValuesBody(t, "http_errors_total"))
			fake.respondToQuery("prometheus", "/api/v1/query", "sum(increase("+watchLabelErrorSelector+"[60m]))", http.StatusOK, vectorBody(t))
			fake.respondToQuery("prometheus", "/api/v1/query", "sum(increase("+watchCounterErrorSelector+"[60m]))", http.StatusOK, vectorBody(t))
			installed := fake.install(testSettings)
			params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(errors), End: testEnd}
			verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)
			require.NoError(t, verifyErr)
			require.Equal(t, len(series), verification.Result.SeriesCount)
			return verification.SeriesSample
		}

		labelled := sample(labelMatchErrors)
		require.Len(t, labelled, integrations.MaxVerificationSeriesSample)
		for _, labels := range labelled {
			require.ElementsMatch(t, []string{"service", "env", "status"}, slices.Collect(maps.Keys(labels)), "unnamed labels are dropped")
		}
		require.Equal(t, []map[string]string{{"service": "checkout", "env": "production"}}, sample(separateCounterErrors),
			"series that differ only in dropped labels are sampled once")
	})

	t.Run("a separate_counter definition verifies when its counter exists", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respondToQuery("prometheus", "/api/v1/query", verificationRequests, http.StatusOK, requestSeries)
		fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, labelValuesBody(t, "http_errors_total"))
		errorQuery := "sum(increase(" + watchCounterErrorSelector + "[60m]))"
		fake.respondToQuery("prometheus", "/api/v1/query", errorQuery, http.StatusOK, vectorBody(t))
		installed := fake.install(testSettings)

		params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(separateCounterErrors), End: testEnd}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

		require.NoError(t, verifyErr)
		require.True(t, verification.Result.Verified())
		require.Zero(t, verification.Result.Errors, "an error series that does not exist yet is no errors")
		require.Equal(t, `{__name__="http_errors_total"}`, fake.requests[1].URL.Query().Get("match[]"))
	})

	twoErrorLabels := schematypes.WatchErrorDefinition{
		Kind: schematypes.WatchErrorLabelMatch,
		ErrorMatchers: []schematypes.WatchLabelMatcher{
			{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."},
			{Label: "outcome", Op: schematypes.WatchMatcherOpEq, Value: "error"},
		},
	}
	idleSeries := vectorBody(t, map[string]any{"status": "200", "value": 0.0})
	failures := map[string]struct {
		requests    string
		names       string
		errors      schematypes.WatchErrorDefinition
		failure     schematypes.WatchVerificationFailure
		detail      string
		zeroTraffic bool
	}{
		"no request series": {
			requests: vectorBody(t),
			errors:   labelMatchErrors,
			failure:  schematypes.WatchVerificationNoRequestSeries,
		},
		"zero traffic with an error label the series lack": {
			requests:    vectorBody(t, map[string]any{"code": "200", "value": 0.0}),
			errors:      labelMatchErrors,
			failure:     schematypes.WatchVerificationErrorLabelAbsent,
			detail:      "status",
			zeroTraffic: true,
		},
		"zero traffic with an unknown error metric": {
			requests:    idleSeries,
			names:       labelValuesBody(t),
			errors:      separateCounterErrors,
			failure:     schematypes.WatchVerificationUnknownErrorMetric,
			detail:      "http_errors_total",
			zeroTraffic: true,
		},
		"an error label the request series lack": {
			requests: vectorBody(t, map[string]any{"code": "200", "value": 50.0}),
			errors:   labelMatchErrors,
			failure:  schematypes.WatchVerificationErrorLabelAbsent,
			detail:   "status",
		},
		"error labels that no one series carries together": {
			requests: vectorBody(t,
				map[string]any{"status": "500", "value": 50.0},
				map[string]any{"outcome": "error", "value": 50.0},
			),
			errors:  twoErrorLabels,
			failure: schematypes.WatchVerificationErrorLabelAbsent,
			detail:  "status, outcome",
		},
		"a NaN sample": {
			requests: vectorBody(t, map[string]any{"status": "200", "value": math.NaN()}),
			errors:   labelMatchErrors,
			failure:  schematypes.WatchVerificationInvalidSamples,
		},
		"an infinite sample": {
			requests: vectorBody(t, map[string]any{"status": "200", "value": math.Inf(1)}),
			errors:   labelMatchErrors,
			failure:  schematypes.WatchVerificationInvalidSamples,
		},
		"a negative sample": {
			requests: vectorBody(t, map[string]any{"status": "200", "value": -1.0}),
			errors:   labelMatchErrors,
			failure:  schematypes.WatchVerificationInvalidSamples,
		},
		"an unknown error metric": {
			requests: requestSeries,
			names:    labelValuesBody(t),
			errors:   separateCounterErrors,
			failure:  schematypes.WatchVerificationUnknownErrorMetric,
			detail:   "http_errors_total",
		},
	}
	for name, tc := range failures {
		t.Run(name+" fails verification", func(t *testing.T) {
			fake := newFakeGrafana(t)
			fake.respondToQuery("prometheus", "/api/v1/query", verificationRequests, http.StatusOK, tc.requests)
			if tc.names != "" {
				fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, tc.names)
			}
			installed := fake.install(testSettings)

			params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(tc.errors), End: testEnd}
			verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

			require.NoError(t, verifyErr)
			require.False(t, verification.Result.Verified())
			require.Equal(t, tc.failure, verification.Result.Failure)
			require.Equal(t, tc.detail, verification.Result.FailureDetail)
			require.Equal(t, tc.zeroTraffic, verification.Result.ZeroTraffic())
		})
	}

	for name, errors := range map[string]schematypes.WatchErrorDefinition{"label_match": labelMatchErrors, "separate_counter": separateCounterErrors} {
		t.Run(name+" zero traffic on matched series verifies after the error checks", func(t *testing.T) {
			fake := newFakeGrafana(t)
			fake.respondToQuery("prometheus", "/api/v1/query", verificationRequests, http.StatusOK, idleSeries)
			fake.respond("prometheus", "/api/v1/label/__name__/values", http.StatusOK, labelValuesBody(t, "http_errors_total"))
			errorSelector := watchLabelErrorSelector
			if errors.Kind == schematypes.WatchErrorSeparateCounter {
				errorSelector = watchCounterErrorSelector
			}
			fake.respondToQuery("prometheus", "/api/v1/query", "sum(increase("+errorSelector+"[60m]))", http.StatusOK, vectorBody(t))
			installed := fake.install(testSettings)

			params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(errors), End: testEnd}
			verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

			require.NoError(t, verifyErr)
			require.True(t, verification.Result.Verified())
			require.True(t, verification.Result.ZeroTraffic())
			require.Equal(t, 1, verification.Result.SeriesCount)
			require.Equal(t, "prometheus:prometheus", verification.Result.Datasource)
		})
	}

	t.Run("zero traffic with an invalid error sample fails", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respondToQuery("prometheus", "/api/v1/query", verificationRequests, http.StatusOK, idleSeries)
		fake.respondToQuery("prometheus", "/api/v1/query", "sum(increase("+watchLabelErrorSelector+"[60m]))", http.StatusOK,
			vectorBody(t, map[string]any{"value": -1.0}))
		installed := fake.install(testSettings)

		params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(labelMatchErrors), End: testEnd}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

		require.NoError(t, verifyErr)
		require.Equal(t, schematypes.WatchVerificationInvalidSamples, verification.Result.Failure)
		require.True(t, verification.Result.ZeroTraffic())
	})

	t.Run("error labels on a series without requests in the hour verify", func(t *testing.T) {
		fake := newFakeGrafana(t)
		healthy := vectorBody(t,
			map[string]any{"status": "200", "value": 50.0},
			map[string]any{"status": "500", "outcome": "error", "value": 0.0},
		)
		fake.respondToQuery("prometheus", "/api/v1/query", verificationRequests, http.StatusOK, healthy)
		errorSelector := `http_requests_total{service="checkout\"} or up{a=\"", env="production", status=~"5..", outcome="error"}`
		fake.respondToQuery("prometheus", "/api/v1/query", "sum(increase("+errorSelector+"[60m]))", http.StatusOK, vectorBody(t))
		installed := fake.install(testSettings)

		params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(twoErrorLabels), End: testEnd}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

		require.NoError(t, verifyErr)
		require.True(t, verification.Result.Verified())
		require.Zero(t, verification.Result.Errors)
	})

	t.Run("a failed read stores a reason, never the provider's message", func(t *testing.T) {
		fake := newFakeGrafana(t)
		fake.respond("prometheus", "/api/v1/query", http.StatusBadRequest, `{"status":"error","error":"parse error"}`)
		installed := fake.install(testSettings)

		params := integrations.WatchMetricVerifyParams{Definition: watchDefinition(labelMatchErrors), End: testEnd}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

		require.NoError(t, verifyErr)
		require.Equal(t, schematypes.WatchVerificationReadFailed, verification.Result.Failure)
		require.Equal(t, string(integrations.WatchReadRejected), verification.Result.FailureDetail)
		require.ErrorContains(t, verification.ReadErr, "parse error", "the provider's message is kept for logs")
	})
}

func TestReadWatchBuckets(t *testing.T) {
	start := testEnd.Add(-15 * time.Minute)
	bucketEnd := func(n int) time.Time {
		return start.Add(time.Duration(n) * 5 * time.Minute)
	}

	cases := map[string]struct {
		errors     schematypes.WatchErrorDefinition
		errorQuery string
	}{
		"label_match":      {labelMatchErrors, "sum(increase(" + watchLabelErrorSelector + "[5m]))"},
		"separate_counter": {separateCounterErrors, "sum(increase(" + watchCounterErrorSelector + "[5m]))"},
	}
	for name, tc := range cases {
		t.Run(name+" reads the request and error sums of each bucket", func(t *testing.T) {
			fake := newFakeGrafana(t)
			requestQuery := "sum(increase(" + watchRequestSelector + "[5m]))"
			// The first bucket has requests and errors, the second requests and no error series, the third no
			// request series.
			requests := matrixBody(t, testSeries{points: map[time.Time]float64{bucketEnd(1): 120.5, bucketEnd(2): 80}})
			errors := matrixBody(t, testSeries{points: map[time.Time]float64{bucketEnd(1): 6.25}})
			fake.respondToQuery("prometheus", "/api/v1/query_range", requestQuery, http.StatusOK, requests)
			fake.respondToQuery("prometheus", "/api/v1/query_range", tc.errorQuery, http.StatusOK, errors)
			installed := fake.install(testSettings)

			params := integrations.WatchBucketReadParams{Definition: watchDefinition(tc.errors), Datasource: "prometheus:prometheus", Start: start, End: testEnd}
			result, readErr := installed.ReadWatchBuckets(t.Context(), params)

			require.NoError(t, readErr)
			require.Equal(t, []integrations.WatchBucketCounts{
				{Start: start, End: bucketEnd(1), Requests: 120.5, Errors: 6.25},
				{Start: bucketEnd(1), End: bucketEnd(2), Requests: 80},
				{Start: bucketEnd(2), End: bucketEnd(3), Missing: true},
			}, result.Buckets)
			require.Len(t, fake.requests, 2)
			for _, request := range fake.requests {
				query := request.URL.Query()
				require.Equal(t, formatTime(bucketEnd(1)), query.Get("start"), "each bucket is read at its end")
				require.Equal(t, formatTime(testEnd), query.Get("end"))
				require.Equal(t, "300", query.Get("step"))
			}
			require.Equal(t, requestQuery, result.RequestRead.Query)
			require.Equal(t, tc.errorQuery, result.ErrorRead.Query)
			require.NotEmpty(t, result.RequestRead.ExploreURL)
		})
	}

	t.Run("an invalid count makes its bucket invalid", func(t *testing.T) {
		fake := newFakeGrafana(t)
		requestQuery := "sum(increase(" + watchRequestSelector + "[5m]))"
		errorQuery := "sum(increase(" + watchLabelErrorSelector + "[5m]))"
		requests := matrixBody(t, testSeries{points: map[time.Time]float64{bucketEnd(1): math.NaN(), bucketEnd(2): 80, bucketEnd(3): 10}})
		errors := matrixBody(t, testSeries{points: map[time.Time]float64{bucketEnd(2): math.Inf(1)}})
		fake.respondToQuery("prometheus", "/api/v1/query_range", requestQuery, http.StatusOK, requests)
		fake.respondToQuery("prometheus", "/api/v1/query_range", errorQuery, http.StatusOK, errors)
		installed := fake.install(testSettings)

		params := integrations.WatchBucketReadParams{Definition: watchDefinition(labelMatchErrors), Datasource: "prometheus:prometheus", Start: start, End: testEnd}
		result, readErr := installed.ReadWatchBuckets(t.Context(), params)

		require.NoError(t, readErr)
		require.Equal(t, []integrations.WatchBucketCounts{
			{Start: start, End: bucketEnd(1), Invalid: true},
			{Start: bucketEnd(1), End: bucketEnd(2), Invalid: true},
			{Start: bucketEnd(2), End: bucketEnd(3), Requests: 10},
		}, result.Buckets)
	})

	t.Run("a failed read returns its reads with a safe reason", func(t *testing.T) {
		fake := newFakeGrafana(t)
		requestQuery := "sum(increase(" + watchRequestSelector + "[5m]))"
		fake.respondToQuery("prometheus", "/api/v1/query_range", requestQuery, http.StatusBadRequest, `{"status":"error","error":"bad query"}`)
		installed := fake.install(testSettings)

		params := integrations.WatchBucketReadParams{Definition: watchDefinition(labelMatchErrors), Datasource: "prometheus:prometheus", Start: start, End: testEnd}
		result, readErr := installed.ReadWatchBuckets(t.Context(), params)

		require.Error(t, readErr)
		require.Equal(t, integrations.WatchReadRejected, result.FailureReason)
		require.Equal(t, requestQuery, result.RequestRead.Query)
		require.Nil(t, result.ErrorRead, "the error query is not sent after the request query fails")
	})

	t.Run("a read of another datasource than the verified one is refused", func(t *testing.T) {
		fake := newFakeGrafana(t)
		installed := fake.install(testSettings)
		params := integrations.WatchBucketReadParams{Definition: watchDefinition(labelMatchErrors), Datasource: "prometheus:previous", Start: start, End: testEnd}
		_, readErr := installed.ReadWatchBuckets(t.Context(), params)
		require.ErrorIs(t, readErr, integrations.ErrWatchDatasourceChanged)
		require.Empty(t, fake.requests)
	})

	t.Run("a range of partial buckets is refused", func(t *testing.T) {
		installed := newFakeGrafana(t).install(testSettings)
		params := integrations.WatchBucketReadParams{Definition: watchDefinition(labelMatchErrors), Datasource: "prometheus:prometheus", Start: start.Add(time.Minute), End: testEnd}
		_, readErr := installed.ReadWatchBuckets(t.Context(), params)
		require.Error(t, readErr)
	})
}

func TestMeasureRead(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	previousProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	t.Cleanup(func() { otel.SetTracerProvider(previousProvider) })
	metrics := test.RecordMetrics(t)

	provider := attribute.String("provider", ProviderName)
	readSpan := func(operation string) sdktrace.ReadOnlySpan {
		for _, span := range spans.Ended() {
			attrs := attribute.NewSet(span.Attributes()...)
			value, _ := attrs.Value("operation")
			if span.Name() == "provider.read" && value.AsString() == operation {
				return span
			}
		}
		return nil
	}

	t.Run("a successful read records its duration and size on a span", func(t *testing.T) {
		operation := attribute.String("operation", "succeeds")
		readErr := measureRead(t.Context(), "succeeds", func(context.Context) (int, error) {
			return 7, nil
		})

		require.NoError(t, readErr)
		require.EqualValues(t, 1, metrics.Count("rezible.backend.provider.read.duration", provider, operation, attribute.String("outcome", "succeeded")))
		require.EqualValues(t, 1, metrics.Count("rezible.backend.provider.read.result_size", provider, operation))
		require.EqualValues(t, 7, metrics.Sum("rezible.backend.provider.read.result_size", provider, operation))
		span := readSpan("succeeds")
		require.NotNil(t, span)
		require.Subset(t, span.Attributes(), []attribute.KeyValue{provider, operation})
		require.Equal(t, codes.Unset, span.Status().Code)
	})

	t.Run("a failed read returns its error and records no size", func(t *testing.T) {
		operation := attribute.String("operation", "fails")
		providerErr := errors.New("provider unavailable")
		readErr := measureRead(t.Context(), "fails", func(context.Context) (int, error) {
			return 0, providerErr
		})

		require.Same(t, providerErr, readErr)
		require.EqualValues(t, 1, metrics.Count("rezible.backend.provider.read.duration", provider, operation, attribute.String("outcome", "failed")))
		require.Zero(t, metrics.Count("rezible.backend.provider.read.result_size", provider, operation))
		span := readSpan("fails")
		require.NotNil(t, span)
		require.Equal(t, codes.Error, span.Status().Code)
	})

	t.Run("reads count towards a turn only inside its tally", func(t *testing.T) {
		ctx, totals := rezai.WithTurnUsage(t.Context())
		succeed := func(context.Context) (int, error) { return 1, nil }
		fail := func(context.Context) (int, error) { return 0, errors.New("provider unavailable") }

		require.NoError(t, measureRead(ctx, "in_turn", succeed))
		require.Error(t, measureRead(ctx, "in_turn", fail))
		require.NoError(t, measureRead(t.Context(), "outside_turn", succeed))

		require.Equal(t, 2, totals().Reads)
	})
}
