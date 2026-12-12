package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/annotations"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

// OperationalLearning is a durable operational note about entities, relationships or repository paths. Its body
// and scope never change: an edit supersedes it with a new row, so a citation stays pinned to the text it cited.
type OperationalLearning struct {
	ent.Schema
}

func (OperationalLearning) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (OperationalLearning) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("kind").
			Values("caveat", "failure_pattern", "verified_resolution", "expected_behavior", "procedure", "note").
			Immutable(),
		field.Enum("origin").
			Values("observed", "inferred", "human").
			Immutable().
			Comment("observed: a directly measured outcome; inferred: synthesized from situations, changes or discussions; human: written by a member."),
		field.Text("body").
			NotEmpty().
			Immutable(),
		field.UUID("environment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The environment the learning applies in; null when it applies in every environment."),
		field.Text("applicability_conditions").
			Optional().
			Nillable().
			Immutable(),
		field.UUID("playbook_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The playbook a procedure learning points to for maintained instructions."),
		field.UUID("author_user_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),

		field.Enum("status").
			Values("active", "superseded", "retired").
			Default("active"),
		field.UUID("superseded_by_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Time("retired_at").
			Optional().
			Nillable(),
		field.UUID("retired_by_user_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Text("retired_reason").
			Optional().
			Nillable(),

		field.Time("confirmed_at").
			Optional().
			Nillable(),
		field.UUID("confirmed_by_user_id", uuid.UUID{}).
			Optional().
			Nillable(),

		field.Time("disputed_at").
			Optional().
			Nillable().
			Comment("Set when contradicting evidence arrives; a member's confirmation clears it."),
		field.Time("last_verified_at").
			Comment("When evidence last supported the learning; its creation until new evidence arrives."),
		field.Int("corroboration_count").
			NonNegative().
			Default(0).
			Comment("How many independent observations support the learning: its evidence rows, one per observation key."),
	}
}

func (OperationalLearning) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Checks: map[string]string{
		"operational_learning_body_length":         "char_length(body) BETWEEN 1 AND 2000",
		"operational_learning_human_has_author":    "(origin = 'human') = (author_user_id IS NOT NULL)",
		"operational_learning_retired_at_set":      "(status = 'retired') = (retired_at IS NOT NULL)",
		"operational_learning_not_superseded_self": "superseded_by_id <> id",
	}}}
}

func (OperationalLearning) Edges() []ent.Edge {
	return []ent.Edge{
		// Deleting an environment must not widen a learning to every environment.
		edge.To("environment", Environment.Type).
			Unique().
			Immutable().
			Field("environment_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("playbook", Playbook.Type).
			Unique().
			Immutable().
			Field("playbook_id"),
		edge.To("author", User.Type).
			Unique().
			Immutable().
			Field("author_user_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		// Unique without an inverse, so the column is unique: a learning replaces at most one other.
		edge.To("superseded_by", OperationalLearning.Type).
			Unique().
			Field("superseded_by_id"),
		edge.To("retired_by", User.Type).
			Unique().
			Field("retired_by_user_id").
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.To("confirmed_by", User.Type).
			Unique().
			Field("confirmed_by_user_id").
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.From("subjects", OperationalLearningSubject.Type).
			Ref("learning"),
		edge.From("evidence", OperationalLearningEvidence.Type).
			Ref("learning"),
		edge.From("contradictions", LearningContradiction.Type).
			Ref("learning"),
		edge.From("review_items", ReviewItem.Type).
			Ref("learning"),
	}
}

func (OperationalLearning) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "status", "last_verified_at"),
	}
}

// OperationalLearningSubject is a knowledge entity or relationship a learning is about.
type OperationalLearningSubject struct {
	ent.Schema
}

func (OperationalLearningSubject) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (OperationalLearningSubject) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("learning_id", uuid.UUID{}).Immutable(),
		field.UUID("knowledge_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("knowledge_relationship_id", uuid.UUID{}).
			Optional().
			Nillable(),
	}
}

func (OperationalLearningSubject) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Checks: map[string]string{
		"operational_learning_subject_exactly_one_subject": "num_nonnulls(knowledge_entity_id, knowledge_relationship_id) = 1",
	}}}
}

func (OperationalLearningSubject) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("learning", OperationalLearning.Type).
			Required().
			Unique().
			Immutable().
			Field("learning_id").
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Unique().
			Field("knowledge_entity_id").
			Annotations(annotations.EntityMergeDeletesDuplicateRows(), entsql.OnDelete(entsql.NoAction)),
		edge.To("knowledge_relationship", KnowledgeRelationship.Type).
			Unique().
			Field("knowledge_relationship_id").
			Annotations(annotations.EntityMergeDeletesDuplicateRows(), entsql.OnDelete(entsql.NoAction)),
	}
}

func (OperationalLearningSubject) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "learning_id", "knowledge_entity_id").Unique(),
		index.Fields("tenant_id", "learning_id", "knowledge_relationship_id").Unique(),
		index.Fields("tenant_id", "knowledge_entity_id"),
		index.Fields("tenant_id", "knowledge_relationship_id"),
	}
}

// OperationalLearningEvidence is one observation supporting a learning, by a typed reference to what observed it.
// Its observation key identifies the underlying observation, so replaying one never counts it twice.
type OperationalLearningEvidence struct {
	ent.Schema
}

func (OperationalLearningEvidence) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
	}
}

func (OperationalLearningEvidence) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("learning_id", uuid.UUID{}).Immutable(),
		field.String("observation_key").
			NotEmpty().
			Immutable(),
		field.UUID("provider_read_id", uuid.UUID{}).Optional().Nillable().Immutable(),
		field.UUID("knowledge_evidence_id", uuid.UUID{}).Optional().Nillable().Immutable(),
		field.UUID("situation_id", uuid.UUID{}).Optional().Nillable().Immutable(),
		field.UUID("incident_id", uuid.UUID{}).Optional().Nillable().Immutable(),
		field.UUID("change_point_id", uuid.UUID{}).Optional().Nillable().Immutable(),
		field.UUID("watch_id", uuid.UUID{}).Optional().Nillable().Immutable(),
		field.UUID("normalized_event_id", uuid.UUID{}).Optional().Nillable().Immutable(),
		field.JSON("cited_provider_read_ids", []uuid.UUID{}).
			SchemaType(schemaTypeJsonB).
			Default([]uuid.UUID{}).
			Immutable().
			Comment("The provider reads an extraction cited for the observation, beside the record it references"),
		field.JSON("cited_change_point_ids", []uuid.UUID{}).
			SchemaType(schemaTypeJsonB).
			Default([]uuid.UUID{}).
			Immutable().
			Comment("The changes an extraction cited for the observation, beside the record it references"),
	}
}

func (OperationalLearningEvidence) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Checks: map[string]string{
		"operational_learning_evidence_exactly_one_reference": "num_nonnulls(provider_read_id, knowledge_evidence_id, situation_id, incident_id, change_point_id, watch_id, normalized_event_id) = 1",
	}}}
}

// The references use ON DELETE NO ACTION: deleting a record a learning cites is refused rather than leaving
// evidence that cites nothing, which the one-reference check forbids. NO ACTION is checked at the end of the
// statement, so a cascade from a shared parent such as the tenant still succeeds.
func (OperationalLearningEvidence) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("learning", OperationalLearning.Type).
			Required().
			Unique().
			Immutable().
			Field("learning_id").
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("provider_read", ProviderRead.Type).
			Unique().
			Immutable().
			Field("provider_read_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("knowledge_evidence", KnowledgeEvidence.Type).
			Unique().
			Immutable().
			Field("knowledge_evidence_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("situation", Situation.Type).
			Unique().
			Immutable().
			Field("situation_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("incident", Incident.Type).
			Unique().
			Immutable().
			Field("incident_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("change_point", ChangePoint.Type).
			Unique().
			Immutable().
			Field("change_point_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("watch", Watch.Type).
			Unique().
			Immutable().
			Field("watch_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("normalized_event", NormalizedEvent.Type).
			Unique().
			Immutable().
			Field("normalized_event_id").
			Annotations(entsql.OnDelete(entsql.NoAction)),
	}
}

func (OperationalLearningEvidence) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "learning_id", "observation_key").Unique(),
	}
}

// LearningExtractionRun is the extraction of operational learnings from one source's outcome evidence, one row per
// source. The watermark and the source's observation key are the evidence version the run is prompted with. New
// evidence resets the row to the new version unless a turn is running; the same evidence starts one extraction
// however often it is announced. A run whose source moved past its version while its turn ran applies no
// decisions and is reset to the current version.
type LearningExtractionRun struct {
	ent.Schema
}

func (LearningExtractionRun) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (LearningExtractionRun) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("source_kind").
			Values("outcome_verification", "situation").
			Immutable(),
		field.UUID("source_id", uuid.UUID{}).
			Immutable(),
		field.Time("evidence_watermark").
			Comment("When the source's evidence last changed: a verification's evaluated_at, a situation's closed_at"),
		field.String("observation_key").
			NotEmpty().
			Comment("The source's observation key at the watermark; a changed key is new evidence even at the same watermark"),
		field.UUID("agent_turn_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The extractor's turn; a run deferred and started again names its newest"),
		field.Enum("status").
			Values("pending", "running", "deferred", "completed", "failed").
			Default("pending").
			Comment("deferred: the extractor's token budget was used, so the run starts again when it resets; failed: its last attempt ended without recording decisions, or the source has nothing left to learn from"),
		field.Int("attempts").
			NonNegative().
			Default(0).
			Comment("Turns started for the current evidence version. A turn's failure arrives as a turn update rather than a job error, so retries are counted here."),
		field.Text("error").
			Optional().
			Nillable(),
		field.Time("deferred_until").
			Optional().
			Nillable(),
		field.JSON("decisions_json", []schematypes.LearningExtractionDecision{}).
			SchemaType(schemaTypeJsonB).
			Default([]schematypes.LearningExtractionDecision{}).
			Comment("The decisions recorded, as validated, with what each changed"),
	}
}

func (LearningExtractionRun) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("agent_turn", AgentTurn.Type).
			Field("agent_turn_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.From("contradictions", LearningContradiction.Type).
			Ref("extraction_run"),
	}
}

func (LearningExtractionRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "source_kind", "source_id").
			Unique(),
		index.Fields("agent_turn_id").
			Unique(),
	}
}

// LearningContradiction is evidence an extraction found against a learning. It never changes the learning's body,
// status or confirmation; it disputes it. A learning's open contradictions are those recorded at or after its
// current disputed_at.
type LearningContradiction struct {
	ent.Schema
}

func (LearningContradiction) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
	}
}

func (LearningContradiction) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("operational_learning_id", uuid.UUID{}).
			Immutable(),
		field.UUID("extraction_run_id", uuid.UUID{}).
			Immutable(),
		field.JSON("observation_keys", []string{}).
			SchemaType(schemaTypeJsonB).
			Immutable().
			Comment("The underlying observations the contradiction cites; each contradicts a learning once"),
		field.Text("rationale").
			NotEmpty().
			Immutable(),
		field.Text("proposed_body").
			Optional().
			Nillable().
			Immutable(),
		field.JSON("evidence_refs", []uuid.UUID{}).
			SchemaType(schemaTypeJsonB).
			Default([]uuid.UUID{}).
			Immutable().
			Comment("The validated citations the contradiction rests on"),
	}
}

func (LearningContradiction) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("learning", OperationalLearning.Type).
			Field("operational_learning_id").
			Required().
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("extraction_run", LearningExtractionRun.Type).
			Field("extraction_run_id").
			Required().
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (LearningContradiction) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "operational_learning_id"),
	}
}

// ReviewItem is a learning conflict waiting for a member: a learning contradicted past the review thresholds, or
// flagged as wrong or stale by an engineer. It owns the queue state and the manual flag; contradiction evidence and
// proposed replacements stay on LearningContradiction. A learning has at most one pending item.
type ReviewItem struct {
	ent.Schema
}

func (ReviewItem) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (ReviewItem) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("operational_learning_id", uuid.UUID{}).
			Immutable(),
		field.Enum("status").
			Values("pending", "resolved", "dismissed").
			Default("pending"),
		field.UUID("flagged_by_user_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The engineer who flagged the learning as wrong or stale, when the item came from a flag."),
		field.Text("flag_rationale").
			Optional().
			Nillable(),
		field.Text("flag_proposed_body").
			Optional().
			Nillable().
			Comment("The text the flagging engineer proposed instead."),
		field.UUID("resolved_by_user_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The member whose confirm, supersede or retire resolved the item."),
		field.Time("resolved_at").
			Optional().
			Nillable(),
		field.Text("resolution_note").
			Optional().
			Nillable().
			Comment("Why the member resolved it as they did, when they said."),
	}
}

func (ReviewItem) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Checks: map[string]string{
		"review_item_flag_has_user": "(flag_rationale IS NULL AND flag_proposed_body IS NULL) OR flagged_by_user_id IS NOT NULL",
	}}}
}

func (ReviewItem) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("learning", OperationalLearning.Type).
			Field("operational_learning_id").
			Required().
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("flagged_by", User.Type).
			Field("flagged_by_user_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("resolved_by", User.Type).
			Field("resolved_by_user_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
	}
}

func (ReviewItem) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "operational_learning_id").
			Unique().
			Annotations(entsql.IndexWhere("((status)::text = 'pending'::text)")),
		index.Fields("tenant_id", "status", "created_at"),
	}
}
