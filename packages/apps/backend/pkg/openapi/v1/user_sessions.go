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
	"github.com/rezible/rezible/ent/userpreferences"
	"github.com/rezible/rezible/pkg/learnings"
	"github.com/rezible/rezible/pkg/openapi"
)

type UserSessionsHandler interface {
	GetUserSession(context.Context, *GetUserSessionRequest) (*GetUserSessionResponse, error)
	GetUserSessionPreferences(context.Context, *GetUserSessionPreferencesRequest) (*GetUserSessionPreferencesResponse, error)
	UpdateUserSessionPreferences(context.Context, *UpdateUserSessionPreferencesRequest) (*UpdateUserSessionPreferencesResponse, error)

	ListInboxItems(context.Context, *ListInboxItemsRequest) (*ListInboxItemsResponse, error)

	ListAgentAccessTokens(context.Context, *ListAgentAccessTokensRequest) (*ListAgentAccessTokensResponse, error)
	CreateAgentAccessToken(context.Context, *CreateAgentAccessTokenRequest) (*CreateAgentAccessTokenResponse, error)
	RevokeAgentAccessToken(context.Context, *RevokeAgentAccessTokenRequest) (*RevokeAgentAccessTokenResponse, error)
}

func (o operations) RegisterUserSessions(api huma.API) {
	huma.Register(api, GetUserSession, o.GetUserSession)
	huma.Register(api, GetUserSessionPreferences, o.GetUserSessionPreferences)
	huma.Register(api, UpdateUserSessionPreferences, o.UpdateUserSessionPreferences)

	huma.Register(api, ListInboxItems, o.ListInboxItems)

	huma.Register(api, ListAgentAccessTokens, o.ListAgentAccessTokens)
	huma.Register(api, CreateAgentAccessToken, o.CreateAgentAccessToken)
	huma.Register(api, RevokeAgentAccessToken, o.RevokeAgentAccessToken)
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
		Profile         UserSessionPreferencesProfile `json:"profile"`
		Theme           string                        `json:"theme" enum:"system,light,dark"`
		Timezone        *string                       `json:"timezone" nullable:"true" doc:"IANA timezone; null when not set"`
		TimezoneDisplay string                        `json:"timezoneDisplay" enum:"user,organization" doc:"Whose timezone times are shown in"`
		TimeFormat      string                        `json:"timeFormat" enum:"12h,24h"`
		DefaultTeamId   *uuid.UUID                    `json:"defaultTeamId" nullable:"true" doc:"Current member team ID; null means no default team."`
	}

	UserSessionPreferencesProfile struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}

	InboxItem struct {
		Id         uuid.UUID           `json:"id" doc:"The ID of the record the item is about: the incident, review, catalogue match or learning conflict's review item"`
		Attributes InboxItemAttributes `json:"attributes"`
	}

	// InboxItemAttributes describe one thing waiting for the member. The field named after the kind is set.
	InboxItemAttributes struct {
		Kind             string                 `json:"kind" enum:"incident_role,review,catalogue_match,learning_conflict"`
		OccurredAt       time.Time              `json:"occurredAt" doc:"When the incident opened, the review was requested, the match was proposed or the conflict was opened"`
		IncidentRole     *InboxIncidentRole     `json:"incidentRole,omitempty"`
		Review           *InboxReview           `json:"review,omitempty"`
		CatalogueMatch   *InboxCatalogueMatch   `json:"catalogueMatch,omitempty"`
		LearningConflict *InboxLearningConflict `json:"learningConflict,omitempty"`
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

	InboxLearningConflict struct {
		LearningId         uuid.UUID `json:"learningId"`
		LearningBody       string    `json:"learningBody"`
		FlaggedByName      *string   `json:"flaggedByName,omitempty" doc:"The engineer who flagged the learning as wrong or stale"`
		OpenContradictions int       `json:"openContradictions" doc:"How many contradictions of the learning are open"`
		// Subject names what the learning is about: its first service or repository subject, else its first entity
		// subject.
		Subject *InboxLearningConflictSubject `json:"subject,omitempty"`
	}

	InboxLearningConflictSubject struct {
		EntityId uuid.UUID `json:"entityId"`
		Kind     string    `json:"kind" doc:"The entity's kind, such as service or repository"`
		Name     string    `json:"name"`
	}
)

type userRoleSchema user.Role

func (userRoleSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(user.RoleValues)
}

// UserSessionPreferencesFromEnt builds the preferences; nil prefs means the user has saved none, so defaults apply.
func UserSessionPreferencesFromEnt(user *ent.User, prefs *ent.UserPreferences) UserSessionPreferences {
	if prefs == nil {
		prefs = &ent.UserPreferences{
			TimezoneDisplay: userpreferences.DefaultTimezoneDisplay,
			Theme:           userpreferences.DefaultTheme,
			TimeFormat:      userpreferences.DefaultTimeFormat,
		}
	}
	attrs := UserSessionPreferences{
		Profile: UserSessionPreferencesProfile{
			Name:  user.Name,
			Email: user.Email,
		},
		TimezoneDisplay: prefs.TimezoneDisplay.String(),
		Theme:           prefs.Theme.String(),
		TimeFormat:      prefs.TimeFormat.String(),
	}
	if user.Timezone != "" {
		attrs.Timezone = &user.Timezone
	}
	return attrs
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
	case rez.InboxItemKindLearningConflict:
		id = item.ReviewItem.ID
		attrs.LearningConflict = inboxLearningConflictFromEnt(item.ReviewItem)
	}
	return InboxItem{Id: id, Attributes: attrs}
}

func inboxLearningConflictFromEnt(item *ent.ReviewItem) *InboxLearningConflict {
	conflict := &InboxLearningConflict{LearningId: item.OperationalLearningID}
	if flagger := item.Edges.FlaggedBy; flagger != nil {
		name := cmp.Or(flagger.Name, flagger.Email)
		conflict.FlaggedByName = &name
	}
	learning := item.Edges.Learning
	if learning == nil {
		return conflict
	}
	conflict.LearningBody = learning.Body
	for _, contradiction := range learning.Edges.Contradictions {
		if learnings.ContradictionOpen(learning.DisputedAt, contradiction.CreatedAt) {
			conflict.OpenContradictions++
		}
	}
	var entities []*ent.KnowledgeEntity
	for _, subject := range learning.Edges.Subjects {
		if entity := subject.Edges.KnowledgeEntity; entity != nil {
			entities = append(entities, entity)
		}
	}
	var subject *ent.KnowledgeEntity
	for _, entity := range entities {
		if entity.Kind == "service" || entity.Kind == "repository" {
			subject = entity
			break
		}
	}
	if subject == nil && len(entities) > 0 {
		subject = entities[0]
	}
	if subject != nil {
		conflict.Subject = &InboxLearningConflictSubject{EntityId: subject.ID, Kind: subject.Kind, Name: subject.State.DisplayName}
	}
	return conflict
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
	Name            *string `json:"name,omitempty"`
	Timezone        *string `json:"timezone,omitempty" doc:"IANA timezone; an empty string clears it"`
	TimezoneDisplay *string `json:"timezoneDisplay,omitempty" enum:"user,organization"`
	Theme           *string `json:"theme,omitempty" enum:"system,light,dark"`
	TimeFormat      *string `json:"timeFormat,omitempty" enum:"12h,24h"`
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

type (
	AgentAccessToken struct {
		Id         uuid.UUID                  `json:"id"`
		Attributes AgentAccessTokenAttributes `json:"attributes"`
	}

	AgentAccessTokenAttributes struct {
		Name       string     `json:"name"`
		CreatedAt  time.Time  `json:"createdAt"`
		ExpiresAt  time.Time  `json:"expiresAt"`
		RevokedAt  *time.Time `json:"revokedAt,omitempty"`
		LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	}

	CreatedAgentAccessToken struct {
		Token  AgentAccessToken `json:"token"`
		Secret string           `json:"secret" doc:"The token's secret, shown only in this response"`
	}

	CreateAgentAccessTokenAttributes struct {
		Name      string    `json:"name" minLength:"1" maxLength:"100"`
		ExpiresAt time.Time `json:"expiresAt" doc:"When the token stops working; within a year"`
	}
)

func AgentAccessTokenFromEnt(token *ent.AgentAccessToken) AgentAccessToken {
	return AgentAccessToken{
		Id: token.ID,
		Attributes: AgentAccessTokenAttributes{
			Name:       token.Name,
			CreatedAt:  token.CreatedAt,
			ExpiresAt:  token.ExpiresAt,
			RevokedAt:  token.RevokedAt,
			LastUsedAt: token.LastUsedAt,
		},
	}
}

var agentAccessTokensTags = []string{"Agent Access Tokens"}

var ListAgentAccessTokens = openapi.Operation{
	OperationID: "list-agent-access-tokens",
	Method:      http.MethodGet,
	Path:        "/user_session/agent-access-tokens",
	Summary:     "List Agent Access Tokens",
	Description: "Lists the requesting user's agent access tokens, newest first.",
	Tags:        agentAccessTokensTags,
	Errors:      ErrorCodes(),
}

type ListAgentAccessTokensRequest EmptyRequest
type ListAgentAccessTokensResponse CollectionResponse[AgentAccessToken]

var CreateAgentAccessToken = openapi.Operation{
	OperationID: "create-agent-access-token",
	Method:      http.MethodPost,
	Path:        "/user_session/agent-access-tokens",
	Summary:     "Create Agent Access Token",
	Description: "Creates a token a coding agent uses to read operational memory and situation summaries over MCP as the requesting user. The secret is returned once.",
	Tags:        agentAccessTokensTags,
	Errors:      ErrorCodes(),
}

type CreateAgentAccessTokenRequest RequestWithBodyAttributes[CreateAgentAccessTokenAttributes]
type CreateAgentAccessTokenResponse ItemResponse[CreatedAgentAccessToken]

var RevokeAgentAccessToken = openapi.Operation{
	OperationID: "revoke-agent-access-token",
	Method:      http.MethodPost,
	Path:        "/user_session/agent-access-tokens/{id}/revoke",
	Summary:     "Revoke Agent Access Token",
	Description: "Revokes one of the requesting user's tokens. Calls made with it are rejected from then on.",
	Tags:        agentAccessTokensTags,
	Errors:      ErrorCodes(),
}

type RevokeAgentAccessTokenRequest IdRequest
type RevokeAgentAccessTokenResponse ItemResponse[AgentAccessToken]
