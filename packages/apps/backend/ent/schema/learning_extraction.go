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
		field.UUID("source_id", uuid.UUID{}).Immutable(),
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
			Default(0).
			NonNegative().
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
		edge.From("contradictions", LearningContradiction.Type).Ref("extraction_run"),
	}
}

func (LearningExtractionRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "source_kind", "source_id").Unique(),
		index.Fields("agent_turn_id").Unique(),
	}
}
