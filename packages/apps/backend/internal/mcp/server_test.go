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
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

const testAudience = "https://app.test/api/mcp"

type ServerSuite struct {
	test.Suite
}

func TestServerSuite(t *testing.T) {
	suite.Run(t, &ServerSuite{Suite: test.NewSuite()})
}

// fixedAuthenticator authenticates every request as the same identity, or rejects it.
func (s *ServerSuite) fixedAuthenticator(identity func(context.Context) (context.Context, error)) *mocks.MockHttpRequestAuthenticator {
	authenticator := mocks.NewMockHttpRequestAuthenticator(s.T())
	authenticator.EXPECT().AuthenticateRequest(mock.Anything, mock.Anything).
		RunAndReturn(func(_ http.ResponseWriter, r *http.Request) (context.Context, error) {
			return identity(r.Context())
		})
	return authenticator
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

func (s *ServerSuite) TestDeniesWithoutCallingToolsOrRecordingUse() {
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
		s.Run(tc.name, func() {
			learnings := mocks.NewMockOperationalLearningService(s.T())
			// No expectations: a denied request records no use.
			tokens := mocks.NewMockAgentAccessTokenService(s.T())
			server, serverErr := NewServer(
				s.fixedAuthenticator(tc.identity),
				learnings,
				nil,
				nil,
				tokens,
				frontend.Links{},
				testAudience,
			)
			s.Require().NoError(serverErr)
			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + ToolSearchOperationalMemory + `","arguments":{"query":"cache"}}}`
			request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Accept", "application/json, text/event-stream")
			recorder := httptest.NewRecorder()

			server.ServeHTTP(recorder, request)

			s.Equal(tc.status, recorder.Code, recorder.Body.String())
		})
	}
}

// callTool calls the tool through an SDK client connected to the server over HTTP, as a permitted agent. A
// transport or protocol failure fails the test.
func (s *ServerSuite) callTool(learnings rez.OperationalLearningService, briefs rez.SituationBriefService, tool string, arguments any) *sdkmcp.CallToolResult {
	s.T().Helper()
	return s.callToolWith(learnings, briefs, nil, tool, arguments)
}

// callToolWith calls the tool as callTool does, with the entity health service too.
func (s *ServerSuite) callToolWith(learnings rez.OperationalLearningService, briefs rez.SituationBriefService, health rez.EntityHealthService, tool string, arguments any) *sdkmcp.CallToolResult {
	s.T().Helper()
	// Each permitted HTTP request records a use; the number of requests depends on the SDK transport.
	tokens := mocks.NewMockAgentAccessTokenService(s.T())
	tokens.EXPECT().TouchAgentAccessToken(mock.Anything).Return(nil)
	server, serverErr := NewServer(
		s.fixedAuthenticator(tokenContext(testAudience, []string{execution.ScopeMcpRead})),
		learnings,
		briefs,
		health,
		tokens,
		frontend.Links{},
		testAudience,
	)
	s.Require().NoError(serverErr)
	endpoint := httptest.NewServer(server)
	s.T().Cleanup(endpoint.Close)

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "mcp-test-agent", Version: "1"}, nil)
	session, connectErr := client.Connect(s.T().Context(), &sdkmcp.StreamableClientTransport{Endpoint: endpoint.URL, MaxRetries: -1}, nil)
	s.Require().NoError(connectErr)
	s.T().Cleanup(func() { _ = session.Close() })
	result, callErr := session.CallTool(s.T().Context(), &sdkmcp.CallToolParams{Name: tool, Arguments: arguments})
	s.Require().NoError(callErr)
	return result
}

// requireInputRejected asserts the SDK rejected the arguments against the tool's input schema, before the tool ran.
func (s *ServerSuite) requireInputRejected(result *sdkmcp.CallToolResult) {
	s.T().Helper()
	s.Require().True(result.IsError)
	s.Require().Nil(result.StructuredContent, "an input rejection carries no tool error code")
	s.Require().Len(result.Content, 1)
	s.Require().Contains(result.Content[0].(*sdkmcp.TextContent).Text, "validating \"arguments\"")
}

// requireToolError asserts the tool ran and failed with the code and public message.
func (s *ServerSuite) requireToolError(result *sdkmcp.CallToolResult, code errs.Code, message string) {
	s.T().Helper()
	s.Require().True(result.IsError)
	s.Require().Equal(map[string]any{"code": string(code), "message": message}, result.StructuredContent)
	s.Require().Len(result.Content, 1)
	s.Require().Equal(message, result.Content[0].(*sdkmcp.TextContent).Text)
}

func (s *ServerSuite) TestSearchOperationalMemoryTool() {
	s.Run("invalid environment ID", func() {
		learnings := mocks.NewMockOperationalLearningService(s.T())
		result := s.callTool(learnings, nil, ToolSearchOperationalMemory, map[string]any{"environment_id": "production"})
		s.requireToolError(result, errs.CodeInvalidInput, "environment_id must be an ID")
	})

	s.Run("wrong argument type", func() {
		learnings := mocks.NewMockOperationalLearningService(s.T())
		result := s.callTool(learnings, nil, ToolSearchOperationalMemory, map[string]any{"services": 5})
		s.requireInputRejected(result)
	})

	s.Run("domain error", func() {
		learnings := mocks.NewMockOperationalLearningService(s.T())
		unknown := errs.New(errs.CodeNotFound, "No service is named nothing-api.")
		learnings.EXPECT().SearchOperationalMemory(mock.Anything, mock.Anything).Return(nil, unknown)
		result := s.callTool(learnings, nil, ToolSearchOperationalMemory, map[string]any{"services": []string{"nothing-api"}})
		s.requireToolError(result, errs.CodeNotFound, "No service is named nothing-api.")
	})

	s.Run("success", func() {
		environmentID := uuid.New()
		learnings := mocks.NewMockOperationalLearningService(s.T())
		learnings.EXPECT().SearchOperationalMemory(mock.Anything, rez.SearchOperationalMemoryParams{
			Query:         "cache",
			Services:      []string{"checkout"},
			EnvironmentID: &environmentID,
		}).Return(&rez.OperationalMemoryRecall{Cut: true}, nil)
		result := s.callTool(learnings, nil, ToolSearchOperationalMemory, map[string]any{
			"query":          "cache",
			"services":       []string{"checkout"},
			"environment_id": environmentID.String(),
		})

		s.Require().False(result.IsError)
		s.Require().Len(result.Content, 1)
		var decoded MemorySearchResult
		s.Require().NoError(json.Unmarshal([]byte(result.Content[0].(*sdkmcp.TextContent).Text), &decoded))
		s.Require().True(decoded.LearningsCut)
		s.Require().Empty(decoded.Learnings)
	})
}

func (s *ServerSuite) TestGetSituationSummaryTool() {
	s.Run("missing situation", func() {
		briefs := mocks.NewMockSituationBriefService(s.T())
		result := s.callTool(nil, briefs, ToolGetSituationSummary, map[string]any{})
		s.requireInputRejected(result)
	})

	s.Run("wrong argument type", func() {
		briefs := mocks.NewMockSituationBriefService(s.T())
		result := s.callTool(nil, briefs, ToolGetSituationSummary, map[string]any{"situation_ref_or_service": 12})
		s.requireInputRejected(result)
	})

	s.Run("domain error", func() {
		briefs := mocks.NewMockSituationBriefService(s.T())
		briefs.EXPECT().ResolveSituation(mock.Anything, "SIT-999999").Return(uuid.Nil, errs.ErrNotFound)
		result := s.callTool(nil, briefs, ToolGetSituationSummary, map[string]any{"situation_ref_or_service": "SIT-999999"})
		s.requireToolError(result, errs.CodeNotFound, errs.PublicMessage(errs.ErrNotFound))
	})
}

func (s *ServerSuite) TestGetEntityHealthTool() {
	entityID, environmentID := uuid.New(), uuid.New()

	s.Run("missing environment", func() {
		health := mocks.NewMockEntityHealthService(s.T())
		result := s.callToolWith(nil, nil, health, ToolGetEntityHealth, map[string]any{"entity_id": entityID.String()})
		s.requireInputRejected(result)
	})

	s.Run("invalid entity ID", func() {
		health := mocks.NewMockEntityHealthService(s.T())
		result := s.callToolWith(nil, nil, health, ToolGetEntityHealth, map[string]any{
			"entity_id":      "checkout",
			"environment_id": environmentID.String(),
		})
		s.requireToolError(result, errs.CodeInvalidInput, "entity_id must be an ID")
	})

	s.Run("expired evidence is unknown beside its recorded verdict", func() {
		recorded := &ent.EntityHealthAssessment{ID: uuid.New(), Verdict: schematypes.EntityHealthHealthy}
		check := &ent.EntityHealthCheck{ID: uuid.New(), Name: "Checkout errors"}
		health := mocks.NewMockEntityHealthService(s.T())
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
		result := s.callToolWith(nil, nil, health, ToolGetEntityHealth, map[string]any{
			"entity_id":      entityID.String(),
			"environment_id": environmentID.String(),
		})

		s.Require().False(result.IsError)
		var decoded EntityHealthResult
		s.Require().NoError(json.Unmarshal([]byte(result.Content[0].(*sdkmcp.TextContent).Text), &decoded))
		s.Require().Equal("unknown", decoded.Verdict)
		s.Require().Equal([]string{"expired"}, decoded.Reasons)
		s.Require().Len(decoded.Checks, 1)
		s.Require().Equal("unknown", decoded.Checks[0].Verdict)
		s.Require().NotNil(decoded.Checks[0].Latest)
		s.Require().Equal("healthy", decoded.Checks[0].Latest.RecordedVerdict)
	})
}
