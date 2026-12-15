package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	rezai "github.com/rezible/rezible/pkg/ai"
)

type OrganizationsHandler interface {
	GetOrganization(context.Context, *GetOrganizationRequest) (*GetOrganizationResponse, error)
	CompleteOrgSetup(context.Context, *CompleteOrgSetupRequest) (*CompleteOrgSetupResponse, error)
	UpdateOrganizationPreferences(context.Context, *UpdateOrganizationPreferencesRequest) (*UpdateOrganizationPreferencesResponse, error)
	GetInvestigationBudget(context.Context, *GetInvestigationBudgetRequest) (*GetInvestigationBudgetResponse, error)
}

func (o operations) RegisterOrganizations(api huma.API) {
	huma.Register(api, GetOrganization, o.GetOrganization)
	huma.Register(api, CompleteOrgSetup, o.CompleteOrgSetup)
	huma.Register(api, UpdateOrganizationPreferences, o.UpdateOrganizationPreferences)
	huma.Register(api, GetInvestigationBudget, o.GetInvestigationBudget)
}

type (
	Organization struct {
		Id         uuid.UUID              `json:"id"`
		Attributes OrganizationAttributes `json:"attributes"`
	}

	OrganizationAttributes struct {
		Name          string                   `json:"name"`
		SetupRequired bool                     `json:"setupRequired"`
		Preferences   *OrganizationPreferences `json:"preferences"`
	}

	OrganizationPreferences struct {
		EnableIncidentManagement bool    `json:"enableIncidentManagement"`
		Timezone                 *string `json:"timezone" nullable:"true" doc:"IANA timezone; null when not set"`
	}

	InvestigationBudget struct {
		UsedTokens   int       `json:"usedTokens" doc:"Input and output tokens the organization's agent turns used this month"`
		BudgetTokens int       `json:"budgetTokens" doc:"Model tokens the organization may use per calendar month (UTC)"`
		PeriodStart  time.Time `json:"periodStart" doc:"Start of this month, at 00:00 UTC on the 1st"`
		ResetsAt     time.Time `json:"resetsAt" doc:"Start of next month, when usage counts from zero"`
		Exhausted    bool      `json:"exhausted" doc:"Usage reached the budget: no investigation, question or chat turn starts"`
	}
)

func InvestigationBudgetFromRez(budget *rez.AgentTokenBudget) InvestigationBudget {
	return InvestigationBudget{
		UsedTokens:   budget.UsedTokens,
		BudgetTokens: budget.BudgetTokens,
		PeriodStart:  budget.PeriodStart,
		ResetsAt:     budget.ResetsAt,
		Exhausted:    rezai.TokenBudgetExhausted(*budget),
	}
}

func OrganizationFromEnt(org *ent.Organization) Organization {
	attr := OrganizationAttributes{
		Name:          org.Name,
		SetupRequired: org.Edges.Preferences == nil || org.Edges.Preferences.InitialSetupAt.IsZero(),
	}
	if org.Edges.Preferences != nil {
		attr.Preferences = new(OrganizationPreferencesFromEnt(org.Edges.Preferences))
	}

	return Organization{Id: org.ID, Attributes: attr}
}

func OrganizationPreferencesFromEnt(prefs *ent.OrganizationPreferences) OrganizationPreferences {
	if prefs == nil {
		return OrganizationPreferences{}
	}
	converted := OrganizationPreferences{
		EnableIncidentManagement: prefs.EnableIncidentManagement,
	}
	if prefs.Timezone != "" {
		converted.Timezone = &prefs.Timezone
	}
	return converted
}

var organizationsTags = []string{"Organizations"}

var GetOrganization = huma.Operation{
	OperationID: "get-organization",
	Method:      http.MethodGet,
	Path:        "/organizations/{id}",
	Summary:     "Get Organization",
	Tags:        organizationsTags,
	Errors:      ErrorCodes(),
}

type GetOrganizationRequest IdRequest
type GetOrganizationResponse ItemResponse[Organization]

var CompleteOrgSetup = huma.Operation{
	OperationID: "complete-org-setup",
	Method:      http.MethodPost,
	Path:        "/organizations/{id}/setup",
	Summary:     "Complete Organization Setup",
	Tags:        organizationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type CompleteOrgSetupRequestAttributes struct {
	Name     string `json:"name"`
	Timezone string `json:"timezone,omitempty"`
}
type CompleteOrgSetupRequest IdRequestWithBody[CompleteOrgSetupRequestAttributes]
type CompleteOrgSetupResponse ItemResponse[Organization]

var UpdateOrganizationPreferences = huma.Operation{
	OperationID: "update-organization-preferences",
	Method:      http.MethodPatch,
	Path:        "/organizations/{id}/preferences",
	Summary:     "Update Organization Preferences",
	Tags:        organizationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type UpdateOrganizationPreferencesRequestAttributes struct {
	EnableIncidentManagement *bool   `json:"enableIncidentManagement,omitempty"`
	Timezone                 *string `json:"timezone,omitempty"`
}
type UpdateOrganizationPreferencesRequest IdRequestWithBody[UpdateOrganizationPreferencesRequestAttributes]
type UpdateOrganizationPreferencesResponse ItemResponse[OrganizationPreferences]

var GetInvestigationBudget = huma.Operation{
	OperationID: "get-investigation-budget",
	Method:      http.MethodGet,
	Path:        "/organizations/{id}/investigation-budget",
	Summary:     "Get Investigation Budget",
	Tags:        organizationsTags,
	Errors:      ErrorCodes(),
}

type GetInvestigationBudgetRequest IdRequest
type GetInvestigationBudgetResponse ItemResponse[InvestigationBudget]
