package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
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

// callTool calls the tool through an SDK client connected to the server over HTTP, as a permitted agent. A
// transport or protocol failure fails the test.
func callTool(t *testing.T, learnings rez.OperationalLearningService, briefs rez.SituationBriefService, tool string, arguments any) *sdkmcp.CallToolResult {
	t.Helper()
	return callToolWith(t, learnings, briefs, nil, tool, arguments)
}

// callToolWith calls the tool as callTool does, with the entity health service too.
func callToolWith(t *testing.T, learnings rez.OperationalLearningService, briefs rez.SituationBriefService, health rez.EntityHealthService, tool string, arguments any) *sdkmcp.CallToolResult {
	t.Helper()
	var touches int
	server, serverErr := NewServer(
		fixedAuthenticator{ctx: tokenContext(testAudience, []string{execution.ScopeMcpRead})},
		learnings,
		briefs,
		health,
		countedTokens{touches: &touches},
		frontend.Links{},
		testAudience,
	)
	require.NoError(t, serverErr)
	endpoint := httptest.NewServer(server)
	t.Cleanup(endpoint.Close)

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "mcp-test-agent", Version: "1"}, nil)
	session, connectErr := client.Connect(t.Context(), &sdkmcp.StreamableClientTransport{Endpoint: endpoint.URL, MaxRetries: -1}, nil)
	require.NoError(t, connectErr)
	t.Cleanup(func() { _ = session.Close() })
	result, callErr := session.CallTool(t.Context(), &sdkmcp.CallToolParams{Name: tool, Arguments: arguments})
	require.NoError(t, callErr)
	return result
}

// requireInputRejected asserts the SDK rejected the arguments against the tool's input schema, before the tool ran.
func requireInputRejected(t *testing.T, result *sdkmcp.CallToolResult) {
	t.Helper()
	require.True(t, result.IsError)
	require.Nil(t, result.StructuredContent, "an input rejection carries no tool error code")
	require.Len(t, result.Content, 1)
	require.Contains(t, result.Content[0].(*sdkmcp.TextContent).Text, "validating \"arguments\"")
}

// requireToolError asserts the tool ran and failed with the code and public message.
func requireToolError(t *testing.T, result *sdkmcp.CallToolResult, code errs.Code, message string) {
	t.Helper()
	require.True(t, result.IsError)
	require.Equal(t, map[string]any{"code": string(code), "message": message}, result.StructuredContent)
	require.Len(t, result.Content, 1)
	require.Equal(t, message, result.Content[0].(*sdkmcp.TextContent).Text)
}

func TestSearchOperationalMemoryTool(t *testing.T) {
	t.Run("invalid environment ID", func(t *testing.T) {
		learnings := mocks.NewMockOperationalLearningService(t)
		result := callTool(t, learnings, nil, ToolSearchOperationalMemory, map[string]any{"environment_id": "production"})
		requireToolError(t, result, errs.CodeInvalidInput, "environment_id must be an ID")
	})

	t.Run("wrong argument type", func(t *testing.T) {
		learnings := mocks.NewMockOperationalLearningService(t)
		result := callTool(t, learnings, nil, ToolSearchOperationalMemory, map[string]any{"services": 5})
		requireInputRejected(t, result)
	})

	t.Run("domain error", func(t *testing.T) {
		learnings := mocks.NewMockOperationalLearningService(t)
		unknown := errs.New(errs.CodeNotFound, "No service is named nothing-api.")
		learnings.EXPECT().SearchOperationalMemory(mock.Anything, mock.Anything).Return(nil, unknown)
		result := callTool(t, learnings, nil, ToolSearchOperationalMemory, map[string]any{"services": []string{"nothing-api"}})
		requireToolError(t, result, errs.CodeNotFound, "No service is named nothing-api.")
	})

	t.Run("success", func(t *testing.T) {
		environmentID := uuid.New()
		learnings := mocks.NewMockOperationalLearningService(t)
		learnings.EXPECT().SearchOperationalMemory(mock.Anything, rez.SearchOperationalMemoryParams{
			Query:         "cache",
			Services:      []string{"checkout"},
			EnvironmentID: &environmentID,
		}).Return(&rez.OperationalMemoryRecall{Cut: true}, nil)
		result := callTool(t, learnings, nil, ToolSearchOperationalMemory, map[string]any{
			"query":          "cache",
			"services":       []string{"checkout"},
			"environment_id": environmentID.String(),
		})

		require.False(t, result.IsError)
		require.Len(t, result.Content, 1)
		var decoded MemorySearchResult
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*sdkmcp.TextContent).Text), &decoded))
		require.True(t, decoded.LearningsCut)
		require.Empty(t, decoded.Learnings)
	})
}

func TestGetSituationSummaryTool(t *testing.T) {
	t.Run("missing situation", func(t *testing.T) {
		briefs := mocks.NewMockSituationBriefService(t)
		result := callTool(t, nil, briefs, ToolGetSituationSummary, map[string]any{})
		requireInputRejected(t, result)
	})

	t.Run("wrong argument type", func(t *testing.T) {
		briefs := mocks.NewMockSituationBriefService(t)
		result := callTool(t, nil, briefs, ToolGetSituationSummary, map[string]any{"situation_ref_or_service": 12})
		requireInputRejected(t, result)
	})

	t.Run("domain error", func(t *testing.T) {
		briefs := mocks.NewMockSituationBriefService(t)
		briefs.EXPECT().ResolveSituation(mock.Anything, "SIT-999999").Return(uuid.Nil, errs.ErrNotFound)
		result := callTool(t, nil, briefs, ToolGetSituationSummary, map[string]any{"situation_ref_or_service": "SIT-999999"})
		requireToolError(t, result, errs.CodeNotFound, errs.PublicMessage(errs.ErrNotFound))
	})
}

func TestGetEntityHealthTool(t *testing.T) {
	entityID, environmentID := uuid.New(), uuid.New()

	t.Run("missing environment", func(t *testing.T) {
		health := mocks.NewMockEntityHealthService(t)
		result := callToolWith(t, nil, nil, health, ToolGetEntityHealth, map[string]any{"entity_id": entityID.String()})
		requireInputRejected(t, result)
	})

	t.Run("invalid entity ID", func(t *testing.T) {
		health := mocks.NewMockEntityHealthService(t)
		result := callToolWith(t, nil, nil, health, ToolGetEntityHealth, map[string]any{
			"entity_id":      "checkout",
			"environment_id": environmentID.String(),
		})
		requireToolError(t, result, errs.CodeInvalidInput, "entity_id must be an ID")
	})

	t.Run("expired evidence is unknown beside its recorded verdict", func(t *testing.T) {
		recorded := &ent.EntityHealthAssessment{ID: uuid.New(), Verdict: schematypes.EntityHealthHealthy}
		check := &ent.EntityHealthCheck{ID: uuid.New(), Name: "Checkout errors"}
		health := mocks.NewMockEntityHealthService(t)
		health.EXPECT().GetEntityHealth(mock.Anything, rez.EntityHealthScopeParams{EntityID: entityID, EnvironmentID: environmentID}).
			Return(&rez.EntityHealth{
				Scope:        rez.EntityHealthScopeParams{EntityID: entityID, EnvironmentID: environmentID},
				ProfileState: rez.EntityHealthProfileEnabled,
				Verdict:      schematypes.EntityHealthUnknown,
				Reasons:      []schematypes.EntityHealthReason{schematypes.EntityHealthReasonExpired},
				Total:        1,
				Checks: []rez.EntityHealthCheckStatus{{
					Check:   check,
					Verdict: schematypes.EntityHealthUnknown,
					Reasons: []schematypes.EntityHealthReason{schematypes.EntityHealthReasonExpired},
					Latest:  recorded,
				}},
			}, nil)
		result := callToolWith(t, nil, nil, health, ToolGetEntityHealth, map[string]any{
			"entity_id":      entityID.String(),
			"environment_id": environmentID.String(),
		})

		require.False(t, result.IsError)
		var decoded EntityHealthResult
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*sdkmcp.TextContent).Text), &decoded))
		require.Equal(t, "unknown", decoded.Verdict)
		require.Equal(t, []string{"expired"}, decoded.Reasons)
		require.Len(t, decoded.Checks, 1)
		require.Equal(t, "unknown", decoded.Checks[0].Verdict)
		require.NotNil(t, decoded.Checks[0].Latest)
		require.Equal(t, "healthy", decoded.Checks[0].Latest.RecordedVerdict)
	})
}
