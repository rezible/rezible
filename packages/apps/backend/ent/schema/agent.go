package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/firebase/genkit/go/ai"
	aix "github.com/firebase/genkit/go/ai/exp"
	"github.com/google/uuid"
)

type AgentSession struct {
	ent.Schema
}

func (AgentSession) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (AgentSession) Fields() []ent.Field {
	return []ent.Field{
		field.String("agent_name").NotEmpty(),
		field.Strings("scopes").Default([]string{}),
		// The session's first prompt. It is removed with the transcript.
		field.Bytes("input").Optional(),
		field.JSON("metadata", map[string]any{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
		// Set when retention removes the session's messages, artifacts, first prompt and the items its provider
		// reads cited. A pruned session cannot run another turn.
		field.Time("transcript_pruned_at").
			Optional().
			Nillable(),
		// Set when the session is deleted. Its active turns are aborted and its transcript removed with it, and
		// no turn, attempt or job writes to it again. Its turns and provider reads stay, and the items its reads
		// cited keep their own retention.
		field.Time("deleted_at").
			Optional().
			Nillable(),
	}
}

func (AgentSession) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("turns", AgentTurn.Type),
		edge.To("messages", AgentMessage.Type),
		edge.To("artifacts", AgentArtifact.Type),
		edge.To("bindings", AgentSessionBinding.Type),
		edge.To("investigation", Investigation.Type).Unique(),
	}
}

func (AgentSession) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_name", "created_at"),
	}
}

type AgentSessionBinding struct {
	ent.Schema
}

func (AgentSessionBinding) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
		ProviderResourceReferenceMixin{},
	}
}

func (AgentSessionBinding) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("agent_session_id", uuid.UUID{}).Immutable(),
		field.UUID("integration_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// The turn a provider resource started. A binding without one binds the session.
		field.UUID("agent_turn_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Time("closed_at").
			Optional().
			Nillable(),
		field.JSON("metadata", map[string]any{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
	}
}

func (AgentSessionBinding) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("agent_session", AgentSession.Type).
			Ref("bindings").
			Field("agent_session_id").
			Unique().
			Required().
			Immutable(),
		edge.To("integration", Integration.Type).
			Field("integration_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.From("agent_turn", AgentTurn.Type).
			Ref("bindings").
			Field("agent_turn_id").
			Unique(),
	}
}

func (AgentSessionBinding) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_session_id"),
		index.Fields("tenant_id", "provider", "provider_namespace", "provider_resource_ref").Unique(),
	}
}

type AgentTurn struct {
	ent.Schema
}

func (AgentTurn) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (AgentTurn) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("agent_session_id", uuid.UUID{}).Immutable(),
		field.Int("sequence").
			Positive().
			Immutable(),
		field.Int64("river_job_id"),
		field.JSON("input_tool_resume", &aix.ToolResume{}).
			Optional().
			SchemaType(schemaTypeJsonB),
		// The session's first turn is created with the session and has neither an input message nor a tool resume
		// until it is first claimed, when the input it takes from the session is saved as its input message.
		field.UUID("input_message_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Enum("status").
			Values("queued", "running", "completed", "failed", "aborted"),
		// The claim of the attempt advancing the turn, replaced each time a worker claims it. Every write an
		// attempt makes requires the turn to be running under its claim, so a turn aborted, replaced or deleted
		// takes no further writes from the attempt.
		field.UUID("attempt_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// When the running attempt last renewed its claim. A claim left unrenewed past its lease belongs to a
		// worker that stopped, and the turn's next delivery replaces it.
		field.Time("attempt_renewed_at").
			Optional().
			Nillable(),
		field.Time("started_at").
			Optional().
			Nillable(),
		field.Time("finished_at").
			Optional().
			Nillable(),
		field.String("finish_reason").Default(""),
		field.String("error").
			Optional().
			Nillable(),
		// What the turn cost: the model of its latest attempt that called one, and tokens summed across attempts.
		field.String("model").Default(""),
		field.Int("input_tokens").
			Default(0).
			NonNegative(),
		field.Int("cached_input_tokens").
			Default(0).
			NonNegative(),
		field.Int("output_tokens").
			Default(0).
			NonNegative(),
		field.Int("model_calls").
			Default(0).
			NonNegative(),
		field.Int("peak_input_tokens").
			Default(0).
			NonNegative(),
		// Sorted names of the tools offered in any attempt of the turn. Retried attempts keep earlier attempts'
		// messages, so they keep their tools too.
		field.Strings("offered_tools").Optional(),
	}
}

func (AgentTurn) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("agent_session", AgentSession.Type).
			Ref("turns").
			Field("agent_session_id").
			Unique().
			Required().
			Immutable(),
		edge.To("input_message", AgentMessage.Type).
			Field("input_message_id").
			Unique(),
		edge.To("messages", AgentMessage.Type),
		edge.To("artifacts", AgentArtifact.Type),
		edge.To("provider_reads", ProviderRead.Type).
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("bindings", AgentSessionBinding.Type),
	}
}

func (AgentTurn) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_session_id", "sequence").Unique(),
		index.Fields("tenant_id", "agent_session_id").
			Unique().
			StorageKey("agent_turn_one_active_per_session").
			// status IN ('queued', 'running'), written as Atlas inspects it so that the schema diffs clean.
			Annotations(entsql.IndexWhere("((status)::text = ANY (ARRAY[('queued'::character varying)::text, ('running'::character varying)::text]))")),
		index.Fields("tenant_id", "input_message_id").
			Unique().
			StorageKey("agent_turn_input_message_unique").
			Annotations(entsql.IndexWhere("input_message_id IS NOT NULL")),
		index.Fields("tenant_id", "agent_session_id", "created_at"),
	}
}

type AgentMessage struct {
	ent.Schema
}

func (AgentMessage) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (AgentMessage) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("agent_session_id", uuid.UUID{}).Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).Immutable(),
		field.Int("sequence").
			Positive().
			Immutable(),
		field.Enum("role").Values("user", "model", "tool", "system"),
		field.JSON("content", []*ai.Part{}).
			SchemaType(schemaTypeJsonB),
		field.JSON("metadata", map[string]any{}).
			Default(map[string]any{}).
			SchemaType(schemaTypeJsonB),
		field.Bool("visible").Default(true),
	}
}

func (AgentMessage) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("agent_session", AgentSession.Type).
			Ref("messages").
			Field("agent_session_id").
			Unique().
			Required().
			Immutable(),
		edge.From("agent_turn", AgentTurn.Type).
			Ref("messages").
			Field("agent_turn_id").
			Unique().
			Required().
			Immutable(),
	}
}

func (AgentMessage) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_session_id", "sequence").Unique(),
		index.Fields("tenant_id", "agent_session_id", "created_at"),
		index.Fields("tenant_id", "agent_turn_id", "sequence"),
	}
}

type AgentArtifact struct {
	ent.Schema
}

func (AgentArtifact) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (AgentArtifact) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("agent_session_id", uuid.UUID{}).Immutable(),
		field.UUID("last_agent_turn_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.String("name").NotEmpty(),
		field.JSON("parts", []*ai.Part{}).
			SchemaType(schemaTypeJsonB),
		field.JSON("metadata", map[string]any{}).
			Default(map[string]any{}).
			SchemaType(schemaTypeJsonB),
	}
}

func (AgentArtifact) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("agent_session", AgentSession.Type).
			Ref("artifacts").
			Field("agent_session_id").
			Unique().
			Required().
			Immutable(),
		edge.From("agent_turn", AgentTurn.Type).
			Ref("artifacts").
			Field("last_agent_turn_id").
			Unique(),
	}
}

func (AgentArtifact) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_session_id", "name").Unique(),
		index.Fields("tenant_id", "agent_session_id", "created_at"),
		index.Fields("tenant_id", "last_agent_turn_id"),
	}
}
