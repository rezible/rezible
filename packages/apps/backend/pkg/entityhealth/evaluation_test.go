package entityhealth

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
)

var testActivation = time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

// at is the time on the day of the example, at hour:minute.
func at(hour, minute int) time.Time {
	return time.Date(2026, 5, 1, hour, minute, 0, 0, time.UTC)
}

// errorRatioConfig is the example's objective: at most maxRatio errors with at least 100 requests per bucket.
func errorRatioConfig(maxRatio float64) schematypes.EntityHealthCheckConfig {
	return schematypes.EntityHealthCheckConfig{
		Kind: schematypes.EntityHealthCheckRequestErrorRatio,
		RequestErrorRatio: &schematypes.RequestErrorRatioObjectiveConfig{
			IntegrationID: uuid.New(),
			Datasource:    "prometheus:metrics",
			Read: schematypes.RequestErrorRatioRead{
				RequestMetric:   "http_requests_total",
				ServiceMatchers: []schematypes.WatchLabelMatcher{{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: "checkout"}},
				Errors: schematypes.WatchErrorDefinition{
					Kind:          schematypes.WatchErrorLabelMatch,
					ErrorMatchers: []schematypes.WatchLabelMatcher{{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."}},
				},
			},
			MaxErrorRatio: maxRatio,
			MinRequests:   DefaultMinRequests,
		},
	}
}

// counted is a bucket with the counts.
func counted(errors, requests float64) *BucketCounts {
	return &BucketCounts{Requests: requests, Errors: errors}
}

// readingOf is a successful read of the window returning the buckets; a nil bucket is one the read did not return.
func readingOf(window Window, older, newer *BucketCounts) Reading {
	read := &RequestErrorRatioReading{}
	for i, bucket := range []*BucketCounts{older, newer} {
		if bucket == nil {
			continue
		}
		placed := *bucket
		placed.Start = window.Start.Add(time.Duration(i) * 5 * time.Minute)
		placed.End = placed.Start.Add(5 * time.Minute)
		read.Buckets = append(read.Buckets, placed)
	}
	return Reading{Window: window, RequestErrorRatio: read}
}

func evaluate(t *testing.T, config schematypes.EntityHealthCheckConfig, reading Reading) *Assessment {
	t.Helper()
	assessment, evaluateErr := Evaluate(config, reading)
	require.NoError(t, evaluateErr)
	return assessment
}

func TestEvaluateBuckets(t *testing.T) {
	window := Window{Start: at(10, 0), End: at(10, 10)}
	pass := counted(5, 1000)
	cases := map[string]struct {
		bucket *BucketCounts
		result schematypes.RequestErrorRatioBucketResult
		reason schematypes.EntityHealthReason
		counts bool
	}{
		"a ratio under the maximum passes":          {counted(5, 1000), schematypes.RequestErrorRatioBucketPass, "", true},
		"a ratio equal to the maximum passes":       {counted(10, 1000), schematypes.RequestErrorRatioBucketPass, "", true},
		"a ratio over the maximum breaches":         {counted(10.5, 1000), schematypes.RequestErrorRatioBucketBreach, "", true},
		"fractional counts are kept":                {counted(1.25, 100.5), schematypes.RequestErrorRatioBucketBreach, "", true},
		"an absent error series is no errors":       {counted(0, 1000), schematypes.RequestErrorRatioBucketPass, "", true},
		"traffic at the minimum is enough":          {counted(1, 100), schematypes.RequestErrorRatioBucketPass, "", true},
		"traffic below the minimum is a gap":        {counted(99, 99.9), schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonInsufficientTraffic, true},
		"zero traffic is a gap":                     {counted(0, 0), schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonInsufficientTraffic, true},
		"a missing request series has no signal":    {&BucketCounts{Missing: true}, schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonNoSignal, false},
		"a bucket the provider found invalid":       {&BucketCounts{Invalid: true}, schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonInvalidCounts, false},
		"a negative count":                          {counted(-1, 1000), schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonInvalidCounts, false},
		"a non-finite count":                        {counted(1, math.Inf(1)), schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonInvalidCounts, false},
		"a NaN count":                               {counted(math.NaN(), 1000), schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonInvalidCounts, false},
		"more errors than requests":                 {counted(1001, 1000), schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonInvalidCounts, true},
		"a bucket the read did not return is a gap": {nil, schematypes.RequestErrorRatioBucketGap, schematypes.EntityHealthReasonIncompleteRange, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assessment := evaluate(t, errorRatioConfig(0.01), readingOf(window, pass, tc.bucket))

			newer := assessment.Evidence.RequestErrorRatio.Newer
			require.Equal(t, tc.result, newer.Result)
			require.Equal(t, tc.reason, newer.Reason)
			require.Equal(t, at(10, 5), newer.Start)
			require.Equal(t, at(10, 10), newer.End)
			if tc.counts {
				require.Equal(t, tc.bucket.Requests, *newer.Requests)
				require.Equal(t, tc.bucket.Errors, *newer.Errors)
			} else {
				require.Nil(t, newer.Requests, "counts that are not valid are left absent")
				require.Nil(t, newer.Errors)
			}
		})
	}
}

func TestEvaluatePairs(t *testing.T) {
	window := Window{Start: at(10, 0), End: at(10, 10)}
	pass, breach, low, missing := counted(5, 1000), counted(30, 1000), counted(0, 40), &BucketCounts{Missing: true}
	cases := map[string]struct {
		older, newer *BucketCounts
		verdict      schematypes.EntityHealthVerdict
		reasons      []schematypes.EntityHealthReason
		sufficient   bool
	}{
		"pass then pass":     {pass, pass, schematypes.EntityHealthHealthy, nil, true},
		"breach then breach": {breach, breach, schematypes.EntityHealthUnhealthy, nil, true},
		"pass then breach": {pass, breach, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonPendingConfirmation}, true},
		"breach then pass": {breach, pass, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonPossibleRecovery}, true},
		"a gap then a pass": {low, pass, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonInsufficientTraffic}, false},
		"a gap then a breach": {missing, breach, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonNoSignal}, false},
		"a pass then a gap": {pass, missing, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonNoSignal}, false},
		"a breach then a gap": {breach, low, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonInsufficientTraffic}, false},
		"two gaps keep both reasons": {missing, low, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonNoSignal, schematypes.EntityHealthReasonInsufficientTraffic}, false},
		"two gaps for one reason keep it once": {low, low, schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonInsufficientTraffic}, false},
		"low traffic on both buckets is never pooled": {counted(0, 60), counted(5, 60), schematypes.EntityHealthUnknown,
			[]schematypes.EntityHealthReason{schematypes.EntityHealthReasonInsufficientTraffic}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assessment := evaluate(t, errorRatioConfig(0.01), readingOf(window, tc.older, tc.newer))

			require.Equal(t, tc.verdict, assessment.Verdict)
			require.Equal(t, tc.reasons, assessment.Reasons)
			require.Equal(t, tc.sufficient, assessment.Sufficient)
			require.Equal(t, at(10, 10), assessment.EvidenceAt)
			require.Equal(t, at(10, 30), assessment.ValidUntil)
		})
	}
}

func TestEvaluateFailedRead(t *testing.T) {
	window := Window{Start: at(10, 0), End: at(10, 10)}
	readID := uuid.New()
	// The request query succeeded and the error query failed: the buckets returned are not judged.
	reading := readingOf(window, counted(5, 1000), counted(5, 1000))
	reading.RequestErrorRatio.Failure = "timeout"
	reading.RequestErrorRatio.ProviderReadID = &readID

	assessment := evaluate(t, errorRatioConfig(0.01), reading)

	require.Equal(t, schematypes.EntityHealthUnknown, assessment.Verdict)
	require.Equal(t, []schematypes.EntityHealthReason{"timeout"}, assessment.Reasons)
	require.False(t, assessment.Sufficient)
	require.Equal(t, at(10, 10), assessment.EvidenceAt, "a failed read has the window's evidence time")
	require.Equal(t, at(10, 30), assessment.ValidUntil)
	evidence := assessment.Evidence.RequestErrorRatio
	require.Equal(t, &readID, evidence.ProviderReadID)
	for _, bucket := range []schematypes.RequestErrorRatioBucket{evidence.Older, evidence.Newer} {
		require.Equal(t, schematypes.RequestErrorRatioBucketGap, bucket.Result)
		require.Nil(t, bucket.Requests)
	}
}

func TestEvaluateRejects(t *testing.T) {
	window := Window{Start: at(10, 0), End: at(10, 10)}
	valid := readingOf(window, counted(5, 1000), counted(5, 1000))
	cases := map[string]struct {
		edit    func(*schematypes.EntityHealthCheckConfig)
		reading Reading
	}{
		"an unknown kind": {func(c *schematypes.EntityHealthCheckConfig) {
			c.Kind = "latency"
		}, valid},
		"a kind without its configuration": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio = nil
		}, valid},
		"a reading without the kind's payload": {func(*schematypes.EntityHealthCheckConfig) {}, Reading{Window: window}},
		"a window of one bucket": {func(*schematypes.EntityHealthCheckConfig) {},
			Reading{Window: Window{Start: at(10, 0), End: at(10, 5)}, RequestErrorRatio: valid.RequestErrorRatio}},
		"a maximum ratio over one": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio.MaxErrorRatio = 1.5
		}, valid},
		"a negative maximum ratio": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio.MaxErrorRatio = -0.1
		}, valid},
		"a NaN maximum ratio": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio.MaxErrorRatio = math.NaN()
		}, valid},
		"no minimum request count": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio.MinRequests = 0
		}, valid},
		"no installation": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio.IntegrationID = uuid.Nil
		}, valid},
		"no verified datasource": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio.Datasource = ""
		}, valid},
		"a read without service matchers": {func(c *schematypes.EntityHealthCheckConfig) {
			c.RequestErrorRatio.Read.ServiceMatchers = nil
		}, valid},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			config := errorRatioConfig(0.01)
			tc.edit(&config)

			_, evaluateErr := Evaluate(config, tc.reading)

			require.Error(t, evaluateErr)
			require.Equal(t, errs.CodeInvalidInput, errs.CodeOf(evaluateErr))
		})
	}

	t.Run("the bounds of the maximum ratio are allowed", func(t *testing.T) {
		require.NoError(t, ValidateConfig(errorRatioConfig(0)))
		require.NoError(t, ValidateConfig(errorRatioConfig(1)))
	})
}
