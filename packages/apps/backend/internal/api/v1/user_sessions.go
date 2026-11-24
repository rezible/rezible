package apiv1

import (
	"context"
	"strings"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/organization"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type userSessionsHandler struct {
	*baseHandler
	orgs  rez.OrganizationService
	inbox rez.InboxService
}

func newUserSessionsHandler(bh *baseHandler, orgs rez.OrganizationService, inbox rez.InboxService) *userSessionsHandler {
	return &userSessionsHandler{baseHandler: bh, orgs: orgs, inbox: inbox}
}

func (h *userSessionsHandler) GetUserSession(ctx context.Context, req *oapi.GetUserSessionRequest) (*oapi.GetUserSessionResponse, error) {
	var resp oapi.GetUserSessionResponse

	auth := h.mustAuth(ctx)

	var expiresAt time.Time
	if auth.ExpiresAt != nil {
		expiresAt = *auth.ExpiresAt
	}

	u, userErr := h.currentUser(ctx)
	if userErr != nil {
		return nil, oapi.Error(ctx, "failed to get user", userErr)
	}

	org, orgErr := h.orgs.Get(ctx, organization.TenantID(u.TenantID))
	if orgErr != nil {
		return nil, oapi.Error(ctx, "failed to get organization", orgErr)
	}

	// The session's own role, which another sign-in does not change.
	resp.Body.Data = oapi.UserSession{
		User:             oapi.UserFromEnt(u),
		Organization:     oapi.OrganizationFromEnt(org),
		OrganizationRole: auth.Role,
		ExpiresAt:        expiresAt,
	}

	return &resp, nil
}

func (h *userSessionsHandler) GetUserSessionPreferences(ctx context.Context, req *oapi.GetUserSessionPreferencesRequest) (*oapi.GetUserSessionPreferencesResponse, error) {
	var resp oapi.GetUserSessionPreferencesResponse

	u, userErr := h.currentUser(ctx)
	if userErr != nil {
		return nil, userErr
	}

	resp.Body.Data = oapi.UserSessionPreferencesFromEnt(u)
	return &resp, nil
}

func (h *userSessionsHandler) UpdateUserSessionPreferences(ctx context.Context, req *oapi.UpdateUserSessionPreferencesRequest) (*oapi.UpdateUserSessionPreferencesResponse, error) {
	var resp oapi.UpdateUserSessionPreferencesResponse

	curr, currErr := h.currentUser(ctx)
	if currErr != nil {
		return nil, currErr
	}

	attrs := req.Body.Attributes

	u, updateErr := h.users.Set(ctx, curr.ID, func(m *ent.UserMutation) {
		if attrs.Name != nil {
			m.SetName(strings.TrimSpace(*attrs.Name))
		}
		if attrs.Timezone != nil {
			m.SetTimezone(strings.TrimSpace(*attrs.Timezone))
		}
	})
	if updateErr != nil {
		return nil, oapi.Error(ctx, "failed to update preferences", updateErr)
	}

	resp.Body.Data = oapi.UserSessionPreferencesFromEnt(u)
	return &resp, nil
}

func (h *userSessionsHandler) ListInboxItems(ctx context.Context, request *oapi.ListInboxItemsRequest) (*oapi.ListInboxItemsResponse, error) {
	var response oapi.ListInboxItemsResponse

	// One item past the limit shows whether more wait.
	items, listErr := h.inbox.ListItems(ctx, oapi.InboxItemsLimit+1)
	if listErr != nil {
		return nil, oapi.Error(ctx, "failed to list inbox items", listErr)
	}
	if len(items) > oapi.InboxItemsLimit {
		items = items[:oapi.InboxItemsLimit]
		response.Body.More = true
	}
	response.Body.Data = oapi.ConvertSlice(items, oapi.InboxItemFromRez)
	return &response, nil
}
