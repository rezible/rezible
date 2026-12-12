package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	entschema "entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/annotations"
)

type SystemAnalysis struct {
	ent.Schema
}

func (SystemAnalysis) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (SystemAnalysis) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("scope_entity_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Optional knowledge graph entity that bounds analysis context and default graph traversal."),
		field.UUID("subject_entity_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Optional primary knowledge graph entity this analysis is about."),
		field.Time("reference_time").
			Optional().
			Nillable().
			Comment("Optional evidence time used to render historical graph state; nil means current state."),
	}
}

func (SystemAnalysis) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("scope_entity", KnowledgeEntity.Type).
			Field("scope_entity_id").
			Unique(),
		edge.To("subject_entity", KnowledgeEntity.Type).
			Field("subject_entity_id").
			Unique(),
		edge.From("analysis_entities", SystemAnalysisEntity.Type).
			Ref("analysis"),
		edge.From("analysis_relationships", SystemAnalysisRelationship.Type).
			Ref("analysis"),
		edge.From("entries", SystemAnalysisEntry.Type).
			Ref("analysis"),
		edge.From("discussion_threads", DiscussionThread.Type).Ref("analysis"),
		edge.To("investigation", Investigation.Type).Unique(),
		edge.To("situation", Situation.Type).Unique(),
		edge.To("incident", Incident.Type).Unique(),
	}
}

func (SystemAnalysis) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "scope_entity_id"),
		index.Fields("tenant_id", "subject_entity_id"),
	}
}

type SystemAnalysisEntity struct {
	ent.Schema
}

func (SystemAnalysisEntity) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (SystemAnalysisEntity) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("analysis_id", uuid.UUID{}).
			Immutable(),
		field.UUID("knowledge_entity_id", uuid.UUID{}),
		field.Float("pos_x").
			Optional().
			Nillable(),
		field.Float("pos_y").
			Optional().
			Nillable(),
		field.Bool("hidden").
			Default(false),
		field.String("label_override").
			Optional().
			Nillable(),
		field.Text("description_override").
			Optional().
			Nillable(),
		field.JSON("properties", map[string]any{}).
			Optional().
			SchemaType(schemaTypeJsonB),
	}
}

func (SystemAnalysisEntity) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("analysis", SystemAnalysis.Type).
			Field("analysis_id").
			Unique().
			Required().
			Immutable(),
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Field("knowledge_entity_id").
			Unique().
			Required().
			Annotations(annotations.EntityMergeDeletesDuplicateRows()),
	}
}

func (SystemAnalysisEntity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "analysis_id", "knowledge_entity_id").Unique(),
		index.Fields("tenant_id", "knowledge_entity_id"),
	}
}

type SystemAnalysisRelationship struct {
	ent.Schema
}

func (SystemAnalysisRelationship) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (SystemAnalysisRelationship) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("analysis_id", uuid.UUID{}).
			Immutable(),
		field.UUID("knowledge_relationship_id", uuid.UUID{}),
		field.Bool("hidden").
			Default(false),
		field.String("label_override").
			Optional().
			Nillable(),
		field.Text("description_override").
			Optional().
			Nillable(),
		field.JSON("layout", map[string]any{}).
			Optional().
			SchemaType(schemaTypeJsonB),
		field.JSON("properties", map[string]any{}).
			Optional().
			SchemaType(schemaTypeJsonB),
	}
}

func (SystemAnalysisRelationship) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("analysis", SystemAnalysis.Type).
			Field("analysis_id").
			Unique().
			Required().
			Immutable(),
		edge.To("knowledge_relationship", KnowledgeRelationship.Type).
			Field("knowledge_relationship_id").
			Unique().
			Required().
			Annotations(annotations.EntityMergeDeletesDuplicateRows()),
	}
}

func (SystemAnalysisRelationship) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "analysis_id", "knowledge_relationship_id").Unique(),
		index.Fields("tenant_id", "knowledge_relationship_id"),
	}
}

type SystemAnalysisEntry struct {
	ent.Schema
}

func (SystemAnalysisEntry) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (SystemAnalysisEntry) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("analysis_id", uuid.UUID{}).
			Immutable(),
		field.UUID("author_id", uuid.UUID{}).
			Optional().
			Immutable().
			Nillable(),
		field.String("reference").
			Optional().
			Nillable().
			Immutable(),
		field.Enum("kind").
			Values("observation", "context", "decision", "action", "finding", "recommendation"),
		field.Time("occurred_at").
			Optional().
			Nillable().
			Comment("Domain time for observations/actions/events; nil for timeless findings or context."),
		field.Int("sequence").Default(0),
		field.String("title").NotEmpty(),
		field.Text("body").Optional(),
		field.Int("version").Default(1),
		field.JSON("properties", map[string]any{}).
			Optional().
			SchemaType(schemaTypeJsonB).
			Comment("Structured workflow-specific details that should not become core graph schema."),
		// The intervention details of an action entry: what was done, who recorded it, and whether it was meant to
		// remedy the situation. Set together, and only on actions with an occurrence time.
		field.Enum("action_kind").
			Values("rollback", "deploy", "config", "manual", "other").
			Optional().
			Nillable(),
		field.Enum("action_origin").
			Values("observed", "human").
			Optional().
			Nillable().
			Immutable().
			Comment("observed: a deployment captured during the situation; human: a responder recorded it"),
		field.Enum("remedial_intent").
			Values("none", "revert", "human_stated").
			Optional().
			Nillable().
			Comment("revert: its deployment reverts another; human_stated: a responder recorded it as a fix"),
		field.UUID("change_point_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The deployment an observed action is; one action entry per change point in a tenant"),
	}
}

func (SystemAnalysisEntry) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"system_analysis_entry_action_details": "(action_kind IS NULL AND action_origin IS NULL AND remedial_intent IS NULL AND change_point_id IS NULL) OR " +
				"(kind = 'action' AND action_kind IS NOT NULL AND action_origin IS NOT NULL AND remedial_intent IS NOT NULL AND occurred_at IS NOT NULL)",
			"system_analysis_entry_observed_action_change_point": "(action_origin IS DISTINCT FROM 'observed') OR change_point_id IS NOT NULL",
		}},
	}
}

func (SystemAnalysisEntry) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("analysis", SystemAnalysis.Type).
			Field("analysis_id").
			Unique().
			Required().
			Immutable(),
		edge.To("author", User.Type).
			Field("author_id").
			Unique().
			Immutable(),
		edge.From("subjects", SystemAnalysisEntrySubject.Type).
			Ref("entry"),
		edge.From("origin_tasks", Task.Type).
			Ref("origin_entry"),
		edge.From("reviews", Review.Type).
			Ref("analysis_entry"),
		edge.To("change_point", ChangePoint.Type).
			Field("change_point_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (SystemAnalysisEntry) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "analysis_id", "reference").Unique(),
		index.Fields("tenant_id", "change_point_id").Unique(),
		index.Fields("tenant_id", "analysis_id", "kind"),
		index.Fields("tenant_id", "analysis_id", "sequence"),
	}
}

type SystemAnalysisEntrySubject struct {
	ent.Schema
}

func (SystemAnalysisEntrySubject) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (SystemAnalysisEntrySubject) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("entry_id", uuid.UUID{}).Immutable(),
		field.UUID("knowledge_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("knowledge_relationship_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("knowledge_evidence_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.String("role").NotEmpty().
			Comment("How the graph subject participates in the analysis entry, e.g. primary, affected, contributing, evidence_for."),
	}
}

func (SystemAnalysisEntrySubject) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"system_analysis_entry_subject_exactly_one_reference": "num_nonnulls(knowledge_entity_id, knowledge_relationship_id, knowledge_evidence_id) = 1",
		}},
	}
}

func (SystemAnalysisEntrySubject) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("entry", SystemAnalysisEntry.Type).
			Field("entry_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Field("knowledge_entity_id").
			Unique().
			Annotations(annotations.EntityMergeDeletesDuplicateRows()),
		edge.To("knowledge_relationship", KnowledgeRelationship.Type).
			Field("knowledge_relationship_id").
			Unique().
			Annotations(annotations.EntityMergeDeletesDuplicateRows()),
		edge.To("knowledge_evidence", KnowledgeEvidence.Type).
			Field("knowledge_evidence_id").
			Unique().
			Immutable(),
	}
}

func (SystemAnalysisEntrySubject) Indexes() []ent.Index {
	return []ent.Index{
		// One per nullable target: a subject names an entity, relationship or evidence at most once per role.
		index.Fields("tenant_id", "entry_id", "knowledge_entity_id", "role").Unique(),
		index.Fields("tenant_id", "entry_id", "knowledge_relationship_id", "role").Unique(),
		index.Fields("tenant_id", "entry_id", "knowledge_evidence_id", "role").Unique(),
		index.Fields("tenant_id", "knowledge_entity_id"),
		index.Fields("tenant_id", "knowledge_relationship_id"),
		index.Fields("tenant_id", "knowledge_evidence_id"),
	}
}
