package execution

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent/user"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	exec := Context{
		ActorKind: KindUser,
		Auth: Auth{
			TenantID: new(42),
			UserID:   new(uuid.New()),
		},
		Provenance: Provenance{
			ID:       "456",
			Source:   SourceHTTP,
			ParentID: new("123"),
		},
	}

	encoded, encErr := exec.Encode()
	require.NoError(t, encErr)

	decoded, restErr := DecodeContext(encoded)
	require.NoError(t, restErr)
	require.Equal(t, exec, decoded)
}

func TestAnonymousValidateRejectsAuth(t *testing.T) {
	exec := Context{
		ActorKind: KindAnonymous,
		Auth:      Auth{UserID: new(uuid.New())},
	}
	require.Error(t, exec.validate())
}

func TestTenantContextReplacesParentAuthAndRoundTrips(t *testing.T) {
	parent := SetContext(t.Context(), Context{
		ActorKind: KindUser,
		Auth: Auth{
			TenantID:            new(7),
			UserID:              new(uuid.New()),
			AgentSessionID:      new(uuid.New()),
			ImpersonatingUserID: new(uuid.New()),
			Scopes:              []string{"admin"},
		},
		Provenance: Provenance{
			ID:       "parent-id",
			Source:   SourceJob,
			ParentID: new("root-id"),
		},
	})

	ctx := NewTenantContext(parent, 42)
	got := GetContext(ctx)
	require.Equal(t, KindTenant, got.ActorKind)
	require.Equal(t, Auth{TenantID: new(42)}, got.Auth)
	require.Equal(t, GetContext(parent).Provenance, got.Provenance)
	require.False(t, got.IsSystem())
	_, hasUser := got.UserID()
	require.False(t, hasUser)

	encoded, encodeErr := got.Encode()
	require.NoError(t, encodeErr)
	decoded, decodeErr := DecodeContext(encoded)
	require.NoError(t, decodeErr)
	require.Equal(t, got, decoded)
}

func TestTenantValidationRequiresTenantIDWithoutRequiringPositiveID(t *testing.T) {
	require.Error(t, (Context{ActorKind: KindTenant}).validate())
	require.NoError(t, (Context{ActorKind: KindTenant, Auth: Auth{TenantID: new(0)}}).validate())
	require.Error(t, (Context{ActorKind: KindTenant, Auth: Auth{
		TenantID: new(42),
		UserID:   new(uuid.New()),
	}}).validate())
}

func TestDecodeKeepsStoredSystemKindExplicit(t *testing.T) {
	legacySystem := Context{ActorKind: KindSystem, Auth: Auth{TenantID: new(42)}}
	encoded, encodeErr := legacySystem.Encode()
	require.NoError(t, encodeErr)
	decoded, decodeErr := DecodeContext(encoded)
	require.NoError(t, decodeErr)
	require.Equal(t, KindSystem, decoded.ActorKind)
	require.True(t, decoded.IsSystem())
	require.Equal(t, legacySystem, decoded)
}

func validTokenIdentity() TokenIdentity {
	return TokenIdentity{
		TenantID:  42,
		UserID:    uuid.New(),
		Role:      user.RoleAdmin,
		TokenID:   uuid.New(),
		Kind:      rez.TokenKindAgentAccess,
		ExpiresAt: time.Now().Add(time.Hour).UTC(),
		Audience:  "https://app.test/api/mcp",
		Scopes:    []string{ScopeMcpRead},
	}
}

func TestTokenContextRoundTrips(t *testing.T) {
	identity := validTokenIdentity()
	ctx, ctxErr := NewTokenContext(t.Context(), identity)
	require.NoError(t, ctxErr)
	got := GetContext(ctx)
	require.True(t, got.IsUser())
	token, viaToken := got.Token()
	require.True(t, viaToken)
	require.Equal(t, Token{ID: identity.TokenID, Kind: rez.TokenKindAgentAccess, Audience: identity.Audience}, token)
	require.True(t, got.HasScope(ScopeMcpRead))
	require.False(t, got.HasScope(ScopeOrganizationManage), "the user's role grants the token nothing")

	encoded, encodeErr := got.Encode()
	require.NoError(t, encodeErr)
	decoded, decodeErr := DecodeContext(encoded)
	require.NoError(t, decodeErr)
	require.Equal(t, got, decoded)
}

func TestTokenContextRejectsInvalidRecords(t *testing.T) {
	for name, change := range map[string]func(*TokenIdentity){
		"zero expiry":      func(identity *TokenIdentity) { identity.ExpiresAt = time.Time{} },
		"missing id":       func(identity *TokenIdentity) { identity.TokenID = uuid.Nil },
		"unknown kind":     func(identity *TokenIdentity) { identity.Kind = "unknown" },
		"missing kind":     func(identity *TokenIdentity) { identity.Kind = "" },
		"missing audience": func(identity *TokenIdentity) { identity.Audience = "" },
	} {
		t.Run(name, func(t *testing.T) {
			identity := validTokenIdentity()
			change(&identity)
			_, ctxErr := NewTokenContext(t.Context(), identity)
			require.Error(t, ctxErr)
		})
	}

	ctx, ctxErr := NewTokenContext(t.Context(), validTokenIdentity())
	require.NoError(t, ctxErr)
	withoutExpiry := GetContext(ctx)
	withoutExpiry.Auth.ExpiresAt = nil
	require.Error(t, withoutExpiry.validate(), "a token needs its expiry")

	tenantWithToken := Context{ActorKind: KindTenant, Auth: Auth{TenantID: new(42), Token: GetContext(ctx).Auth.Token}}
	require.Error(t, tenantWithToken.validate(), "only a user carries a token")
}

func TestDecodeRejectsStoredTokenRecords(t *testing.T) {
	userID := uuid.NewString()
	for name, auth := range map[string]string{
		"legacy agent access token": `{"tenant_id":42,"user_id":"` + userID + `","agent_access_token_id":"` + uuid.NewString() + `"}`,
		"unknown kind":              `{"tenant_id":42,"user_id":"` + userID + `","exp":"2030-01-01T00:00:00Z","token":{"id":"` + uuid.NewString() + `","kind":"other","aud":"https://app.test/api/mcp"}}`,
		"incomplete token":          `{"tenant_id":42,"user_id":"` + userID + `","exp":"2030-01-01T00:00:00Z","token":{"kind":"agent_access"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			encoded := `{"v":1,"ctx":{"actor_kind":"user","auth":` + auth + `,"provenance":{"source":"http"}}}`
			_, decodeErr := DecodeContext([]byte(encoded))
			require.Error(t, decodeErr)
		})
	}
}

func TestDecodeKeepsStoredSessionAndJobContexts(t *testing.T) {
	userID := uuid.NewString()
	for name, encoded := range map[string]string{
		"session": `{"v":1,"ctx":{"actor_kind":"user","auth":{"tenant_id":42,"scopes":["organization:manage"],"user_id":"` + userID + `","role":"admin","exp":"2030-01-01T00:00:00Z"},"provenance":{"id":"a","source":"http"}}}`,
		"job":     `{"v":1,"ctx":{"actor_kind":"tenant","auth":{"tenant_id":42},"provenance":{"id":"b","source":"job","parent_id":"a"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			decoded, decodeErr := DecodeContext([]byte(encoded))
			require.NoError(t, decodeErr)
			_, viaToken := decoded.Token()
			require.False(t, viaToken)
			tenantID, hasTenant := decoded.TenantID()
			require.True(t, hasTenant)
			require.Equal(t, 42, tenantID)
		})
	}
}
