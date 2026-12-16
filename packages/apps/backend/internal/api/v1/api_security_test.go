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
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type SecurityProviderSuite struct {
	test.Suite
}

func TestSecurityProviderSuite(t *testing.T) {
	suite.Run(t, &SecurityProviderSuite{Suite: test.NewSuite()})
}

// newUserAPI is a test API whose requests run as the session's user.
func newUserAPI(t *testing.T, session *ent.UserAuthSession) humatest.TestAPI {
	_, api := humatest.New(t)
	api.UseMiddleware(func(hctx huma.Context, next func(huma.Context)) {
		next(huma.WithContext(hctx, execution.NewUserContext(hctx.Context(), session)))
	})
	return api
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

func (s *SecurityProviderSuite) TestRejectedSessions() {
	expired := &ent.UserAuthSession{ID: uuid.New(), ExpiresAt: time.Now().Add(-time.Minute)}
	unknownID := uuid.New()

	for _, tc := range []struct {
		name          string
		cookie        string
		expect        func(*mocks.MockAuthSessionService)
		clearsCookies bool
	}{
		{"expired session", expired.ID.String(), func(m *mocks.MockAuthSessionService) {
			m.EXPECT().LookupSession(mock.Anything, expired.ID).Return(expired, nil)
		}, true},
		{"unknown session", unknownID.String(), func(m *mocks.MockAuthSessionService) {
			m.EXPECT().LookupSession(mock.Anything, unknownID).Return(nil, &ent.NotFoundError{})
		}, true},
		{"malformed cookie", "not-a-session", nil, true},
		{"no cookie", "", nil, false},
	} {
		s.Run(tc.name, func() {
			sessions := mocks.NewMockAuthSessionService(s.T())
			if tc.expect != nil {
				tc.expect(sessions)
			}
			provider := NewRequestSecurityProvider(sessions, oapi.NewAppAuthSessionCookie("/api"))
			api := oapi.MakeApi(securedHandler{provider: provider}, false)
			request := httptest.NewRequest(http.MethodGet, oapi.VersionPrefix+"/user_session", nil)
			if tc.cookie != "" {
				request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: tc.cookie})
			}
			recorder := httptest.NewRecorder()

			api.Adapter().ServeHTTP(recorder, request)

			s.Require().Equal(http.StatusUnauthorized, recorder.Code)
			var body struct {
				Code   string `json:"code"`
				Detail string `json:"detail"`
			}
			s.Require().NoError(json.Unmarshal(recorder.Body.Bytes(), &body), recorder.Body.String())
			s.Equal("unauthenticated", body.Code)
			s.Equal("Sign in to continue.", body.Detail)

			cookies := recorder.Result().Cookies()
			if !tc.clearsCookies {
				s.Empty(cookies)
				return
			}
			s.Require().Len(cookies, 1)
			s.Equal(oapi.AppAuthSessionCookieName, cookies[0].Name)
			s.Empty(cookies[0].Value)
			s.Negative(cookies[0].MaxAge)
		})
	}
}

func (s *SecurityProviderSuite) TestPrefersTheBearerTokenToTheCookie() {
	token := agentToken(user.RoleMember)
	unknownKind := agentToken(user.RoleMember)
	unknownKind.Kind = "unknown"
	session := &ent.UserAuthSession{ID: uuid.New(), TenantID: 1, UserID: uuid.New(), Role: userauthsession.RoleAdmin, ExpiresAt: time.Now().Add(time.Hour)}

	// authenticate sends the header and cookie to a provider whose sessions only answer the expected calls,
	// so a cookie lookup fails the test.
	authenticate := func(sessions *mocks.MockAuthSessionService, header, cookie string) (context.Context, *httptest.ResponseRecorder, error) {
		provider := NewRequestSecurityProvider(sessions, oapi.NewAppAuthSessionCookie("/api"))
		request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: cookie})
		request.Header.Set("Authorization", header)
		recorder := httptest.NewRecorder()
		ctx, authErr := provider.AuthenticateRequest(recorder, request)
		return ctx, recorder, authErr
	}

	s.Run("stale cookie with a valid token", func() {
		sessions := mocks.NewMockAuthSessionService(s.T())
		sessions.EXPECT().CreateForToken(mock.Anything, "valid-secret").Return(token, nil)

		ctx, recorder, authErr := authenticate(sessions, "bearer  valid-secret", uuid.NewString())

		s.Require().NoError(authErr)
		ec := execution.GetContext(ctx)
		authenticated, viaToken := ec.Token()
		s.Require().True(viaToken)
		s.Equal(execution.Token{ID: token.ID, Kind: rez.TokenKindAgentAccess, Audience: testMcpResource}, authenticated)
		s.Equal([]string{execution.ScopeMcpRead}, ec.Auth.Scopes)
		s.Empty(recorder.Result().Cookies())
	})

	s.Run("valid cookie does not rescue a bad token", func() {
		for _, header := range []string{"Bearer wrong-secret", "Bearer", "Bearer valid-secret extra"} {
			sessions := mocks.NewMockAuthSessionService(s.T())
			if header == "Bearer wrong-secret" {
				sessions.EXPECT().CreateForToken(mock.Anything, "wrong-secret").Return(nil, errs.ErrAuthSessionInvalid)
			}

			_, recorder, authErr := authenticate(sessions, header, session.ID.String())

			s.Require().ErrorIs(authErr, errs.ErrAuthSessionInvalid, header)
			s.Empty(recorder.Result().Cookies())
		}
	})

	s.Run("token of an unknown kind is rejected", func() {
		sessions := mocks.NewMockAuthSessionService(s.T())
		sessions.EXPECT().CreateForToken(mock.Anything, "unknown-kind").Return(unknownKind, nil)

		_, _, authErr := authenticate(sessions, "Bearer unknown-kind", session.ID.String())

		s.Require().ErrorIs(authErr, errs.ErrAuthSessionInvalid)
	})
}

func (s *SecurityProviderSuite) TestOperationScopes() {
	tenantID := 1
	session := func(role userauthsession.Role) *ent.UserAuthSession {
		return &ent.UserAuthSession{ID: uuid.New(), TenantID: tenantID, UserID: uuid.New(), Role: role, ExpiresAt: time.Now().Add(time.Hour)}
	}
	admin, member := session(userauthsession.RoleAdmin), session(userauthsession.RoleMember)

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
		s.Run(tc.name, func() {
			sessions := mocks.NewMockAuthSessionService(s.T())
			sessions.EXPECT().LookupSession(mock.Anything, tc.session.ID).Return(tc.session, nil)
			provider := NewRequestSecurityProvider(sessions, oapi.NewAppAuthSessionCookie("/api"))
			var reached bool
			api := oapi.MakeApi(scopedHandler{securedHandler: securedHandler{provider: provider}, reached: &reached}, false)
			body := `{"attributes":{}}`
			if tc.path == setupPath {
				body = `{"attributes":{"name":"Org"}}`
			}
			request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: tc.session.ID.String()})
			recorder := httptest.NewRecorder()

			api.Adapter().ServeHTTP(recorder, request)

			s.Require().Equal(tc.status, recorder.Code, recorder.Body.String())
			s.Equal(tc.status == http.StatusOK, reached, "handler reached")
		})
	}
}

func (s *SecurityProviderSuite) TestVerifyRequestSecurityMatchesTheAuthenticationMethod() {
	provider := NewRequestSecurityProvider(mocks.NewMockAuthSessionService(s.T()), oapi.NewAppAuthSessionCookie("/api"))
	session := &ent.UserAuthSession{ID: uuid.New(), UserID: uuid.New(), TenantID: 1, ExpiresAt: time.Now().Add(time.Hour), Role: userauthsession.RoleAdmin}
	sessionCtx := execution.NewUserContext(s.T().Context(), session)
	tokens := mocks.NewMockAuthSessionService(s.T())
	tokens.EXPECT().CreateForToken(mock.Anything, "admin-secret").Return(agentToken(user.RoleAdmin), nil)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	tokenCtx, authErr := NewRequestSecurityProvider(tokens, oapi.NewAppAuthSessionCookie("/api")).AuthenticateRequest(httptest.NewRecorder(), request)
	s.Require().NoError(authErr)

	s.Require().NoError(provider.VerifyRequestSecurity(sessionCtx, oapi.DefaultOperationSecurityMethodOptions))
	s.ErrorIs(provider.VerifyRequestSecurity(sessionCtx, oapi.AgentTokenSecurity), errs.ErrForbidden)
	s.Require().NoError(provider.VerifyRequestSecurity(tokenCtx, oapi.AgentTokenSecurity))
	s.ErrorIs(provider.VerifyRequestSecurity(tokenCtx, oapi.DefaultOperationSecurityMethodOptions), errs.ErrForbidden)
	s.ErrorIs(provider.VerifyRequestSecurity(tokenCtx, oapi.ManageOrganizationSecurity), errs.ErrForbidden, "an admin's token cannot manage the organization")
	unknownMethod := oapi.OperationSecurityOptions{{"unknown": {}}}
	s.ErrorIs(provider.VerifyRequestSecurity(sessionCtx, unknownMethod), errs.ErrForbidden, "an unknown method fails closed")
	s.ErrorIs(provider.VerifyRequestSecurity(tokenCtx, unknownMethod), errs.ErrForbidden, "an unknown method fails closed")
}
