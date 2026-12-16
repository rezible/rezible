package entityhealth

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

func TestBindingSame(t *testing.T) {
	integrationID, segmentID, otherSegmentID := uuid.New(), uuid.New(), uuid.New()
	service := schematypes.WatchLabelMatcher{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: "checkout"}
	env := schematypes.WatchLabelMatcher{Label: "env", Op: schematypes.WatchMatcherOpEq, Value: "production"}
	binding := func(edit func(*Binding)) Binding {
		b := Binding{
			IntegrationID: integrationID,
			Datasource:    "prometheus:metrics",
			SegmentID:     &segmentID,
			Read: schematypes.RequestErrorRatioRead{
				RequestMetric:   "http_requests_total",
				ServiceMatchers: []schematypes.WatchLabelMatcher{service, env},
				Errors: schematypes.WatchErrorDefinition{
					Kind:        schematypes.WatchErrorSeparateCounter,
					ErrorMetric: "http_errors_total",
				},
			},
		}
		if edit != nil {
			edit(&b)
		}
		return b
	}
	base := binding(nil)

	cases := []struct {
		name  string
		other Binding
		same  bool
	}{
		{"identical", binding(nil), true},
		{"matchers in another order", binding(func(b *Binding) {
			b.Read.ServiceMatchers = []schematypes.WatchLabelMatcher{env, service}
		}), true},
		{"empty error matchers equal absent ones", binding(func(b *Binding) {
			b.Read.Errors.ErrorMatchers = []schematypes.WatchLabelMatcher{}
		}), true},
		{"same segment by another pointer", binding(func(b *Binding) {
			copied := segmentID
			b.SegmentID = &copied
		}), true},
		{"another operator", binding(func(b *Binding) {
			b.Read.ServiceMatchers = []schematypes.WatchLabelMatcher{
				{Label: "service", Op: schematypes.WatchMatcherOpRegex, Value: "checkout"}, env,
			}
		}), false},
		{"another value", binding(func(b *Binding) {
			b.Read.ServiceMatchers = []schematypes.WatchLabelMatcher{
				{Label: "service", Op: schematypes.WatchMatcherOpEq, Value: "Checkout"}, env,
			}
		}), false},
		{"another segment", binding(func(b *Binding) { b.SegmentID = &otherSegmentID }), false},
		{"the whole environment", binding(func(b *Binding) { b.SegmentID = nil }), false},
		{"another datasource", binding(func(b *Binding) { b.Datasource = "prometheus:other" }), false},
		{"another installation", binding(func(b *Binding) { b.IntegrationID = uuid.New() }), false},
		{"another error counter", binding(func(b *Binding) { b.Read.Errors.ErrorMetric = "http_failures_total" }), false},
		{"another request counter", binding(func(b *Binding) { b.Read.RequestMetric = "grpc_requests_total" }), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.same, base.Same(tc.other))
			assert.Equal(t, tc.same, tc.other.Same(base))
		})
	}
}
