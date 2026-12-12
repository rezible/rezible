package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// SituationNotice is the chat message announcing a situation in one installation's channel. It is posted
// once, then edited as the situation changes.
type SituationNotice struct {
	ent.Schema
}

func (SituationNotice) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (SituationNotice) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("situation_id", uuid.UUID{}).Immutable(),
		field.UUID("integration_id", uuid.UUID{}).
			Immutable().
			Comment("The installation that posts it"),
		field.String("channel_id").
			NotEmpty().
			Comment("The channel the message is posted to; until it is posted, the installation's current notice channel"),
		field.String("channel_name").
			Optional().
			Comment("The channel's name, as the provider last reported it"),
		field.String("message_ref").
			Optional().
			Comment("The provider's identifier of the posted message; empty until posted"),
		field.String("permalink").Optional(),
		field.String("shown_digest").
			Optional().
			Comment("The installation's digest of what the message shows, once the provider confirmed it; an edit that would show the same is skipped"),
		field.Enum("status").
			Values("sending", "posted", "failed", "skipped").
			Default("sending").
			Comment("sending while a delivery job is queued or running"),
		field.String("error").
			Optional().
			Comment("Why the last delivery failed, or why the notice was skipped"),
		field.Time("last_attempt_at").
			Optional().
			Nillable(),
	}
}

func (SituationNotice) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("situation", Situation.Type).
			Ref("notices").
			Field("situation_id").
			Unique().
			Required().
			Immutable(),
		edge.To("integration", Integration.Type).
			Field("integration_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (SituationNotice) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "situation_id", "integration_id").Unique(),
		index.Fields("integration_id", "channel_id", "created_at"),
	}
}
