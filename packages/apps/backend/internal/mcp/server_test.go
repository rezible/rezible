package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/test/mocks"
)

const testAudience = "https://app.test/api/mcp"

// fixedAuthenticator authenticates every request as the same identity, or rejects it.
type fixedAuthenticator struct {
	ctx func(context.Context) (context.Context, error)
}

func (a fixedAuthenticator) AuthenticateRequest(_ http.ResponseWriter, r *http.Request) (context.Context, error) {
	return a.ctx(r.Context())
}

// countedTokens counts the uses it records.
type countedTokens struct {
	rez.AgentAccessTokenService
	touches *int
}

func (t countedTokens) TouchAgentAccessToken(context.Context) error {
	*t.touches++
	return nil
}

func tokenContext(audience string, scopes []string) func(context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) {
		identity := execution.TokenIdentity{
			TenantID:  1,
			UserID:    uuid.New(),
			Role:      user.RoleAdmin,
			TokenID:   uuid.New(),
			Kind:      rez.TokenKindAgentAccess,
			ExpiresAt: time.Now().Add(time.Hour),
			Audience:  audience,
			Scopes:    scopes,
		}
		return execution.NewTokenContext(ctx, identity)
	}
}

func TestServerDeniesWithoutCallingToolsOrRecordingUse(t *testing.T) {
	session := &ent.UserAuthSession{ID: uuid.New(), TenantID: 1, UserID: uuid.New(), Role: userauthsession.RoleAdmin, ExpiresAt: time.Now().Add(time.Hour)}
	for _, tc := range []struct {
		name     string
		identity func(context.Context) (context.Context, error)
		status   int
	}{
		{"missing credential", func(context.Context) (context.Context, error) { return nil, errs.ErrAuthSessionMissing }, http.StatusUnauthorized},
		{"rejected credential", func(context.Context) (context.Context, error) { return nil, errs.ErrAuthSessionInvalid }, http.StatusUnauthorized},
		{"wrong audience", tokenContext("https://elsewhere.test/mcp", []string{execution.ScopeMcpRead}), http.StatusUnauthorized},
		{"missing scope", tokenContext(testAudience, nil), http.StatusForbidden},
		{"other scope", tokenContext(testAudience, []string{execution.ScopeOrganizationManage}), http.StatusForbidden},
		{"session", func(ctx context.Context) (context.Context, error) { return execution.NewUserContext(ctx, session), nil }, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var touches int
			learnings := mocks.NewMockOperationalLearningService(t)
			server, serverErr := NewServer(
				fixedAuthenticator{ctx: tc.identity},
				learnings,
				nil,
				countedTokens{touches: &touches},
				frontend.Links{},
				testAudience,
			)
			require.NoError(t, serverErr)
			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + ToolSearchOperationalMemory + `","arguments":{"query":"cache"}}}`
			request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Accept", "application/json, text/event-stream")
			recorder := httptest.NewRecorder()

			server.ServeHTTP(recorder, request)

			require.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			require.Zero(t, touches, "a denied request records no use")
			learnings.AssertNumberOfCalls(t, "SearchOperationalMemory", 0)
		})
	}
}
