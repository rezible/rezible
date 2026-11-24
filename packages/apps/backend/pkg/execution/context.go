package execution

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/user"
)

type (
	ActorKind string
	Context   struct {
		ActorKind  ActorKind  `json:"actor_kind"`
		Auth       Auth       `json:"auth"`
		Provenance Provenance `json:"provenance"`
	}

	Auth struct {
		TenantID            *int       `json:"tenant_id,omitempty"`
		Scopes              []string   `json:"scopes,omitempty"`
		UserID              *uuid.UUID `json:"user_id,omitempty"`
		Role                user.Role  `json:"role,omitempty"`
		AgentSessionID      *uuid.UUID `json:"agent_session_id,omitempty"`
		ImpersonatingUserID *uuid.UUID `json:"impersonating_user_id,omitempty"`
		ExpiresAt           *time.Time `json:"exp,omitempty"`
	}

	SourceKind string
	Provenance struct {
		ID       string     `json:"id,omitempty"`
		Source   SourceKind `json:"source"`
		ParentID *string    `json:"parent_id,omitempty"`
	}
)

const (
	KindAnonymous ActorKind = "anonymous"
	KindUser      ActorKind = "user"
	KindAiAgent   ActorKind = "ai_agent"
	KindTenant    ActorKind = "tenant"
	KindSystem    ActorKind = "system"

	SourceHTTP     SourceKind = "http"
	SourceJob      SourceKind = "job"
	SourceCLI      SourceKind = "cli"
	SourceInternal SourceKind = "internal"
)

const ScopeOrganizationManage = "organization:manage"

// roleScopes are the scopes each user role grants.
var roleScopes = map[user.Role][]string{
	user.RoleAdmin:  {ScopeOrganizationManage},
	user.RoleMember: nil,
}

func (c Context) HasScope(scope string) bool {
	return slices.Contains(c.Auth.Scopes, scope)
}

func (c Context) IsAnonymous() bool {
	return c.ActorKind == KindAnonymous
}

func (c Context) IsSystem() bool {
	return c.ActorKind == KindSystem
}

func (c Context) IsUser() bool {
	return c.ActorKind == KindUser
}

func (c Context) IsAiAgent() bool {
	return c.ActorKind == KindAiAgent
}

func (c Context) TenantID() (int, bool) {
	if c.Auth.TenantID == nil {
		return -1, false
	}
	return *c.Auth.TenantID, true
}

func (c Context) UserID() (uuid.UUID, bool) {
	if c.Auth.UserID == nil {
		return uuid.Nil, false
	}
	return *c.Auth.UserID, true
}

func (c Context) AgentSessionID() (uuid.UUID, bool) {
	if c.Auth.AgentSessionID == nil {
		return uuid.Nil, false
	}
	return *c.Auth.AgentSessionID, true
}

type ctxKey struct{}

func ContextExists(ctx context.Context) bool {
	_, ok := ctx.Value(ctxKey{}).(Context)
	return ok
}

func SetContext(ctx context.Context, exec Context) context.Context {
	if err := exec.validate(); err != nil {
		panic(err)
	}
	return context.WithValue(ctx, ctxKey{}, exec)
}

func GetContext(ctx context.Context) Context {
	if exec, ok := getContext(ctx); ok {
		return exec
	}
	return newRootContext(KindAnonymous, SourceInternal)
}

func getContext(ctx context.Context) (Context, bool) {
	exec, ok := ctx.Value(ctxKey{}).(Context)
	return exec, ok
}

func newRootContext(kind ActorKind, source SourceKind) Context {
	return Context{
		ActorKind: kind,
		Provenance: Provenance{
			Source: source,
		},
	}
}

func NewRootContext(ctx context.Context, kind ActorKind, source SourceKind) context.Context {
	c := newInternalContext(ctx, kind)
	c.Provenance.Source = source
	return SetContext(ctx, c)
}

func newInternalContext(ctx context.Context, kind ActorKind) Context {
	c := Context{
		ActorKind: kind,
		Provenance: Provenance{
			ID:     uuid.New().String(),
			Source: SourceInternal,
		},
	}
	if parent, ok := getContext(ctx); ok {
		c.Provenance.Source = parent.Provenance.Source
		c.Provenance.ParentID = new(parent.Provenance.ID)
	}
	return c
}

func NewSystemContext(ctx context.Context) context.Context {
	c := newInternalContext(ctx, KindSystem)
	return SetContext(ctx, c)
}

func NewTenantContext(ctx context.Context, tenantID int) context.Context {
	c := GetContext(ctx)
	c.ActorKind = KindTenant
	c.Auth = Auth{
		TenantID: &tenantID,
	}
	return SetContext(ctx, c)
}

func NewUserContext(ctx context.Context, sess *ent.UserAuthSession) context.Context {
	c := GetContext(ctx)
	c.ActorKind = KindUser
	c.Auth = Auth{
		TenantID:  &sess.TenantID,
		UserID:    &sess.UserID,
		Role:      user.Role(sess.Role),
		Scopes:    roleScopes[user.Role(sess.Role)],
		ExpiresAt: &sess.ExpiresAt,
	}
	return SetContext(ctx, c)
}

func NewAiAgentContext(ctx context.Context, sess *ent.AgentSession) context.Context {
	c := GetContext(ctx)
	c.ActorKind = KindAiAgent
	c.Auth = Auth{
		TenantID:       &sess.TenantID,
		AgentSessionID: &sess.ID,
		Scopes:         sess.Scopes, // TODO: scopes for session?
	}
	return SetContext(ctx, c)
}

func (c Context) validate() error {
	switch c.ActorKind {
	case KindAnonymous:
		if c.Auth.UserID != nil {
			return fmt.Errorf("anonymous actor cannot carry user id")
		}
	case KindTenant:
		if c.Auth.TenantID == nil {
			return fmt.Errorf("tenant actor missing tenant id")
		}
		if c.Auth.UserID != nil || c.Auth.AgentSessionID != nil || c.Auth.ImpersonatingUserID != nil || c.Auth.ExpiresAt != nil || c.Auth.Role != "" || len(c.Auth.Scopes) > 0 {
			return fmt.Errorf("tenant actor cannot carry user or agent auth")
		}
	case KindUser:
		if c.Auth.TenantID == nil {
			return fmt.Errorf("user actor missing tenant id")
		}
		if c.Auth.UserID == nil {
			return fmt.Errorf("user actor missing user id")
		}
	case KindAiAgent:
		if c.Auth.TenantID == nil {
			return fmt.Errorf("agent actor missing tenant id")
		}
		if c.Auth.AgentSessionID == nil {
			return fmt.Errorf("agent actor missing session id")
		}
	case KindSystem:
	default:
		return fmt.Errorf("invalid actor kind: %q", c.ActorKind)
	}
	return nil
}

type encodedContext struct {
	Version int     `json:"v"`
	Context Context `json:"ctx"`
}

const encodingVersion = 1

// MetadataKey is the metadata key under which jobs and messages carry their encoded execution context.
const MetadataKey = "ec"

// TenantMetadataFilter is a JSON fragment that a metadata object contains, by jsonb containment (@>), when it
// carries an encoded context naming the tenant under MetadataKey as a JSON object.
func TenantMetadataFilter(tenantID int) string {
	return fmt.Sprintf(`{%q:{"ctx":{"auth":{"tenant_id":%d}}}}`, MetadataKey, tenantID)
}

func (c Context) Encode() ([]byte, error) {
	return json.Marshal(encodedContext{
		Version: encodingVersion,
		Context: c,
	})
}

func DecodeContext(encoded []byte) (Context, error) {
	var payload encodedContext
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return Context{}, fmt.Errorf("unmarshal execution context: %w", err)
	}
	if payload.Version != encodingVersion {
		return Context{}, fmt.Errorf("unsupported execution context version: %d", payload.Version)
	}
	if err := payload.Context.validate(); err != nil {
		return Context{}, err
	}
	return payload.Context, nil
}
