package db

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/test"
)

// testMcpResource is the MCP endpoint's resource URI in service tests.
const testMcpResource = "https://app.test/api/mcp"

type AgentAccessTokenServiceSuite struct {
	dbTestSuite
}

func TestAgentAccessTokenServiceSuite(t *testing.T) {
	suite.Run(t, &AgentAccessTokenServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

type agentAccessTokenServiceFixture struct {
	s        *AgentAccessTokenServiceSuite
	tdb      rez.Database
	tokens   *AgentAccessTokenService
	sessions *AuthSessionService
	clock    *test.Clock
}

func (s *AgentAccessTokenServiceSuite) newAgentAccessTokenServiceFixture(ctx context.Context, tdb rez.Database) *agentAccessTokenServiceFixture {
	clock := test.NewClock(time.Now())
	tokens, tokensErr := NewAgentAccessTokenService(tdb, clock)
	s.Require().NoError(tokensErr)
	sessions, sessionsErr := NewAuthSessionService(tdb, nil, nil, test.NewClock(time.Now()), testMcpResource)
	s.Require().NoError(sessionsErr)
	return &agentAccessTokenServiceFixture{s: s, tdb: tdb, tokens: tokens, sessions: sessions, clock: clock}
}

func (f *agentAccessTokenServiceFixture) create(ctx context.Context) *rez.CreatedAgentAccessToken {
	params := rez.CreateAgentAccessTokenParams{Name: "laptop", ExpiresAt: time.Now().Add(24 * time.Hour)}
	created, createErr := f.tokens.CreateAgentAccessToken(ctx, params)
	f.s.Require().NoError(createErr)
	return created
}

// tokenContext is the context of a request authenticated with the agent access token.
func (s *AgentAccessTokenServiceSuite) tokenContext(token *ent.AgentAccessToken) context.Context {
	identity := execution.TokenIdentity{
		TenantID:  token.TenantID,
		UserID:    token.UserID,
		Role:      user.RoleMember,
		TokenID:   token.ID,
		Kind:      rez.TokenKindAgentAccess,
		ExpiresAt: token.ExpiresAt,
		Audience:  testMcpResource,
		Scopes:    []string{execution.ScopeMcpRead},
	}
	ctx, ctxErr := execution.NewTokenContext(s.T().Context(), identity)
	s.Require().NoError(ctxErr)
	return ctx
}

func (s *AgentAccessTokenServiceSuite) TestTokenAuthenticatesAsItsUserUntilRevoked() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "Coder")
	f := s.newAgentAccessTokenServiceFixture(ctx, tdb)
	created := f.create(ctx)

	authenticated, authErr := f.sessions.CreateForToken(s.T().Context(), created.Secret)
	s.Require().NoError(authErr)
	s.Equal(created.Token.ID, authenticated.ID)
	s.Equal(rez.TokenKindAgentAccess, authenticated.Kind)
	s.Equal(identity.Session.UserID, authenticated.User.ID)
	s.Equal(identity.Session.TenantID, authenticated.User.TenantID)
	s.Equal(testMcpResource, authenticated.Audience)
	s.Equal([]string{execution.ScopeMcpRead}, authenticated.Scopes)

	_, unknownErr := f.sessions.CreateForToken(s.T().Context(), created.Secret+"x")
	s.ErrorIs(unknownErr, errs.ErrAuthSessionInvalid)

	_, revokeErr := f.tokens.RevokeAgentAccessToken(ctx, created.Token.ID)
	s.Require().NoError(revokeErr)
	_, revokedErr := f.sessions.CreateForToken(s.T().Context(), created.Secret)
	s.ErrorIs(revokedErr, errs.ErrAuthSessionInvalid)
}

func (s *AgentAccessTokenServiceSuite) TestAdminTokenGrantsOnlyMcpRead() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "Coder")
	f := s.newAgentAccessTokenServiceFixture(ctx, tdb)
	created := f.create(ctx)
	tenantCtx := execution.NewTenantContext(s.T().Context(), identity.Session.TenantID)
	promote := f.tdb.Client(tenantCtx).User.UpdateOneID(identity.Session.UserID).
		SetRole(user.RoleAdmin)
	s.Require().NoError(promote.Exec(tenantCtx))

	authenticated, authErr := f.sessions.CreateForToken(s.T().Context(), created.Secret)
	s.Require().NoError(authErr)
	s.Equal(user.RoleAdmin, authenticated.User.Role)
	s.Equal([]string{execution.ScopeMcpRead}, authenticated.Scopes, "the role grants the token nothing more")
}

func (s *AgentAccessTokenServiceSuite) TestTokenStopsWhenItsUserIsRemoved() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "Coder")
	f := s.newAgentAccessTokenServiceFixture(ctx, tdb)
	created := f.create(ctx)

	tenantCtx := execution.NewTenantContext(s.T().Context(), identity.Session.TenantID)
	client := f.tdb.Client(tenantCtx)
	_, deleteSessionsErr := client.UserAuthSession.Delete().Exec(tenantCtx)
	s.Require().NoError(deleteSessionsErr)
	s.Require().NoError(client.User.DeleteOneID(identity.Session.UserID).Exec(tenantCtx))

	_, removedErr := f.sessions.CreateForToken(s.T().Context(), created.Secret)
	s.ErrorIs(removedErr, errs.ErrAuthSessionInvalid)
}

func (s *AgentAccessTokenServiceSuite) TestExpiredTokenIsRejected() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "Coder")
	f := s.newAgentAccessTokenServiceFixture(ctx, tdb)
	// The service only creates tokens that expire later, so the expired one is stored directly.
	secret, secretErr := newAgentAccessSecret()
	s.Require().NoError(secretErr)
	createExpired := f.tdb.Client(ctx).AgentAccessToken.Create().
		SetUserID(identity.Session.UserID).
		SetName("old").
		SetTokenHash(secret.hash()).
		SetExpiresAt(time.Now().Add(-time.Minute))
	s.Require().NoError(createExpired.Exec(ctx))

	_, expiredErr := f.sessions.CreateForToken(s.T().Context(), string(secret))
	s.ErrorIs(expiredErr, errs.ErrAuthSessionExpired)
}

func (s *AgentAccessTokenServiceSuite) TestTokensAreManagedOnlyThroughASession() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "Coder")
	f := s.newAgentAccessTokenServiceFixture(ctx, tdb)
	created := f.create(ctx)
	tokenCtx := s.tokenContext(created.Token)

	_, listErr := f.tokens.ListAgentAccessTokens(tokenCtx)
	s.ErrorIs(listErr, errs.ErrForbidden)
	_, createErr := f.tokens.CreateAgentAccessToken(tokenCtx, rez.CreateAgentAccessTokenParams{Name: "more", ExpiresAt: time.Now().Add(time.Hour)})
	s.ErrorIs(createErr, errs.ErrForbidden)
	_, revokeErr := f.tokens.RevokeAgentAccessToken(tokenCtx, created.Token.ID)
	s.ErrorIs(revokeErr, errs.ErrForbidden)

	tooLong := rez.CreateAgentAccessTokenParams{Name: "forever", ExpiresAt: time.Now().Add(2 * maxAgentAccessTokenLifetime)}
	_, tooLongErr := f.tokens.CreateAgentAccessToken(ctx, tooLong)
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(tooLongErr))

	listed, listedErr := f.tokens.ListAgentAccessTokens(ctx)
	s.Require().NoError(listedErr)
	s.Require().Len(listed, 1)
	s.Equal("laptop", listed[0].Name)
}

func (s *AgentAccessTokenServiceSuite) TestTouchMarksOnlyAnAgentAccessTokenUsed() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "Coder")
	f := s.newAgentAccessTokenServiceFixture(ctx, tdb)
	created := f.create(ctx)
	other := f.create(ctx)
	tokenCtx := s.tokenContext(created.Token)

	s.Require().NoError(f.tokens.TouchAgentAccessToken(tokenCtx))
	used, usedErr := f.tdb.Client(ctx).AgentAccessToken.Get(ctx, created.Token.ID)
	s.Require().NoError(usedErr)
	s.Require().NotNil(used.LastUsedAt)
	untouched, untouchedErr := f.tdb.Client(ctx).AgentAccessToken.Get(ctx, other.Token.ID)
	s.Require().NoError(untouchedErr)
	s.Nil(untouched.LastUsedAt, "only the token used is marked")
	lastUsedAt := func() time.Time {
		return *f.tdb.Client(ctx).AgentAccessToken.GetX(ctx, created.Token.ID).LastUsedAt
	}

	f.clock.Advance(30 * time.Second)
	s.Require().NoError(f.tokens.TouchAgentAccessToken(tokenCtx))
	s.True(used.LastUsedAt.Equal(lastUsedAt()), "a use within the minute writes nothing")

	f.clock.Advance(31 * time.Second)
	s.Require().NoError(f.tokens.TouchAgentAccessToken(tokenCtx))
	s.True(lastUsedAt().After(*used.LastUsedAt), "a use after the minute moves last use")

	s.ErrorIs(f.tokens.TouchAgentAccessToken(ctx), errs.ErrForbidden, "a session has no agent access token")
}
