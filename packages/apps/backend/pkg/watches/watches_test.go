package watches

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
)

func TestValidateCheckConfig(t *testing.T) {
	eq := func(label, value string) schematypes.WatchLabelMatcher {
		return schematypes.WatchLabelMatcher{Label: label, Op: schematypes.WatchMatcherOpEq, Value: value}
	}
	valid := func() schematypes.WatchCheckConfig {
		return schematypes.WatchCheckConfig{
			Kind: schematypes.WatchCheckProviderRead,
			ProviderRead: &schematypes.WatchProviderReadCheck{
				IntegrationID: uuid.New(),
				Read:          schematypes.WatchReadErrorRatio,
				ErrorRatio: &schematypes.RequestErrorRatioRead{
					RequestMetric:   "http_requests_total",
					ServiceMatchers: []schematypes.WatchLabelMatcher{eq("service", "checkout"), eq("env", "production")},
					Errors: schematypes.WatchErrorDefinition{
						Kind:          schematypes.WatchErrorLabelMatch,
						ErrorMatchers: []schematypes.WatchLabelMatcher{{Label: "status", Op: schematypes.WatchMatcherOpRegex, Value: "5.."}},
					},
				},
			},
		}
	}
	cases := []struct {
		name  string
		edit  func(*schematypes.WatchCheckConfig, *schematypes.RequestErrorRatioRead)
		valid bool
	}{
		{"a label_match definition", func(*schematypes.WatchCheckConfig, *schematypes.RequestErrorRatioRead) {}, true},
		{"a separate_counter definition", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.Errors = schematypes.WatchErrorDefinition{Kind: schematypes.WatchErrorSeparateCounter, ErrorMetric: "http_errors_total"}
		}, true},
		{"an unknown kind of check", func(c *schematypes.WatchCheckConfig, _ *schematypes.RequestErrorRatioRead) {
			c.Kind = "log_count"
		}, false},
		{"a provider read without its settings", func(c *schematypes.WatchCheckConfig, _ *schematypes.RequestErrorRatioRead) {
			c.ProviderRead = nil
		}, false},
		{"an unknown read", func(c *schematypes.WatchCheckConfig, _ *schematypes.RequestErrorRatioRead) {
			c.ProviderRead.Read = "latency"
		}, false},
		{"an error ratio read without its settings", func(c *schematypes.WatchCheckConfig, _ *schematypes.RequestErrorRatioRead) {
			c.ProviderRead.ErrorRatio = nil
		}, false},
		{"no installation", func(c *schematypes.WatchCheckConfig, _ *schematypes.RequestErrorRatioRead) {
			c.ProviderRead.IntegrationID = uuid.Nil
		}, false},
		{"query text as the metric", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.RequestMetric = `up or vector(1)`
		}, false},
		{"query text as a label", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.ServiceMatchers[0].Label = `service="x"} or up{a`
		}, false},
		{"no service matchers", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.ServiceMatchers = nil
		}, false},
		{"nine service matchers", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			for len(r.ServiceMatchers) < 9 {
				r.ServiceMatchers = append(r.ServiceMatchers, eq("label", "value"))
			}
		}, false},
		{"a value over 200 characters", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.ServiceMatchers[0].Value = strings.Repeat("a", 201)
		}, false},
		{"an empty value", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.ServiceMatchers[0].Value = ""
		}, false},
		{"a regex that is not RE2", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.Errors.ErrorMatchers[0].Value = `(?=5)..`
		}, false},
		{"a metric name over 200 characters", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.RequestMetric = strings.Repeat("a", 201)
		}, false},
		{"label_match without error matchers", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.Errors.ErrorMatchers = nil
		}, false},
		{"separate_counter with error matchers", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.Errors.Kind = schematypes.WatchErrorSeparateCounter
			r.Errors.ErrorMetric = "http_errors_total"
		}, false},
		{"an unknown error kind", func(_ *schematypes.WatchCheckConfig, r *schematypes.RequestErrorRatioRead) {
			r.Errors.Kind = "promql"
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check := valid()
			tc.edit(&check, check.ProviderRead.ErrorRatio)
			validateErr := ValidateCheckConfig(check)
			if tc.valid {
				assert.NoError(t, validateErr)
				return
			}
			assert.Equal(t, errs.CodeInvalidInput, errs.CodeOf(validateErr))
		})
	}
}

func TestEligibility(t *testing.T) {
	verifiedAt := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	current := "prometheus:current"
	previous := "prometheus:previous"
	verified := func() EligibilityInput {
		return EligibilityInput{
			VerifiedAt:   &verifiedAt,
			Verification: schematypes.WatchVerification{CheckedAt: verifiedAt, Datasource: current},
			Datasource:   current,
		}
	}
	cases := []struct {
		name string
		edit func(*EligibilityInput)
		want rez.WatchReadEligibility
	}{
		{"a verified watch", func(*EligibilityInput) {}, rez.WatchReadEligible},
		{"a watch whose installation cannot read", func(in *EligibilityInput) {
			in.Datasource = ""
		}, rez.WatchReadInstallationUnavailable},
		{"a watch whose installation was removed", func(in *EligibilityInput) {
			in.IntegrationRemoved = true
			in.Datasource = ""
		}, rez.WatchReadIntegrationRemoved},
		{"a failed verification", func(in *EligibilityInput) {
			in.VerifiedAt = nil
			in.Verification.Failure = schematypes.WatchVerificationNoRequestSeries
		}, rez.WatchReadNotVerified},
		{"a verification of another datasource", func(in *EligibilityInput) {
			in.Verification.Datasource = previous
		}, rez.WatchReadStaleDatasource},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := verified()
			tc.edit(&in)
			assert.Equal(t, tc.want, Eligibility(in))
		})
	}
}
