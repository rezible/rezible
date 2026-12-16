package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

type Integration struct {
	ent.Schema
}

func (Integration) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (Integration) Fields() []ent.Field {
	return []ent.Field{
		field.String("provider").NotEmpty(),
		field.String("name").NotEmpty(),
		field.String("display_name"),
		field.String("provider_installation_ref").NotEmpty(),
		// Replaced each time the installation is set up again. Work queued under an earlier value is refused.
		field.UUID("authorization_id", uuid.UUID{}).
			Default(uuid.New),
		// The provider target, set only for integrations whose target belongs to at most one tenant.
		field.String("exclusive_target_ref").
			Optional().
			Nillable(),
		field.Bytes("installation_config").
			GoType(json.RawMessage{}).
			ValueScanner(schematypes.EncryptedBytes[json.RawMessage]{}).
			Sensitive(),
		field.JSON("user_settings", json.RawMessage{}).
			Optional().
			SchemaType(schemaTypeJsonB),
		// SHA-256 of the installation's webhook URL token. Only handlers that read it give it meaning.
		field.Bytes("webhook_token_hash").
			Optional().
			Nillable().
			Sensitive(),
		// The environment of the integration's events when they report none.
		field.UUID("default_environment_id", uuid.UUID{}).
			Optional().
			Nillable(),
	}
}

func (Integration) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("activity", IntegrationActivity.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("default_environment", Environment.Type).
			Field("default_environment_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
	}
}

func (Integration) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "provider", "name", "provider_installation_ref").Unique(),
		index.Fields("tenant_id", "provider", "name"),
		// Unique across tenants.
		index.Fields("provider", "name", "exclusive_target_ref").
			Unique().
			StorageKey("integrations_exclusive_target_key"),
		index.Fields("tenant_id", "webhook_token_hash").
			Unique().
			StorageKey("integrations_webhook_token_hash_key"),
		// A webhook delivery finds its integration by token alone.
		index.Fields("webhook_token_hash"),
		index.Fields("default_environment_id"),
	}
}

type IntegrationUserInstallState struct {
	ent.Schema
}

func (IntegrationUserInstallState) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (IntegrationUserInstallState) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("user_id", uuid.New()),
		field.String("integration_name"),
		field.Time("expires_at"),
		field.String("oauth_state").NotEmpty(),
		// Set when the OAuth callback uses the state. A claimed state cannot be used for another callback.
		field.Time("claimed_at").
			Optional().
			Nillable(),
		// JSON-encoded map of target display names to installation configs.
		field.Bytes("installation_target_configs").
			Optional().
			ValueScanner(schematypes.EncryptedBytes[[]byte]{}).
			Sensitive(),
	}
}

func (IntegrationUserInstallState) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "user_id", "integration_name").Unique(),
	}
}

func (IntegrationUserInstallState) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required(),
	}
}

// IntegrationActivity records when an installation last sent Rezible data. It is kept apart from the
// integration so that frequent writes leave the installation's own row alone.
type IntegrationActivity struct {
	ent.Schema
}

func (IntegrationActivity) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (IntegrationActivity) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("integration_id", uuid.UUID{}),
		// Written at most once a minute.
		field.Time("last_event_received_at").
			Optional().
			Nillable(),
		// Set only by a sync that finished without errors.
		field.Time("last_synced_at").
			Optional().
			Nillable(),
		// Includes events whose values are no longer among the installation's bounded unresolved environment
		// values.
		field.Int("unresolved_environment_events").
			Default(0).
			NonNegative(),
	}
}

func (IntegrationActivity) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("integration", Integration.Type).
			Ref("activity").
			Field("integration_id").
			Unique().
			Required(),
	}
}
