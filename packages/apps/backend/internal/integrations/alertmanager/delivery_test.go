package alertmanager

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
)

var (
	testInstallationID = uuid.MustParse("6f1c9a52-3a7e-4c8b-9a51-1d2e3f405162")
	testReceivedAt     = time.Date(2026, 6, 1, 10, 4, 30, 0, time.UTC)
	defaultSettings    = &installationSettings{serviceLabels: defaultServiceLabels, environmentLabels: defaultEnvironmentLabels}
)

func testAlert(status string, labels map[string]string) map[string]any {
	alert := map[string]any{
		"status":       status,
		"labels":       labels,
		"annotations":  map[string]string{"summary": "Checkout errors above 5%", "description": "5xx rate is 12%"},
		"startsAt":     "2026-06-01T10:00:00Z",
		"endsAt":       "0001-01-01T00:00:00Z",
		"generatorURL": "http://prometheus/graph?g0.expr=rate",
		"fingerprint":  "c0ffee",
	}
	if status == projections.AlertStateResolved {
		alert["endsAt"] = "2026-06-01T10:03:00Z"
	}
	return alert
}

func testPayload(alerts ...map[string]any) map[string]any {
	return map[string]any{
		"version":         "4",
		"status":          "firing",
		"truncatedAlerts": 0,
		"alerts":          alerts,
	}
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	encoded, encodeErr := json.Marshal(v)
	require.NoError(t, encodeErr)
	return encoded
}

type DeliverySuite struct {
	test.Suite
}

func TestDeliverySuite(t *testing.T) {
	suite.Run(t, &DeliverySuite{Suite: test.NewSuite()})
}

// testDelivery is a mapped delivery with its events, every alert placed in one watched environment.
type testDelivery struct {
	*mappedDelivery
	events []rez.ProviderEvent
}

var testEnvironmentID = uuid.MustParse("0b7a3c1e-2d4f-4a6b-8c9d-0e1f2a3b4c5d")

func (s *DeliverySuite) mapTestDelivery(settings *installationSettings, payload map[string]any, receivedAt time.Time) *testDelivery {
	s.T().Helper()
	delivery, mapErr := mapDelivery(testInstallationID, settings, encode(s.T(), payload), receivedAt)
	s.Require().NoError(mapErr)
	reported := delivery.reportedEnvironmentScopes()
	envScopes := make([]rez.EventEnvironmentScope, len(reported))
	for i, reportedScope := range reported {
		envScopes[i] = rez.EventEnvironmentScope{
			Reported: reportedScope,
			Resolved: &rez.ResolvedEnvironmentScope{
				EnvironmentID: testEnvironmentID,
				WatchMode:     environment.WatchModeWatched,
			},
		}
	}
	events, eventsErr := delivery.events(envScopes)
	s.Require().NoError(eventsErr)
	return &testDelivery{mappedDelivery: delivery, events: events}
}

// normalize maps a provider event to its normalized alert instance attributes.
func (s *DeliverySuite) normalize(event rez.ProviderEvent) (string, time.Time, projections.AlertInstanceEventAttributes) {
	s.T().Helper()
	normalized, processErr := EventProcessor{}.ProcessProviderEvent(s.T().Context(), event)
	s.Require().NoError(processErr)
	s.Require().Len(normalized, 1)
	var attrs projections.AlertInstanceEventAttributes
	s.Require().NoError(json.Unmarshal(normalized[0].Attributes, &attrs))
	s.Require().Equal(projections.KindAlertInstance, normalized[0].Kind)
	s.Require().Equal(event.ProviderEventRef, normalized[0].ProviderEventRef)
	return normalized[0].ProviderResourceRef, normalized[0].OccurredAt, attrs
}

func (s *DeliverySuite) TestMapFiringAndResolvedAlerts() {
	labels := map[string]string{"alertname": "HighErrorRate", "service": "checkout-api", "severity": "page"}
	payload := testPayload(testAlert("firing", labels), testAlert("resolved", labels))
	// The group status does not stand in for each alert's status.
	payload["status"] = "resolved"
	delivery := s.mapTestDelivery(defaultSettings, payload, testReceivedAt)
	s.Require().Empty(delivery.skipped)
	s.Require().Len(delivery.events, 2)

	firing := delivery.events[0]
	s.Require().Equal(ProviderName, firing.Provider)
	s.Require().Equal(testInstallationID.String(), firing.ProviderNamespace)
	s.Require().Equal(sourceAlerts, firing.ProviderEventSource)
	s.Require().Equal(testReceivedAt, firing.ReceivedAt)

	definitionRef, occurredAt, attrs := s.normalize(firing)
	s.Require().Equal("HighErrorRate", attrs.Title)
	s.Require().Equal("Checkout errors above 5%", attrs.Summary)
	s.Require().Equal("5xx rate is 12%", attrs.Description)
	s.Require().Equal("http://prometheus/graph?g0.expr=rate", attrs.Definition)
	s.Require().Equal(projections.AlertStateFiring, attrs.State)
	s.Require().Equal("c0ffee", attrs.InstanceID)
	s.Require().Equal(labels, attrs.Labels)
	s.Require().Equal("critical", attrs.Severity)
	s.Require().Equal("page", attrs.SeverityRef)
	s.Require().Equal(time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC), attrs.StartedAt)
	s.Require().Nil(attrs.EndedAt, "a firing alert's endsAt is not a resolution")
	s.Require().Nil(attrs.ResolutionTimeoutSeconds)
	s.Require().Equal(testReceivedAt, occurredAt)
	expectedService := projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          ProviderName,
			ProviderNamespace: testInstallationID.String(),
			ResourceRef:       "service:checkout-api",
		},
		Category:    kne.CategoryContainer,
		Kind:        "service",
		DisplayName: "checkout-api",
		LinkingAttributes: projections.LinkingAttributes{
			"service.name": "checkout-api",
		},
	}
	s.Require().Equal([]projections.EntityObservation{expectedService}, attrs.ObservedEntities)

	resolvedRef, resolvedAt, resolved := s.normalize(delivery.events[1])
	endedAt := time.Date(2026, 6, 1, 10, 3, 0, 0, time.UTC)
	s.Require().Equal(definitionRef, resolvedRef)
	s.Require().Equal(projections.AlertStateResolved, resolved.State)
	s.Require().Equal(&endedAt, resolved.EndedAt)
	s.Require().Equal(endedAt, resolvedAt)
}

func (s *DeliverySuite) TestMapSeverity() {
	cases := map[string]string{
		"critical": "critical", "PAGE": "critical", "p1": "critical", "Sev1": "critical", "high": "critical",
		"warning": "warning", "warn": "warning", "p2": "warning", "P3": "warning", "medium": "warning",
		"info": "info", "none": "info", "low": "info", "p4": "info", "p5": "info",
		"": "unknown", "error": "unknown", "sev2": "unknown",
	}
	for raw, expected := range cases {
		s.Require().Equal(expected, string(mapSeverity(raw)), "severity %q", raw)
	}
}

func (s *DeliverySuite) TestMapSkipsInvalidAlerts() {
	valid := testAlert("firing", map[string]string{"alertname": "HighErrorRate"})
	withChange := func(change func(map[string]any)) map[string]any {
		alert := testAlert("firing", map[string]string{"alertname": "HighErrorRate"})
		change(alert)
		return alert
	}
	invalid := []map[string]any{
		withChange(func(a map[string]any) { a["labels"] = map[string]string{"service": "checkout"} }),
		withChange(func(a map[string]any) { a["labels"] = map[string]string{"alertname": " "} }),
		withChange(func(a map[string]any) { a["labels"] = map[string]any{"alertname": 5} }),
		withChange(func(a map[string]any) { delete(a, "fingerprint") }),
		withChange(func(a map[string]any) { a["status"] = "pending" }),
		withChange(func(a map[string]any) { a["startsAt"] = "yesterday" }),
		withChange(func(a map[string]any) { a["startsAt"] = "0001-01-01T00:00:00Z" }),
		withChange(func(a map[string]any) { a["status"] = "resolved"; a["endsAt"] = "0001-01-01T00:00:00Z" }),
		withChange(func(a map[string]any) { a["status"] = "resolved"; a["endsAt"] = "2026-06-01T09:59:59Z" }),
	}
	alerts := append([]map[string]any{valid}, invalid...)
	delivery := s.mapTestDelivery(defaultSettings, testPayload(alerts...), testReceivedAt)

	s.Require().Len(delivery.events, 1)
	s.Require().Len(delivery.skipped, len(invalid))
	for _, skipped := range delivery.skipped {
		s.Require().NotEmpty(skipped.reason)
	}
	s.Require().Equal("c0ffee", delivery.skipped[0].fingerprint, "a skipped alert reports its fingerprint")
	s.Require().Empty(delivery.skipped[3].fingerprint)
}

func (s *DeliverySuite) TestMapRejectsInvalidPayloads() {
	payloads := map[string]string{
		"not json":         `{"version":`,
		"version 3":        `{"version":"3","alerts":[]}`,
		"no version":       `{"alerts":[]}`,
		"no alerts":        `{"version":"4"}`,
		"null alerts":      `{"version":"4","alerts":null}`,
		"alerts not array": `{"version":"4","alerts":{}}`,
	}
	for name, payload := range payloads {
		_, mapErr := mapDelivery(testInstallationID, defaultSettings, []byte(payload), testReceivedAt)
		s.Require().Error(mapErr, name)
	}

	delivery, mapErr := mapDelivery(testInstallationID, defaultSettings, []byte(`{"version":"4","alerts":[],"extra":true}`), testReceivedAt)
	s.Require().NoError(mapErr, "unknown fields are ignored")
	s.Require().Empty(delivery.alerts)
}

func (s *DeliverySuite) TestMapTruncatedPayloadKeepsItsAlerts() {
	payload := testPayload(testAlert("firing", map[string]string{"alertname": "HighErrorRate"}))
	payload["truncatedAlerts"] = 3
	delivery := s.mapTestDelivery(defaultSettings, payload, testReceivedAt)
	s.Require().Equal(3, delivery.truncatedAlerts)
	s.Require().Len(delivery.events, 1)
}

func (s *DeliverySuite) TestMapEventIdentity() {
	labels := map[string]string{"alertname": "HighErrorRate"}
	firingRef := func(alert map[string]any, receivedAt time.Time) string {
		return s.mapTestDelivery(defaultSettings, testPayload(alert), receivedAt).events[0].ProviderEventRef
	}
	firing := testAlert("firing", labels)
	sameMinute := testReceivedAt.Add(20 * time.Second)
	nextMinute := testReceivedAt.Add(time.Minute)

	s.Require().Equal(firingRef(firing, testReceivedAt), firingRef(firing, sameMinute))
	s.Require().NotEqual(firingRef(firing, testReceivedAt), firingRef(firing, nextMinute))
	s.Require().Regexp(`^[0-9a-f]{32}-202606011004$`, firingRef(firing, testReceivedAt))

	// Equivalent timestamps have one identity.
	offset := testAlert("firing", labels)
	offset["startsAt"] = "2026-06-01T20:00:00.000+10:00"
	s.Require().Equal(firingRef(firing, testReceivedAt), firingRef(offset, testReceivedAt))

	resolved := testAlert("resolved", labels)
	resolvedOffset := testAlert("resolved", labels)
	resolvedOffset["startsAt"] = "2026-06-01T10:00:00.000000Z"
	resolvedOffset["endsAt"] = "2026-06-01T12:03:00+02:00"
	resolvedRef := firingRef(resolved, testReceivedAt)
	s.Require().Equal(resolvedRef, firingRef(resolved, nextMinute.Add(time.Hour)), "a resolution's identity does not depend on receipt")
	s.Require().Equal(resolvedRef, firingRef(resolvedOffset, testReceivedAt))
	s.Require().Regexp(`^[0-9a-f]{32}$`, resolvedRef)
}

func (s *DeliverySuite) TestMapResolvesService() {
	serviceOf := func(settings *installationSettings, labels map[string]string) *projections.EntityObservation {
		labels["alertname"] = "HighErrorRate"
		delivery := s.mapTestDelivery(settings, testPayload(testAlert("firing", labels)), testReceivedAt)
		_, _, attrs := s.normalize(delivery.events[0])
		if len(attrs.ObservedEntities) == 0 {
			return nil
		}
		s.Require().Len(attrs.ObservedEntities, 1)
		return &attrs.ObservedEntities[0]
	}

	checkout := serviceOf(defaultSettings, map[string]string{"service": "Checkout_API"})
	s.Require().Equal("service:checkout-api", checkout.Ref.ResourceRef)
	s.Require().Equal("Checkout_API", checkout.DisplayName)
	s.Require().Equal(projections.LinkingAttributes{"service.name": "checkout-api"}, checkout.LinkingAttributes)

	// Empty and invalid values fall back to the next configured label.
	fallback := serviceOf(defaultSettings, map[string]string{"service": "---", "service_name": "", "app": "  Search..API  "})
	s.Require().Equal("service:search-api", fallback.Ref.ResourceRef)

	s.Require().Equal("service:cart", serviceOf(defaultSettings, map[string]string{"app_kubernetes_io_name": "cart"}).Ref.ResourceRef)
	s.Require().Nil(serviceOf(defaultSettings, map[string]string{"job": "checkout"}), "job is not a default service label")

	custom := &installationSettings{serviceLabels: []string{"job"}}
	s.Require().Equal("service:checkout", serviceOf(custom, map[string]string{"job": "checkout", "service": "search"}).Ref.ResourceRef)

	disabled := &installationSettings{serviceLabels: []string{}}
	s.Require().Nil(serviceOf(disabled, map[string]string{"service": "checkout"}))
}

func (s *DeliverySuite) TestMapReportsTheEnvironmentScope() {
	scopeOf := func(settings *installationSettings, labels map[string]string) rez.ReportedEnvironmentScope {
		labels["alertname"] = "HighErrorRate"
		delivery := s.mapTestDelivery(settings, testPayload(testAlert("firing", labels)), testReceivedAt)
		_, _, attrs := s.normalize(delivery.events[0])
		s.Require().NotNil(attrs.EnvironmentScope.Resolved, "the resolved environment scope is carried to the normalized event")
		s.Require().Equal(environment.WatchModeWatched, attrs.EnvironmentScope.Resolved.WatchMode)
		return attrs.EnvironmentScope.Reported
	}

	s.Require().Equal(rez.ReportedEnvironmentScope{Environment: "Prod EU", EnvironmentField: "environment"},
		scopeOf(defaultSettings, map[string]string{"environment": " Prod EU ", "env": "staging"}),
		"the first configured label with a value wins")
	s.Require().Equal(rez.ReportedEnvironmentScope{Environment: "-", EnvironmentField: "environment"},
		scopeOf(defaultSettings, map[string]string{"environment": " - ", "env": "staging"}),
		"a value with no letter or digit is reported, so it resolves as invalid instead of falling back")
	s.Require().Equal(rez.ReportedEnvironmentScope{Environment: "staging", EnvironmentField: "env"},
		scopeOf(defaultSettings, map[string]string{"environment": " ", "env": "staging"}),
		"an empty value falls back to the next label")
	s.Require().Equal(rez.ReportedEnvironmentScope{}, scopeOf(defaultSettings, map[string]string{"deployment_environment": "production"}),
		"an alert without a configured label reports no environment")

	custom := &installationSettings{environmentLabels: []string{"cluster"}}
	s.Require().Equal("prod-eu", scopeOf(custom, map[string]string{"cluster": "prod-eu", "environment": "production"}).Environment)

	disabled := &installationSettings{environmentLabels: []string{}}
	s.Require().Empty(scopeOf(disabled, map[string]string{"environment": "production"}).Environment)

	s.Require().Empty(scopeOf(defaultSettings, map[string]string{"region": "eu", "cluster": "eu-1"}).Segments,
		"segments are read only from labels the installation chooses")
	segments := &installationSettings{environmentLabels: defaultEnvironmentLabels, segmentLabels: []string{"cell", "region", "cluster"}}
	s.Require().Equal([]string{"c3", "us"}, scopeOf(segments, map[string]string{"cell": " c3 ", "region": "us", "cluster": ""}).Segments,
		"every segment label with a value is a candidate, in the configured order")
}

func (s *DeliverySuite) TestServiceAliasesShareOneDefinition() {
	definitionOf := func(labels map[string]string) (string, rez.ProviderResourceRef) {
		delivery := s.mapTestDelivery(defaultSettings, testPayload(testAlert("firing", labels)), testReceivedAt)
		ref, _, attrs := s.normalize(delivery.events[0])
		if len(attrs.ObservedEntities) == 0 {
			return ref, rez.ProviderResourceRef{}
		}
		return ref, attrs.ObservedEntities[0].Ref
	}

	checkoutRef, checkoutService := definitionOf(map[string]string{"alertname": "HighErrorRate", "service": "Checkout_API"})
	aliasRef, aliasService := definitionOf(map[string]string{"alertname": "HighErrorRate", "service_name": "checkout-api"})
	s.Require().Equal(checkoutRef, aliasRef)
	s.Require().Equal(checkoutService, aliasService)
	s.Require().Regexp(`^alert:[0-9a-f]{64}$`, checkoutRef)

	searchRef, _ := definitionOf(map[string]string{"alertname": "HighErrorRate", "service": "search"})
	s.Require().NotEqual(checkoutRef, searchRef)

	noServiceRef, _ := definitionOf(map[string]string{"alertname": "HighErrorRate"})
	s.Require().NotEqual(checkoutRef, noServiceRef)
	s.Require().Equal("alert:"+identityDigest("HighErrorRate", nil), noServiceRef)
}

func (s *DeliverySuite) TestParseInstallationSettings() {
	sources := map[string]integrations.SettingsSource{
		"submitted": integrations.SubmittedSettings,
		"stored":    integrations.StoredSettings,
	}
	for name, source := range sources {
		parse := func(settings []byte) (*installationSettings, error) {
			return parseInstallationSettings(settings, source)
		}
		missing, missingErr := parse(nil)
		s.Require().NoError(missingErr, name)
		s.Require().Equal(defaultServiceLabels, missing.serviceLabels, name)
		s.Require().Equal([]string{"environment", "env"}, missing.environmentLabels, name)
		s.Require().Empty(missing.segmentLabels, name, "no label names a segment unless the installation chooses one")

		segments, segmentsErr := parse([]byte(`{"segment_labels": ["region"]}`))
		s.Require().NoError(segmentsErr, name)
		s.Require().Equal([]string{"region"}, segments.segmentLabels, name)

		environments, environmentsErr := parse([]byte(`{"environment_labels": ["cluster"]}`))
		s.Require().NoError(environmentsErr, name)
		s.Require().Equal([]string{"cluster"}, environments.environmentLabels, name)
		s.Require().Equal(defaultServiceLabels, environments.serviceLabels, name, "each setting has its own default")

		empty, emptyErr := parse([]byte(`{"service_labels": []}`))
		s.Require().NoError(emptyErr, name)
		s.Require().Empty(empty.serviceLabels, name)

		custom, customErr := parse([]byte(`{"service_labels": ["job", "service"]}`))
		s.Require().NoError(customErr, name)
		s.Require().Equal([]string{"job", "service"}, custom.serviceLabels, name)

		invalid := []string{
			`null`,
			`"service"`,
			`{"service": true}`,
			`["service", 5]`,
			`[""]`,
			`["  "]`,
			`["service", "service"]`,
		}
		for _, value := range invalid {
			_, parseErr := parse([]byte(`{"service_labels": ` + value + `}`))
			s.Require().ErrorIs(parseErr, errs.ErrInvalidInput, name+" "+value)
			_, environmentErr := parse([]byte(`{"environment_labels": ` + value + `}`))
			s.Require().ErrorIs(environmentErr, errs.ErrInvalidInput, name+" environment "+value)
			_, segmentErr := parse([]byte(`{"segment_labels": ` + value + `}`))
			s.Require().ErrorIs(segmentErr, errs.ErrInvalidInput, name+" segment "+value)
		}
	}

	_, submittedErr := parseInstallationSettings([]byte(`{"service_labels": ["job"], "other": true}`), integrations.SubmittedSettings)
	s.Require().ErrorIs(submittedErr, errs.ErrInvalidInput, "submitted settings with an unknown key are refused")
	stored, storedErr := parseInstallationSettings([]byte(`{"service_labels": ["job"], "other": true}`), integrations.StoredSettings)
	s.Require().NoError(storedErr, "stored settings with an unknown key are read")
	s.Require().Equal([]string{"job"}, stored.serviceLabels)
}

func (s *DeliverySuite) TestInstallIgnoresClientConfig() {
	i := &Integration{}
	first, firstErr := i.NewInstallationConfig([]byte(`{"token":"client-supplied"}`))
	s.Require().NoError(firstErr)
	second, secondErr := i.NewInstallationConfig(nil)
	s.Require().NoError(secondErr)

	s.Require().NotEqual(first.InstallationTargetRef().ResourceRef, second.InstallationTargetRef().ResourceRef)
	s.Require().NoError(integrations.ValidateResourceRef(first.InstallationTargetRef()))
	encoded, encodeErr := first.Encode()
	s.Require().NoError(encodeErr)
	s.Require().JSONEq(`{}`, string(encoded))

	saved := &ent.Integration{ProviderInstallationRef: first.InstallationTargetRef().ResourceRef, InstallationConfig: encoded}
	installed, installedErr := i.GetInstalledIntegration(saved)
	s.Require().NoError(installedErr)
	s.Equal(first.InstallationTargetRef(), installed.Config().InstallationTargetRef(), "the saved installation keeps its reference")
}

func (s *DeliverySuite) TestRunbookURLIsKeptOnlyWhenAbsoluteHTTP() {
	cases := map[string]string{
		"https://runbooks.example.com/checkout#errors": "https://runbooks.example.com/checkout#errors",
		"http://wiki.internal/runbooks/checkout":       "http://wiki.internal/runbooks/checkout",
		"/runbooks/checkout":                           "",
		"runbooks.example.com/checkout":                "",
		"ftp://runbooks.example.com/checkout":          "",
		"https://user:token@wiki.internal/checkout":    "",
		"javascript:alert(1)":                          "",
		"":                                             "",
	}
	for runbook, expected := range cases {
		alert := testAlert("firing", map[string]string{"alertname": "HighErrorRate", "service": "checkout-api"})
		alert["annotations"] = map[string]string{"runbook_url": runbook}
		delivery := s.mapTestDelivery(defaultSettings, testPayload(alert), testReceivedAt)
		s.Require().Len(delivery.events, 1)

		_, _, attrs := s.normalize(delivery.events[0])

		s.Equal(expected, attrs.RunbookURL, "runbook_url %q", runbook)
	}
}

func (s *DeliverySuite) TestGeneratorURLStatesTheExpression() {
	longestExpression := strings.Repeat("é", 4000)
	tooLongExpression := strings.Repeat("a", 4001)
	cases := []struct {
		name         string
		generatorURL string
		expression   string
		origin       string
	}{
		{
			name:         "prometheus rule",
			generatorURL: "http://prometheus:9090/graph?g0.expr=sum%28rate%28http_requests_total%7Bcode%3D~%225..%22%7D%5B5m%5D%29%29+%3E+0.05&g0.tab=1",
			expression:   `sum(rate(http_requests_total{code=~"5.."}[5m])) > 0.05`,
			origin:       "http://prometheus:9090",
		},
		{
			name:         "credentials are not kept in the origin",
			generatorURL: "https://user:secret@prometheus.example.com/graph?g0.expr=up+%3D%3D+0",
			expression:   "up == 0",
			origin:       "https://prometheus.example.com",
		},
		{name: "grafana-managed alert", generatorURL: "https://grafana.example.com/alerting/grafana/cdz1x9/view?orgId=1"},
		{name: "empty", generatorURL: ""},
		{name: "unparseable", generatorURL: "http://[prometheus/graph?g0.expr=up"},
		{name: "relative", generatorURL: "/graph?g0.expr=up"},
		{
			name:         "4,000 characters",
			generatorURL: "http://prometheus:9090/graph?g0.expr=" + url.QueryEscape(longestExpression),
			expression:   longestExpression,
			origin:       "http://prometheus:9090",
		},
		{name: "over 4,000 characters", generatorURL: "http://prometheus:9090/graph?g0.expr=" + tooLongExpression},
	}
	for _, tc := range cases {
		alert := testAlert("firing", map[string]string{"alertname": "HighErrorRate", "service": "checkout-api"})
		alert["generatorURL"] = tc.generatorURL
		delivery := s.mapTestDelivery(defaultSettings, testPayload(alert), testReceivedAt)
		s.Require().Len(delivery.events, 1)

		_, _, attrs := s.normalize(delivery.events[0])

		s.Equal(tc.expression, attrs.Expression, tc.name)
		s.Equal(tc.origin, attrs.ExpressionOrigin, tc.name)
		s.Equal(tc.generatorURL, attrs.Definition, tc.name)
	}
}
