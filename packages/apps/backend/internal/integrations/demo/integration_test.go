package demoprovider

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/watches"
)

func TestDemoRequestErrorRatio(t *testing.T) {
	installedAt := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	installed := &InstalledIntegration{intg: &ent.Integration{CreatedAt: installedAt}}
	unknownService := demoSearchAPIErrorRatio()
	unknownService.ServiceMatchers = []schematypes.WatchLabelMatcher{{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: "checkout"}}
	idle := demoSearchAPIErrorRatio()
	idle.ServiceMatchers = []schematypes.WatchLabelMatcher{{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: demoIdleService}}
	resetting := demoSearchAPIErrorRatio()
	resetting.ServiceMatchers = []schematypes.WatchLabelMatcher{{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: demoResettingService}}
	start := installedAt.Add(-time.Hour)
	end := start.Add(2 * watches.BucketSize)
	verify := func(t *testing.T, definition schematypes.RequestErrorRatioRead) schematypes.WatchVerification {
		t.Helper()
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), integrations.WatchMetricVerifyParams{Definition: definition, End: installedAt})
		require.NoError(t, verifyErr)
		return verification.Result
	}

	t.Run("the Search API series verify", func(t *testing.T) {
		params := integrations.WatchMetricVerifyParams{Definition: demoSearchAPIErrorRatio(), End: installedAt}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

		require.NoError(t, verifyErr)
		require.True(t, verification.Result.Verified())
		require.Equal(t, demoWatchDatasource, verification.Result.Datasource)
		require.Positive(t, verification.Result.Requests)
		require.False(t, verification.Result.ZeroTraffic())
	})

	t.Run("the sample shows only the labels the definition names", func(t *testing.T) {
		params := integrations.WatchMetricVerifyParams{Definition: demoSearchAPIErrorRatio(), End: installedAt}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)
		require.NoError(t, verifyErr)
		require.Equal(t, []map[string]string{{"service": demoSearchAPI, demoStatusLabel: "200"}}, verification.SeriesSample)

		separate := demoSearchAPIErrorRatio()
		separate.Errors = schematypes.WatchErrorDefinition{Kind: schematypes.WatchErrorSeparateCounter, ErrorMetric: "http_errors_total"}
		params.Definition = separate
		counted, countedErr := installed.VerifyWatchMetric(t.Context(), params)
		require.NoError(t, countedErr)
		require.Equal(t, []map[string]string{{"service": demoSearchAPI}}, counted.SeriesSample, "without an error label only the service matcher's label remains")

		params.Definition = unknownService
		missing, missingErr := installed.VerifyWatchMetric(t.Context(), params)
		require.NoError(t, missingErr)
		require.Empty(t, missing.SeriesSample)
	})

	t.Run("the idle standby is zero traffic and verifies after the error checks", func(t *testing.T) {
		result := verify(t, idle)

		require.True(t, result.Verified())
		require.True(t, result.ZeroTraffic())
		require.Equal(t, 1, result.SeriesCount)
	})

	t.Run("an error label the series lack fails, with zero traffic or not", func(t *testing.T) {
		for _, definition := range []schematypes.RequestErrorRatioRead{demoSearchAPIErrorRatio(), idle} {
			definition.Errors.ErrorMatchers = []schematypes.WatchLabelMatcher{{Label: "outcome", Op: schematypes.WatchMatcherOpEq, Value: "error"}}
			result := verify(t, definition)

			require.Equal(t, schematypes.WatchVerificationErrorLabelAbsent, result.Failure)
			require.Equal(t, "outcome", result.FailureDetail)
		}
	})

	t.Run("a separate error counter is unknown", func(t *testing.T) {
		separate := idle
		separate.Errors = schematypes.WatchErrorDefinition{Kind: schematypes.WatchErrorSeparateCounter, ErrorMetric: "http_errors_total"}
		result := verify(t, separate)

		require.Equal(t, schematypes.WatchVerificationUnknownErrorMetric, result.Failure)
		require.Equal(t, "http_errors_total", result.FailureDetail)
		require.True(t, result.ZeroTraffic())
	})

	t.Run("a negative request count is invalid samples", func(t *testing.T) {
		result := verify(t, resetting)

		require.Equal(t, schematypes.WatchVerificationInvalidSamples, result.Failure)
		require.Zero(t, result.SeriesCount, "an invalid count is neither matched series nor zero traffic")
		require.False(t, result.ZeroTraffic())
	})

	t.Run("another service has no request series", func(t *testing.T) {
		params := integrations.WatchMetricVerifyParams{Definition: unknownService, End: installedAt}
		verification, verifyErr := installed.VerifyWatchMetric(t.Context(), params)

		require.NoError(t, verifyErr)
		require.Equal(t, schematypes.WatchVerificationNoRequestSeries, verification.Result.Failure)
		require.Equal(t, demoWatchDatasource, verification.Result.Datasource)
	})

	t.Run("a two-bucket read sends one request and one error query", func(t *testing.T) {
		params := integrations.WatchBucketReadParams{Definition: demoSearchAPIErrorRatio(), Datasource: demoWatchDatasource, Start: start, End: end}
		result, readErr := installed.ReadWatchBuckets(t.Context(), params)

		require.NoError(t, readErr)
		require.Len(t, result.Buckets, 2)
		for _, bucket := range result.Buckets {
			require.False(t, bucket.Missing)
			require.Positive(t, bucket.Requests)
		}
		require.Equal(t, `sum(increase(http_requests_total{service="search-api"}[5m]))`, result.RequestRead.Query)
		require.Equal(t, `sum(increase(http_requests_total{service="search-api", status=~"5.."}[5m]))`, result.ErrorRead.Query)
		require.Equal(t, start, result.RequestRead.Start)
		require.Equal(t, end, result.RequestRead.End)
		require.Empty(t, result.FailureReason)
	})

	t.Run("another service's buckets are missing, never zero traffic", func(t *testing.T) {
		params := integrations.WatchBucketReadParams{Definition: unknownService, Datasource: demoWatchDatasource, Start: start, End: end}
		result, readErr := installed.ReadWatchBuckets(t.Context(), params)

		require.NoError(t, readErr)
		require.Len(t, result.Buckets, 2)
		for _, bucket := range result.Buckets {
			require.True(t, bucket.Missing)
		}
	})

	t.Run("the idle standby's buckets are zero traffic, not missing", func(t *testing.T) {
		params := integrations.WatchBucketReadParams{Definition: idle, Datasource: demoWatchDatasource, Start: start, End: end}
		result, readErr := installed.ReadWatchBuckets(t.Context(), params)

		require.NoError(t, readErr)
		require.Len(t, result.Buckets, 2)
		for _, bucket := range result.Buckets {
			require.False(t, bucket.Missing)
			require.Zero(t, bucket.Requests)
		}
	})

	t.Run("a negative count makes its bucket invalid", func(t *testing.T) {
		params := integrations.WatchBucketReadParams{Definition: resetting, Datasource: demoWatchDatasource, Start: start, End: end}
		result, readErr := installed.ReadWatchBuckets(t.Context(), params)

		require.NoError(t, readErr)
		require.Equal(t, []integrations.WatchBucketCounts{
			{Start: start, End: start.Add(watches.BucketSize), Invalid: true},
			{Start: start.Add(watches.BucketSize), End: end, Invalid: true},
		}, result.Buckets)
	})

	t.Run("a read of another datasource is refused", func(t *testing.T) {
		params := integrations.WatchBucketReadParams{Definition: demoSearchAPIErrorRatio(), Datasource: "demo:other", Start: start, End: end}
		_, readErr := installed.ReadWatchBuckets(t.Context(), params)

		require.ErrorIs(t, readErr, integrations.ErrWatchDatasourceChanged)
	})
}
