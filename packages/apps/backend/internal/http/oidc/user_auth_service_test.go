package oidc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type UserAuthSuite struct {
	test.Suite
}

func TestUserAuthSuite(t *testing.T) {
	suite.Run(t, &UserAuthSuite{Suite: test.NewSuite()})
}

func (s *UserAuthSuite) TestLogoutDeletesSession() {
	sessionID := uuid.New()
	for _, tc := range []struct {
		name    string
		cookie  string
		deletes *uuid.UUID
	}{
		{"session cookie", sessionID.String(), &sessionID},
		{"malformed cookie", "not-a-session", nil},
		{"no cookie", "", nil},
	} {
		s.Run(tc.name, func() {
			sessions := mocks.NewMockAuthSessionService(s.T())
			if tc.deletes != nil {
				sessions.EXPECT().DeleteSession(mock.Anything, *tc.deletes).Return(&ent.NotFoundError{}).Once()
			}
			provider := &UserAuthProvider{
				sess:   sessions,
				cookie: oapi.NewAppAuthSessionCookie("/api"),
				oidc:   &oidcHandler{},
			}
			request := httptest.NewRequest(http.MethodGet, "/logout", nil)
			if tc.cookie != "" {
				request.AddCookie(&http.Cookie{Name: oapi.AppAuthSessionCookieName, Value: tc.cookie})
			}
			recorder := httptest.NewRecorder()

			provider.MakeAuthHandler().ServeHTTP(recorder, request)

			s.Require().Equal(http.StatusFound, recorder.Code)
			s.Require().Equal("/login", recorder.Header().Get("Location"))
			cookies := recorder.Result().Cookies()
			s.Require().Len(cookies, 1)
			s.Require().Equal(oapi.AppAuthSessionCookieName, cookies[0].Name)
			s.Negative(cookies[0].MaxAge)
		})
	}
}

func (s *UserAuthSuite) newTestLoginProvider() (*UserAuthProvider, string) {
	s.T().Helper()
	var issuer string
	oidcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		s.NoError(json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 issuer,
			"authorization_endpoint": issuer + "/authorize",
			"token_endpoint":         issuer + "/token",
			"jwks_uri":               issuer + "/jwks",
		}))
	}))
	s.T().Cleanup(oidcServer.Close)
	issuer = oidcServer.URL

	cfg := rez.DefaultConfig()
	cfg.App.FrontendDomain = "rezible.test"
	cfg.App.ApiDomain = "api.rezible.test"
	cfg.HttpServer.Auth.SessionSecret = []byte(strings.Repeat("s", 32))
	cfg.HttpServer.Auth.Oidc.Issuer = issuer
	cfg.HttpServer.Auth.Oidc.ClientID = "rezible-client"
	cfg.HttpServer.Auth.Oidc.ClientSecret = "rezible-secret"

	provider, providerErr := NewUserAuthProvider(cfg, nil, oapi.NewAppAuthSessionCookie("/api"))
	s.Require().NoError(providerErr)
	return provider, issuer
}

func (s *UserAuthSuite) TestLoginPreservesSafeReturnToAcrossRetries() {
	provider, issuer := s.newTestLoginProvider()
	handler := provider.MakeAuthHandler()
	destination := "/system/changes?proposal=11111111-1111-1111-1111-111111111111"

	for attempt := 1; attempt <= 2; attempt++ {
		request := httptest.NewRequest(http.MethodGet, "/login?return_to="+url.QueryEscape(destination), nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		s.Require().Equal(http.StatusFound, recorder.Code, "attempt %d", attempt)
		location := recorder.Header().Get("Location")
		s.Require().True(strings.HasPrefix(location, issuer+"/authorize?"), "attempt %d redirects to provider, got %q", attempt, location)

		var flowCookie *http.Cookie
		for _, cookie := range recorder.Result().Cookies() {
			if cookie.Name == authFlowCookieName {
				flowCookie = cookie
			}
		}
		s.Require().NotNil(flowCookie, "attempt %d sets auth flow cookie", attempt)

		var state AuthFlowState
		s.Require().NoError(provider.oidc.codec.decode(flowCookie.Value, &state))
		s.Require().Equal(destination, state.ReturnTo, "attempt %d preserves the proposal query parameter", attempt)
	}
}

func (s *UserAuthSuite) TestLoginRejectsUnsafeReturnToAtHttpBoundary() {
	provider, _ := s.newTestLoginProvider()
	handler := provider.MakeAuthHandler()

	unsafeDestinations := []string{
		"//evil.example/path",
		"///evil.example/path",
		"/\\evil.example/path",
		"\\/evil.example",
		"https://evil.example/system/changes",
		"javascript:alert(1)",
		"system/changes",
		"/\t/evil.example",
		"/\r\nLocation: https://evil.example",
		"/api",
		"/api/",
		"/api/auth/logout",
		"/api/v1/proposals",
		"/API/auth/logout",
		"/login",
		"/login/",
		"/login/callback?code=123",
		"/login?flow=true",
		"/system/../api/auth/logout",
		"/./login",
		"/%2f/evil.example",
		"/%5cevil.example",
		"/api%2fauth/logout",
		"/%2e%2e/api/auth/logout",
		"/system//changes",
	}

	for _, destination := range unsafeDestinations {
		s.Run(destination, func() {
			request := httptest.NewRequest(http.MethodGet, "/login?return_to="+url.QueryEscape(destination), nil)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			s.Require().Equal(http.StatusFound, recorder.Code)
			s.Require().Equal("/login?error=create_redirect", recorder.Header().Get("Location"))
			for _, cookie := range recorder.Result().Cookies() {
				s.NotEqual(authFlowCookieName, cookie.Name, "unsafe return_to must not start an auth flow")
			}
		})
	}
}
