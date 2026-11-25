package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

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
		// LastEventReceivedAt is when the installation last handed in new events. It is written at most once a
		// minute.
		field.Time("last_event_received_at").
			Optional().
			Nillable(),
		// LastSyncedAt is when a sync of the installation's sources last finished without errors.
		field.Time("last_synced_at").
			Optional().
			Nillable(),
		// UnresolvedEnvironmentEvents counts the installation's events that resolved to no environment, including
		// those whose values are no longer among its bounded unresolved environment values.
		field.Int("unresolved_environment_events").
			Default(0).
			NonNegative(),
	}
}

func (IntegrationActivity) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("integration", Integration.Type).
			Ref("activity").
			Unique().
			Required().
			Field("integration_id"),
	}
}
