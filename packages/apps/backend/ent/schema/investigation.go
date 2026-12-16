package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

type Investigation struct {
	ent.Schema
}

func (Investigation) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (Investigation) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("agent_session_id", uuid.UUID{}).Immutable(),
		field.UUID("system_analysis_id", uuid.UUID{}).Immutable(),
		// Set only when Rezible starts the investigation on its own, which the automatic limit counts. A person's
		// start and an incident link leave it unset.
		field.Time("started_automatically_at").
			Optional().
			Nillable().
			Immutable(),
	}
}

func (Investigation) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_session_id").Unique(),
		index.Fields("tenant_id", "system_analysis_id").Unique(),
	}
}

func (Investigation) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("agent_session", AgentSession.Type).
			Ref("investigation").
			Field("agent_session_id").
			Unique().
			Required().
			Immutable(),
		edge.From("system_analysis", SystemAnalysis.Type).
			Ref("investigation").
			Field("system_analysis_id").
			Unique().
			Required().
			Immutable(),
		edge.From("situations", Situation.Type).Ref("investigation"),
		edge.To("user_inputs", InvestigationUserInput.Type),
		edge.To("evidence_revisions", InvestigationEvidenceRevision.Type),
		edge.To("hypotheses", InvestigationHypothesis.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("findings", InvestigationFinding.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("reports", InvestigationReport.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("publication_intents", InvestigationPublicationIntent.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

type InvestigationUserInput struct {
	ent.Schema
}

func (InvestigationUserInput) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
	}
}

func (InvestigationUserInput) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("investigation_id", uuid.UUID{}).Immutable(),
		field.UUID("user_id", uuid.UUID{}).Immutable(),
		field.Text("text").
			NotEmpty().
			Immutable(),
		field.String("key").
			NotEmpty().
			Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).
			Optional().
			Nillable(),
	}
}

func (InvestigationUserInput) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("investigation", Investigation.Type).
			Ref("user_inputs").
			Field("investigation_id").
			Unique().
			Required().
			Immutable(),
		// No action keeps the input attributed to its author; users are deactivated, not deleted.
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("agent_turn", AgentTurn.Type).
			Field("agent_turn_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.Restrict)),
		edge.From("findings", InvestigationFinding.Type).Ref("user_input"),
	}
}

func (InvestigationUserInput) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "investigation_id", "key").Unique(),
		index.Fields("tenant_id", "investigation_id", "agent_turn_id").Unique(),
		index.Fields("investigation_id", "created_at", "id"),
	}
}

type InvestigationEvidenceRevision struct {
	ent.Schema
}

func (InvestigationEvidenceRevision) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
	}
}

func (InvestigationEvidenceRevision) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("investigation_id", uuid.UUID{}).Immutable(),
		field.Text("explanation").
			NotEmpty().
			Immutable(),
		field.String("key").
			NotEmpty().
			Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).
			Optional().
			Nillable(),
	}
}

func (InvestigationEvidenceRevision) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "investigation_id", "key").Unique(),
		index.Fields("investigation_id", "agent_turn_id"),
		index.Fields("investigation_id", "created_at", "id"),
	}
}

func (InvestigationEvidenceRevision) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("investigation", Investigation.Type).
			Ref("evidence_revisions").
			Field("investigation_id").
			Unique().
			Required().
			Immutable(),
		edge.To("agent_turn", AgentTurn.Type).
			Field("agent_turn_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.Restrict)),
	}
}

type InvestigationOutputReference struct {
	ent.Schema
}

func (InvestigationOutputReference) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (InvestigationOutputReference) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Checks: map[string]string{
		"investigation_output_reference_exactly_one_owner":  "num_nonnulls(report_id, finding_version_id, hypothesis_version_id) = 1",
		"investigation_output_reference_exactly_one_target": "num_nonnulls(knowledge_evidence_id, provider_read_id, operational_learning_id) = 1",
	}}}
}

func (InvestigationOutputReference) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("report_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("finding_version_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("hypothesis_version_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("knowledge_evidence_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("provider_read_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("operational_learning_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
	}
}

func (InvestigationOutputReference) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "report_id"),
		index.Fields("tenant_id", "finding_version_id"),
		index.Fields("tenant_id", "hypothesis_version_id"),
	}
}

func (InvestigationOutputReference) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("report", InvestigationReport.Type).
			Field("report_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("finding_version", InvestigationFindingVersion.Type).
			Field("finding_version_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("hypothesis_version", InvestigationHypothesisVersion.Type).
			Field("hypothesis_version_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("knowledge_evidence", KnowledgeEvidence.Type).
			Field("knowledge_evidence_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("provider_read", ProviderRead.Type).
			Field("provider_read_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("operational_learning", OperationalLearning.Type).
			Field("operational_learning_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
	}
}

type InvestigationReport struct {
	ent.Schema
}

func (InvestigationReport) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
		FingerprintMixin{},
	}
}

func (InvestigationReport) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("investigation_id", uuid.UUID{}).Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).Immutable(),
		field.Text("text").
			NotEmpty().
			Immutable(),
		field.Text("summary").
			Default("").
			Immutable(),
		field.JSON("next_checks", []schematypes.InvestigationNextCheck{}).
			Optional().
			Immutable().
			Comment("Up to three things a responder can look at next, most useful first"),
	}
}

func (InvestigationReport) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_turn_id", "fingerprint").Unique(),
		index.Fields("tenant_id", "investigation_id", "agent_turn_id", "created_at", "id"),
	}
}

func (InvestigationReport) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("investigation", Investigation.Type).
			Ref("reports").
			Field("investigation_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("agent_turn", AgentTurn.Type).
			Field("agent_turn_id").
			Unique().
			Required().
			Immutable(),
		edge.From("output_references", InvestigationOutputReference.Type).Ref("report"),
	}
}

// InvestigationPublicationIntent is one publication an agent turn makes, recorded before it is applied. Its
// identity is the logical output it writes: the turn, the kind, the output's key (the report, a finding's or
// hypothesis's key, or the assigned question of an answer) and the version it supersedes. The ID of the version or
// report it creates is allocated with it, before the first write, so a replacement attempt publishing the same
// output reuses that ID. The effect commits together with committed_at, so a committed intent returns its receipt
// instead of publishing twice.
type InvestigationPublicationIntent struct {
	ent.Schema
}

func (InvestigationPublicationIntent) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (InvestigationPublicationIntent) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("investigation_id", uuid.UUID{}).Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).Immutable(),
		// The attempt that last prepared the intent. A pending intent of an attempt that ended is taken over by
		// the attempt publishing the same output next.
		field.UUID("attempt_id", uuid.UUID{}),
		field.Enum("kind").
			Values("report", "finding", "answer", "hypothesis").
			Immutable(),
		field.String("output_key").
			NotEmpty().
			Immutable(),
		// The newest version, or report, of the output when the intent was prepared; nil for the output's first.
		field.UUID("expected_version_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// The ID of the version, or report, the publication creates.
		field.UUID("output_id", uuid.UUID{}).Immutable(),
		// The fingerprint of the payload prepared; a committed intent rejects any other.
		field.String("fingerprint").NotEmpty(),
		field.Time("committed_at").
			Optional().
			Nillable(),
	}
}

func (InvestigationPublicationIntent) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_turn_id", "kind", "output_key", "expected_version_id").
			Unique().
			StorageKey("investigation_publication_intent_update_unique").
			Annotations(entsql.IndexWhere("expected_version_id IS NOT NULL")),
		index.Fields("tenant_id", "agent_turn_id", "kind", "output_key").
			Unique().
			StorageKey("investigation_publication_intent_first_unique").
			Annotations(entsql.IndexWhere("expected_version_id IS NULL")),
		index.Fields("tenant_id", "output_id").Unique(),
	}
}

func (InvestigationPublicationIntent) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("investigation", Investigation.Type).
			Ref("publication_intents").
			Field("investigation_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("agent_turn", AgentTurn.Type).
			Field("agent_turn_id").
			Unique().
			Required().
			Immutable(),
	}
}
