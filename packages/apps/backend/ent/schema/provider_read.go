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
// made belongs to its session and turn, and a turn's provider reads are its read budget, counted across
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
		field.String("tool_name").NotEmpty().Immutable(),
		// SubjectEntityID is the entity the read is about, such as a service or an alert; nil when the read is
		// about no known entity.
		field.UUID("subject_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// IntegrationID is the installation that ran the read; nil once it is deleted.
		field.UUID("integration_id", uuid.UUID{}).Optional().Nillable(),
		// Input is the tool's input as the agent sent it.
		field.JSON("input", json.RawMessage{}).
			SchemaType(schemaTypeJsonB).
			Immutable(),
		field.Enum("status").
			Values("running", "succeeded", "failed").
			Default("running"),
		// Read describes the read that ran: the native query, the range and step, limits and the Explore URL.
		field.JSON("read", json.RawMessage{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
		// Highlight is up to three of the read's items the investigation cited, newest citation first.
		field.JSON("highlight", []schematypes.ProviderReadItem{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
		// HighlightPrunedAt is when retention removed the highlight with the session's transcript.
		field.Time("highlight_pruned_at").
			Optional().
			Nillable(),
		field.String("error").Optional().Nillable(),
		field.Time("finished_at").Optional().Nillable(),
	}
}

func (ProviderRead) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"provider_read_session_has_turn": "(agent_session_id IS NULL) = (agent_turn_id IS NULL)",
		}},
	}
}

func (ProviderRead) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("agent_session", AgentSession.Type).
			Unique().
			Immutable().
			Field("agent_session_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.From("agent_turn", AgentTurn.Type).
			Ref("provider_reads").
			Unique().
			Immutable().
			Field("agent_turn_id"),
		edge.To("subject_entity", KnowledgeEntity.Type).
			Unique().
			Field("subject_entity_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("integration", Integration.Type).
			Unique().
			Field("integration_id").
			Annotations(entsql.OnDelete(entsql.SetNull)),
	}
}

func (ProviderRead) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("agent_turn_id"),
	}
}
