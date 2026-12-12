// Package frontend builds links to the frontend's pages.
package frontend

import (
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/samber/do/v2"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
)

// Links builds links to pages of the frontend. An empty base builds paths relative to the frontend.
type Links struct {
	Base string
}

// NewLinks links to the frontend of the configured application.
func NewLinks(cfg rez.AppConfig) Links {
	base, baseErr := cfg.GetFrontendUrl()
	if baseErr != nil || cfg.FrontendDomain == "" {
		return Links{}
	}
	return Links{Base: strings.TrimSuffix(base.String(), "/")}
}

func (l Links) link(parts ...string) string {
	escaped := make([]string, len(parts))
	for index, part := range parts {
		escaped[index] = url.PathEscape(part)
	}
	return l.Base + "/" + strings.Join(escaped, "/")
}

// Situation is the situation's page.
func (l Links) Situation(situation *ent.Situation) string {
	return l.link("situations", situation.Reference())
}

// DeclareIncident is the situation's page, opened on declaring an incident for it.
func (l Links) DeclareIncident(situation *ent.Situation) string {
	return l.Situation(situation) + "?" + url.Values{"declare": {"incident"}}.Encode()
}

// Service is the service's page, which shows its watches.
func (l Links) Service(id uuid.UUID) string {
	return l.link("system", "services", id.String())
}

// Incidents is the incident list.
func (l Links) Incidents() string {
	return l.link("incidents")
}

// Incident is the incident's page.
func (l Links) Incident(incident *ent.Incident) string {
	return l.link("incidents", incident.Reference())
}

// IncidentReport is the incident's retrospective report.
func (l Links) IncidentReport(incident *ent.Incident) string {
	return l.link("incidents", incident.Reference(), "report")
}

// Connect is the page an integration's OAuth flow returns to.
func (l Links) Connect() string {
	return l.link("connect")
}

// Package provides the configured application's frontend links.
var Package = do.Package(
	do.Lazy(func(i do.Injector) (Links, error) {
		return NewLinks(do.MustInvoke[rez.Config](i).App), nil
	}),
)
