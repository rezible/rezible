package alertmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/projections"
)

// EventProcessor normalizes Alertmanager provider events. It has no dependencies.
type EventProcessor struct{}

func (p EventProcessor) ProcessProviderEvent(ctx context.Context, prov rez.ProviderEvent) (ent.NormalizedEvents, error) {
	if prov.ProviderEventSource != sourceAlerts {
		return nil, fmt.Errorf("unknown provider event source: %s", prov.ProviderEventSource)
	}
	var alert alertEventAttributes
	if decodeErr := json.Unmarshal(prov.Attributes, &alert); decodeErr != nil {
		return nil, fmt.Errorf("decode alert event: %w", decodeErr)
	}
	alertname := alert.Labels["alertname"]
	severityRef := alert.Labels["severity"]
	expression, expressionOrigin := generatorExpression(alert.GeneratorURL)
	attrs := projections.AlertInstanceEventAttributes{
		Title:            alertname,
		Summary:          alert.Annotations["summary"],
		Description:      alert.Annotations["description"],
		Definition:       alert.GeneratorURL,
		Expression:       expression,
		ExpressionOrigin: expressionOrigin,
		RunbookURL:       runbookURL(alert.Annotations["runbook_url"]),
		State:            alert.Status,
		InstanceID:       alert.Fingerprint,
		Labels:           alert.Labels,
		EnvironmentScope: alert.EnvironmentScope,
		Severity:         string(mapSeverity(severityRef)),
		SeverityRef:      severityRef,
		StartedAt:        alert.StartsAt,
		ObservedEntities: []projections.EntityObservation{},
	}
	occurredAt := prov.ReceivedAt
	if alert.Status == projections.AlertStateResolved && alert.EndsAt != nil {
		attrs.EndedAt = alert.EndsAt
		occurredAt = *alert.EndsAt
	}
	if alert.Service != nil {
		attrs.ObservedEntities = append(attrs.ObservedEntities, *alert.Service)
	}
	encodedAttrs, encodeErr := projections.EncodeAttributes(attrs)
	if encodeErr != nil {
		return nil, fmt.Errorf("encode alert instance attributes: %w", encodeErr)
	}
	result := &ent.NormalizedEvent{
		Provider:            ProviderName,
		ProviderNamespace:   prov.ProviderNamespace,
		ProviderResourceRef: alertDefinitionRef(alertname, alert.ServiceName),
		ProviderEventSource: prov.ProviderEventSource,
		ProviderEventRef:    prov.ProviderEventRef,
		Kind:                projections.KindAlertInstance,
		OccurredAt:          occurredAt,
		ReceivedAt:          prov.ReceivedAt,
		Attributes:          encodedAttrs,
	}
	return ent.NormalizedEvents{result}, nil
}

// alertDefinitionRef identifies a Rezible alert definition: one per alert name and service, so one upstream
// alerting rule applied to two services is two definitions. JSON null is the explicit no-service value.
func alertDefinitionRef(alertname, serviceName string) string {
	var service any
	if serviceName != "" {
		service = serviceName
	}
	return "alert:" + identityDigest(alertname, service)
}

// runbookURL keeps a runbook link only when it is an absolute http or https URL without credentials, since it
// is stored where agents and people read it.
func runbookURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	parsed, parseErr := url.Parse(trimmed)
	if parseErr != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return ""
	}
	return trimmed
}

// maxExpressionLength is the longest expression, in characters, that is stored.
const maxExpressionLength = 4000

// generatorExpression reads the expression a Prometheus-form generator URL states
// (`http://prometheus:9090/graph?g0.expr=<expression>`) and the URL's origin, without credentials. Any other
// URL states none.
func generatorExpression(generatorURL string) (string, string) {
	parsed, parseErr := url.Parse(generatorURL)
	if parseErr != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", ""
	}
	expression := parsed.Query().Get("g0.expr")
	if expression == "" || utf8.RuneCountInString(expression) > maxExpressionLength {
		return "", ""
	}
	origin := url.URL{Scheme: parsed.Scheme, Host: parsed.Host}
	return expression, origin.String()
}

func mapSeverity(raw string) schematypes.SignalSeverity {
	switch strings.ToLower(raw) {
	case "critical", "page", "p1", "sev1", "high":
		return schematypes.SignalSeverityCritical
	case "warning", "warn", "p2", "p3", "medium":
		return schematypes.SignalSeverityWarning
	case "info", "none", "low", "p4", "p5":
		return schematypes.SignalSeverityInfo
	default:
		return schematypes.SignalSeverityUnknown
	}
}
