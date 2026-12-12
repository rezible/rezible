package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

type UserAuthSession struct {
	ent.Schema
}

func (UserAuthSession) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (UserAuthSession) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("user_id", uuid.New()),
		field.UUID("organization_id", uuid.New()),
		field.Time("expires_at"),
		// Copied from the user when the session is created.
		field.Enum("role").
			Values("admin", "member").
			Default("member"),
		// Refreshes the session with the identity provider.
		field.Bytes("provider_refresh_token").
			Optional().
			ValueScanner(schematypes.EncryptedBytes[[]byte]{}).
			Sensitive(),
	}
}

func (UserAuthSession) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required(),
		edge.To("organization", Organization.Type).
			Field("organization_id").
			Unique().
			Required(),
	}
}

// AgentAccessToken lets a coding agent call Rezible's MCP tools as one tenant member.
// It authenticates as its user until it expires or is revoked, and stops working as soon as the user is removed.
type AgentAccessToken struct {
	ent.Schema
}

func (AgentAccessToken) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (AgentAccessToken) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		field.String("name").NotEmpty(),
		field.String("token_hash").
			NotEmpty().
			Immutable().
			Sensitive().
			Comment("SHA-256 of the secret, hex encoded; the secret itself is shown once and never stored"),
		field.Time("expires_at").Immutable(),
		field.Time("revoked_at").
			Optional().
			Nillable(),
		field.Time("last_used_at").
			Optional().
			Nillable(),
	}
}

func (AgentAccessToken) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (AgentAccessToken) Indexes() []ent.Index {
	return []ent.Index{
		// Tokens are looked up by their secret before the tenant is known.
		index.Fields("token_hash").Unique(),
		index.Fields("tenant_id", "user_id"),
	}
}
