package v1

import (
	"cmp"
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/user"
)

type UserSessionsHandler interface {
	GetUserSession(context.Context, *GetUserSessionRequest) (*GetUserSessionResponse, error)
	GetUserSessionPreferences(context.Context, *GetUserSessionPreferencesRequest) (*GetUserSessionPreferencesResponse, error)
	UpdateUserSessionPreferences(context.Context, *UpdateUserSessionPreferencesRequest) (*UpdateUserSessionPreferencesResponse, error)

	ListInboxItems(context.Context, *ListInboxItemsRequest) (*ListInboxItemsResponse, error)
}

func (o operations) RegisterUserSessions(api huma.API) {
	huma.Register(api, GetUserSession, o.GetUserSession)
	huma.Register(api, GetUserSessionPreferences, o.GetUserSessionPreferences)
	huma.Register(api, UpdateUserSessionPreferences, o.UpdateUserSessionPreferences)

	huma.Register(api, ListInboxItems, o.ListInboxItems)
}

func (o operations) RegisterUserSessionEnums(api huma.API) {
	registerEnumAlias[user.Role, userRoleSchema](api)
}

type (
	UserSession struct {
		User             User         `json:"user"`
		Organization     Organization `json:"organization"`
		OrganizationRole user.Role    `json:"organizationRole"`
		ExpiresAt        time.Time    `json:"expiresAt"`
	}

	UserSessionPreferences struct {
		Profile       UserSessionPreferencesProfile `json:"profile"`
		Theme         string                        `json:"theme" enum:"system,light,dark"`
		Timezone      *string                       `json:"timezone" doc:"IANA timezone; null follows the browser timezone."`
		TimeFormat    string                        `json:"timeFormat" enum:"12h,24h"`
		ReducedMotion string                        `json:"reducedMotion" enum:"system,reduce,full"`
		DefaultTeamId *uuid.UUID                    `json:"defaultTeamId" nullable:"true" doc:"Current member team ID; null means no default team."`
	}

	UserSessionPreferencesProfile struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}

	InboxItem struct {
		Id         uuid.UUID           `json:"id" doc:"The ID of the record the item is about: the incident, review or catalogue match"`
		Attributes InboxItemAttributes `json:"attributes"`
	}

	// InboxItemAttributes describe one thing waiting for the member. The field named after the kind is set.
	InboxItemAttributes struct {
		Kind           string               `json:"kind" enum:"incident_role,review,catalogue_match"`
		OccurredAt     time.Time            `json:"occurredAt" doc:"When the incident opened, the review was requested or the match was proposed"`
		IncidentRole   *InboxIncidentRole   `json:"incidentRole,omitempty"`
		Review         *InboxReview         `json:"review,omitempty"`
		CatalogueMatch *InboxCatalogueMatch `json:"catalogueMatch,omitempty"`
	}

	InboxIncidentRole struct {
		IncidentReference string   `json:"incidentReference"`
		IncidentTitle     string   `json:"incidentTitle"`
		RoleNames         []string `json:"roleNames" doc:"The roles the member holds in the incident"`
	}

	InboxReview struct {
		IncidentReference string `json:"incidentReference"`
		IncidentTitle     string `json:"incidentTitle"`
		RequesterName     string `json:"requesterName"`
	}

	InboxCatalogueMatch struct {
		Kind   string `json:"kind" doc:"The kind of entity both values may name, such as service"`
		ValueA string `json:"valueA"`
		ValueB string `json:"valueB"`
	}
)

type userRoleSchema user.Role

func (userRoleSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(user.RoleValues)
}

func UserSessionPreferencesFromEnt(user *ent.User) UserSessionPreferences {
	return UserSessionPreferences{
		Profile: UserSessionPreferencesProfile{
			Name:  user.Name,
			Email: user.Email,
		},
		Timezone: &user.Timezone,
	}
}

func InboxItemFromRez(item *rez.InboxItem) InboxItem {
	attrs := InboxItemAttributes{Kind: string(item.Kind), OccurredAt: item.OccurredAt}
	var id uuid.UUID
	switch item.Kind {
	case rez.InboxItemKindIncidentRole:
		inc := item.Incident
		id = inc.ID
		roleNames := make([]string, 0, len(inc.Edges.RoleAssignments))
		for _, assignment := range inc.Edges.RoleAssignments {
			if role := assignment.Edges.Role; role != nil {
				roleNames = append(roleNames, role.Name)
			}
		}
		attrs.IncidentRole = &InboxIncidentRole{
			IncidentReference: inc.Reference(),
			IncidentTitle:     inc.Title,
			RoleNames:         roleNames,
		}
	case rez.InboxItemKindReview:
		r := item.Review
		id = r.ID
		attrs.Review = &InboxReview{}
		if requester := r.Edges.Requester; requester != nil {
			attrs.Review.RequesterName = cmp.Or(requester.Name, requester.Email)
		}
		if retro := r.Edges.Retrospective; retro != nil && retro.Edges.Incident != nil {
			attrs.Review.IncidentReference = retro.Edges.Incident.Reference()
			attrs.Review.IncidentTitle = retro.Edges.Incident.Title
		}
	case rez.InboxItemKindCatalogueMatch:
		proposal := item.Proposal
		id = proposal.ID
		attrs.CatalogueMatch = &InboxCatalogueMatch{
			Kind:   proposal.Kind,
			ValueA: proposal.ValueA,
			ValueB: proposal.ValueB,
		}
	}
	return InboxItem{Id: id, Attributes: attrs}
}

// Operations

var userSessionsTags = []string{"User Session"}

var GetUserSession = huma.Operation{
	OperationID: "get-user-session",
	Method:      http.MethodGet,
	Path:        "/user_session",
	Summary:     "Get the current User Session",
	Tags:        userSessionsTags,
	Errors:      ErrorCodes(),
}

type GetUserSessionRequest EmptyRequest
type GetUserSessionResponse ItemResponse[UserSession]

var GetUserSessionPreferences = huma.Operation{
	OperationID: "get-user-session-preferences",
	Method:      http.MethodGet,
	Path:        "/user_session/preferences",
	Summary:     "Get current user preferences",
	Tags:        userSessionsTags,
	Errors:      ErrorCodes(),
}

type GetUserSessionPreferencesRequest EmptyRequest
type GetUserSessionPreferencesResponse ItemResponse[UserSessionPreferences]

var UpdateUserSessionPreferences = huma.Operation{
	OperationID: "update-user-session-preferences",
	Method:      http.MethodPatch,
	Path:        "/user_session/preferences",
	Summary:     "Update current user preferences",
	Tags:        userSessionsTags,
	Errors:      ErrorCodes(),
}

type UpdateUserSessionPreferencesAttributes struct {
	Name     *string `json:"name,omitempty"`
	Timezone *string `json:"timezone,omitempty"`
}
type UpdateUserSessionPreferencesRequest RequestWithBodyAttributes[UpdateUserSessionPreferencesAttributes]
type UpdateUserSessionPreferencesResponse ItemResponse[UserSessionPreferences]

var ListInboxItems = huma.Operation{
	OperationID: "list-inbox-items",
	Method:      http.MethodGet,
	Path:        "/user_session/inbox",
	Summary:     "List Inbox Items",
	Description: "Lists what waits for the current member, up to a fixed limit.",
	Tags:        userSessionsTags,
	Errors:      ErrorCodes(),
}

// InboxItemsLimit is the most items list-inbox-items returns.
const InboxItemsLimit = 50

type ListInboxItemsRequest EmptyRequest

type ListInboxItemsResponse struct {
	Body struct {
		Data []InboxItem `json:"data" nullable:"false"`
		More bool        `json:"more" doc:"More items wait than the limit allows"`
	}
}
