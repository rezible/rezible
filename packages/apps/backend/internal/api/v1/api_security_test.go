package apiv1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

// newUserAPI is a test API whose requests run as the session's user.
func newUserAPI(t *testing.T, session *ent.UserAuthSession) humatest.TestAPI {
	_, api := humatest.New(t)
	api.UseMiddleware(func(hctx huma.Context, next func(huma.Context)) {
		next(huma.WithContext(hctx, execution.NewUserContext(hctx.Context(), session)))
	})
	return api
}

// storedSessions holds the only sessions LookupSession finds and the only token secrets CreateForToken accepts.
type storedSessions struct {
	rez.AuthSessionService
	sessions map[uuid.UUID]*ent.UserAuthSession
	tokens   map[string]*rez.AuthenticatedToken
}

// testMcpResource is the MCP endpoint's resource URI in these tests.
const testMcpResource = "https://app.test/api/mcp"

// agentToken is a verified manual agent access token of a user with the role.
func agentToken(role user.Role) *rez.AuthenticatedToken {
	return &rez.AuthenticatedToken{
		ID:        uuid.New(),
		Kind:      rez.TokenKindAgentAccess,
		User:      &ent.User{ID: uuid.New(), TenantID: 1, Role: role},
		ExpiresAt: time.Now().Add(time.Hour),
		Audience:  testMcpResource,
		Scopes:    []string{execution.ScopeMcpRead},
	}
}

func (s storedSessions) CreateForToken(_ context.Context, secret string) (*rez.AuthenticatedToken, error) {
	if token, found := s.tokens[secret]; found {
		return token, nil
	}
	return nil, errs.ErrAuthSessionInvalid
}

func (s storedSessions) LookupSession(_ context.Context, id uuid.UUID) (*ent.UserAuthSession, error) {
	if sess, found := s.sessions[id]; found {
		return sess, nil
	}
	return nil, &ent.NotFoundError{}
}

// securedHandler implements no operations; the security middleware rejects each request before one runs.
type securedHandler struct {
	oapi.Handler
	provider *SecurityProvider
}

func (h securedHandler) AuthenticateRequest(w http.ResponseWriter, r *http.Request) (context.Context, error) {
	return h.provider.AuthenticateRequest(w, r)
}

func (h securedHandler) VerifyRequestSecurity(ctx context.Context, opts oapi.OperationSecurityOptions) error {
	return h.provider.VerifyRequestSecurity(ctx, opts)
}

func TestSecurityProviderRejectedSessions(t *testing.T) {
	expired := &ent.UserAuthSession{ID: uuid.New(), ExpiresAt: time.Now().Add(-time.Minute)}
	sessions := storedSessions{sessions: map[uuid.UUID]*ent.UserAuthSession{expired.ID: expired}}
	provider := NewRequestSecurityProvider(sessions, oapi.NewAppAuthSessionCookie("/api"))
	api := oapi.MakeApi(securedHandler{provider: provider}, false)

	for _, tc := range []struct {
		name          string
		cookie        string
		clearsCookies bool
	}{
		{"expired session", expired.ID.String(), true},
		{"unknown session", uuid.NewString(), true},
		{"malformed cookie", "not-a-session", true},
		{"no cookie", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, oapi.VersionPrefix+"/user_session", nil)
			if tc.cookie != "" {
				request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: tc.cookie})
			}
			recorder := httptest.NewRecorder()

			api.Adapter().ServeHTTP(recorder, request)

			require.Equal(t, http.StatusUnauthorized, recorder.Code)
			var body struct {
				Code   string `json:"code"`
				Detail string `json:"detail"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body), recorder.Body.String())
			require.Equal(t, "unauthenticated", body.Code)
			require.Equal(t, "Sign in to continue.", body.Detail)

			cookies := recorder.Result().Cookies()
			if !tc.clearsCookies {
				require.Empty(t, cookies)
				return
			}
			require.Len(t, cookies, 1)
			require.Equal(t, oapi.AppAuthSessionCookieName, cookies[0].Name)
			require.Empty(t, cookies[0].Value)
			require.Negative(t, cookies[0].MaxAge)
		})
	}
}

func TestSecurityProviderPrefersTheBearerTokenToTheCookie(t *testing.T) {
	token := agentToken(user.RoleMember)
	unknownKind := agentToken(user.RoleMember)
	unknownKind.Kind = "unknown"
	session := &ent.UserAuthSession{ID: uuid.New(), TenantID: 1, UserID: uuid.New(), Role: userauthsession.RoleAdmin, ExpiresAt: time.Now().Add(time.Hour)}
	sessions := storedSessions{
		sessions: map[uuid.UUID]*ent.UserAuthSession{session.ID: session},
		tokens:   map[string]*rez.AuthenticatedToken{"valid-secret": token, "unknown-kind": unknownKind},
	}
	provider := NewRequestSecurityProvider(sessions, oapi.NewAppAuthSessionCookie("/api"))

	authenticate := func(header, cookie string) (context.Context, *httptest.ResponseRecorder, error) {
		request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: cookie})
		request.Header.Set("Authorization", header)
		recorder := httptest.NewRecorder()
		ctx, authErr := provider.AuthenticateRequest(recorder, request)
		return ctx, recorder, authErr
	}

	t.Run("stale cookie with a valid token", func(t *testing.T) {
		ctx, recorder, authErr := authenticate("bearer  valid-secret", uuid.NewString())
		require.NoError(t, authErr)
		ec := execution.GetContext(ctx)
		authenticated, viaToken := ec.Token()
		require.True(t, viaToken)
		require.Equal(t, execution.Token{ID: token.ID, Kind: rez.TokenKindAgentAccess, Audience: testMcpResource}, authenticated)
		require.Equal(t, []string{execution.ScopeMcpRead}, ec.Auth.Scopes)
		require.Empty(t, recorder.Result().Cookies())
	})

	t.Run("valid cookie does not rescue a bad token", func(t *testing.T) {
		for _, header := range []string{"Bearer wrong-secret", "Bearer", "Bearer valid-secret extra"} {
			_, recorder, authErr := authenticate(header, session.ID.String())
			require.ErrorIs(t, authErr, errs.ErrAuthSessionInvalid, header)
			require.Empty(t, recorder.Result().Cookies())
		}
	})

	t.Run("token of an unknown kind is rejected", func(t *testing.T) {
		_, _, authErr := authenticate("Bearer unknown-kind", session.ID.String())
		require.ErrorIs(t, authErr, errs.ErrAuthSessionInvalid)
	})
}

// scopedHandler answers an admin-only operation and a default one once the security middleware lets them through.
// scopedHandler records whether a request reached an operation's handler.
type scopedHandler struct {
	securedHandler
	reached *bool
}

func (h scopedHandler) CompleteOrgSetup(context.Context, *oapi.CompleteOrgSetupRequest) (*oapi.CompleteOrgSetupResponse, error) {
	*h.reached = true
	return &oapi.CompleteOrgSetupResponse{}, nil
}

func (h scopedHandler) GetDocumentSession(context.Context, *oapi.GetDocumentSessionRequest) (*oapi.GetDocumentSessionResponse, error) {
	*h.reached = true
	return &oapi.GetDocumentSessionResponse{}, nil
}

func (h scopedHandler) ConfirmKnowledgeProposal(context.Context, *oapi.ConfirmKnowledgeProposalRequest) (*oapi.ConfirmKnowledgeProposalResponse, error) {
	*h.reached = true
	return &oapi.ConfirmKnowledgeProposalResponse{}, nil
}

func (h scopedHandler) RejectKnowledgeProposal(context.Context, *oapi.RejectKnowledgeProposalRequest) (*oapi.RejectKnowledgeProposalResponse, error) {
	*h.reached = true
	return &oapi.RejectKnowledgeProposalResponse{}, nil
}

func TestSecurityProviderOperationScopes(t *testing.T) {
	tenantID := 1
	session := func(role userauthsession.Role) *ent.UserAuthSession {
		return &ent.UserAuthSession{ID: uuid.New(), TenantID: tenantID, UserID: uuid.New(), Role: role, ExpiresAt: time.Now().Add(time.Hour)}
	}
	admin, member := session(userauthsession.RoleAdmin), session(userauthsession.RoleMember)
	sessions := storedSessions{sessions: map[uuid.UUID]*ent.UserAuthSession{admin.ID: admin, member.ID: member}}
	provider := NewRequestSecurityProvider(sessions, oapi.NewAppAuthSessionCookie("/api"))
	var reached bool
	api := oapi.MakeApi(scopedHandler{securedHandler: securedHandler{provider: provider}, reached: &reached}, false)

	setupPath := oapi.VersionPrefix + "/organizations/" + uuid.NewString() + "/setup"
	documentSessionPath := oapi.VersionPrefix + "/documents/" + uuid.NewString() + "/session"
	proposalPath := oapi.VersionPrefix + "/knowledge/proposals/" + uuid.NewString()
	for _, tc := range []struct {
		name    string
		session *ent.UserAuthSession
		method  string
		path    string
		status  int
	}{
		{"member on admin operation", member, http.MethodPost, setupPath, http.StatusForbidden},
		{"admin on admin operation", admin, http.MethodPost, setupPath, http.StatusOK},
		{"member on document session", member, http.MethodGet, documentSessionPath, http.StatusOK},
		{"member confirms proposal", member, http.MethodPost, proposalPath + "/confirm", http.StatusOK},
		{"member rejects proposal", member, http.MethodPost, proposalPath + "/reject", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"attributes":{}}`
			if tc.path == setupPath {
				body = `{"attributes":{"name":"Org"}}`
			}
			request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: tc.session.ID.String()})
			recorder := httptest.NewRecorder()
			reached = false

			api.Adapter().ServeHTTP(recorder, request)

			require.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			require.Equal(t, tc.status == http.StatusOK, reached, "handler reached")
		})
	}
}

func TestVerifyRequestSecurityMatchesTheAuthenticationMethod(t *testing.T) {
	provider := NewRequestSecurityProvider(storedSessions{}, oapi.NewAppAuthSessionCookie("/api"))
	session := &ent.UserAuthSession{ID: uuid.New(), UserID: uuid.New(), TenantID: 1, ExpiresAt: time.Now().Add(time.Hour), Role: userauthsession.RoleAdmin}
	sessionCtx := execution.NewUserContext(t.Context(), session)
	adminToken := agentToken(user.RoleAdmin)
	tokens := storedSessions{tokens: map[string]*rez.AuthenticatedToken{"admin-secret": adminToken}}
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	tokenCtx, authErr := NewRequestSecurityProvider(tokens, oapi.NewAppAuthSessionCookie("/api")).AuthenticateRequest(httptest.NewRecorder(), request)
	require.NoError(t, authErr)

	require.NoError(t, provider.VerifyRequestSecurity(sessionCtx, oapi.DefaultOperationSecurityMethodOptions))
	require.ErrorIs(t, provider.VerifyRequestSecurity(sessionCtx, oapi.AgentTokenSecurity), errs.ErrForbidden)
	require.NoError(t, provider.VerifyRequestSecurity(tokenCtx, oapi.AgentTokenSecurity))
	require.ErrorIs(t, provider.VerifyRequestSecurity(tokenCtx, oapi.DefaultOperationSecurityMethodOptions), errs.ErrForbidden)
	require.ErrorIs(t, provider.VerifyRequestSecurity(tokenCtx, oapi.ManageOrganizationSecurity), errs.ErrForbidden, "an admin's token cannot manage the organization")
	unknownMethod := oapi.OperationSecurityOptions{{"unknown": {}}}
	require.ErrorIs(t, provider.VerifyRequestSecurity(sessionCtx, unknownMethod), errs.ErrForbidden, "an unknown method fails closed")
	require.ErrorIs(t, provider.VerifyRequestSecurity(tokenCtx, unknownMethod), errs.ErrForbidden, "an unknown method fails closed")
}
