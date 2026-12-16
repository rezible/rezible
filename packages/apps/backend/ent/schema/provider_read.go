package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

// ProviderRead is one read of a connected provider's live data, with the native query that ran. A read an agent
// made belongs to its session, turn and attempt, and a turn's provider reads are its read budget, counted across
// attempts. A scheduled system read has no session or turn.
type ProviderRead struct {
	ent.Schema
}

func (ProviderRead) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (ProviderRead) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("agent_session_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// The attempt of the turn that made the read. Only that attempt may finish it, while it holds the turn's
		// claim.
		field.UUID("agent_turn_attempt_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.String("tool_name").
			NotEmpty().
			Immutable(),
		// The entity the read is about, such as a service or an alert.
		field.UUID("subject_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// Cleared when the installation is deleted.
		field.UUID("integration_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// The tool's input as the agent sent it.
		field.JSON("input", json.RawMessage{}).
			SchemaType(schemaTypeJsonB).
			Immutable(),
		// A read is interrupted when its attempt ended before it finished. Its outcome is unknown and it is never
		// repeated automatically.
		field.Enum("status").
			Values("running", "succeeded", "failed", "interrupted").
			Default("running"),
		// The native query, the range and step, limits and the Explore URL.
		field.JSON("read", json.RawMessage{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
		// Up to three of the read's items the investigation cited, newest citation first.
		field.JSON("highlight", []schematypes.ProviderReadItem{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
		// Set when retention removes the highlight with the session's transcript.
		field.Time("highlight_pruned_at").
			Optional().
			Nillable(),
		field.String("error").
			Optional().
			Nillable(),
		field.Time("finished_at").
			Optional().
			Nillable(),
	}
}

func (ProviderRead) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"provider_read_session_has_turn": "(agent_session_id IS NULL) = (agent_turn_id IS NULL)",
			"provider_read_turn_has_attempt": "(agent_turn_id IS NULL) = (agent_turn_attempt_id IS NULL)",
		}},
	}
}

func (ProviderRead) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("agent_session", AgentSession.Type).
			Field("agent_session_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.From("agent_turn", AgentTurn.Type).
			Ref("provider_reads").
			Field("agent_turn_id").
			Unique().
			Immutable(),
		edge.To("subject_entity", KnowledgeEntity.Type).
			Field("subject_entity_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("integration", Integration.Type).
			Field("integration_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
	}
}

func (ProviderRead) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("agent_turn_id"),
	}
}
