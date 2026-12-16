package evals

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/test"
)

func TestInstalledMetrics(t *testing.T) {
	const expression = `sum by (service) (rate(errors[5m])) > 0.05`
	metrics := &ScenarioMetrics{
		Rules: []ScenarioAlertingRule{{Name: "CheckoutHighErrorRate", Query: expression}, {Name: "Other", Query: "up == 0"}},
		Series: []ScenarioMetricSeries{
			{Expression: expression, Labels: map[string]string{"service": "checkout-api"}, Values: []ScenarioMetricValue{
				{From: *logsAt(-2 * time.Minute), To: *logsAt(-time.Minute), Value: 0.3},
				{From: *logsAt(0), To: *logsAt(time.Minute), Value: 0.4},
			}},
			{Expression: "up == 0", Labels: map[string]string{"service": "checkout-api"}, Values: []ScenarioMetricValue{
				{From: *logsAt(-time.Hour), To: *logsAt(time.Hour), Value: 1},
			}},
		},
	}
	config, encodeErr := json.Marshal(integrationConfig{InstallationRef: "metrics", Metrics: metrics})
	require.NoError(t, encodeErr)
	installed, installErr := NewIntegration(test.NewClock(logsReferenceTime), true).GetInstalledIntegration(evaluationInstallation("metrics", config))
	require.NoError(t, installErr)
	querier, isQuerier := installed.(integrations.MetricQuerier)
	require.True(t, isQuerier)
	require.NoError(t, querier.CheckMetricsAvailable())
	require.Equal(t, []string{integrations.CapabilityDeployments, integrations.CapabilityEnvironments, integrations.CapabilityMetrics}, installed.Capabilities(),
		"a scenario with metrics and no logs has no log source")
	if logs, readsLogs := installed.(integrations.LogQuerier); readsLogs {
		searchParams := integrations.LogSearchParams{Service: integrations.LogService{DisplayName: "checkout-api"}, Start: *logsAt(-time.Minute), End: *logsAt(0)}
		_, searchErr := logs.SearchLogs(t.Context(), searchParams)
		require.Error(t, searchErr, "its logs cannot be searched")
	}

	rules, rulesErr := querier.ListAlertingRules(t.Context(), "CheckoutHighErrorRate")
	require.NoError(t, rulesErr)
	require.Equal(t, []integrations.AlertingRule{{Name: "CheckoutHighErrorRate", Query: expression}}, rules)

	params := integrations.MetricRangeParams{Query: expression, Start: *logsAt(-2 * time.Minute), End: *logsAt(0), Step: time.Minute}
	result, queryErr := querier.QueryMetricRange(t.Context(), params)
	require.NoError(t, queryErr)
	require.Equal(t, []integrations.MetricSeries{{
		Labels: map[string]string{"service": "checkout-api"},
		Points: []integrations.MetricPoint{{Time: *logsAt(-2 * time.Minute), Value: 0.3}, {Time: *logsAt(0), Value: 0.4}},
	}}, result.Series, "a step no span covers has no point, and other expressions' series are not returned")
	require.Equal(t, expression, result.Read.Query)
	require.NotEmpty(t, result.Read.DataSourceUID)
}
