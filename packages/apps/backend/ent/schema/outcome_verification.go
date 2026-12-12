package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	entschema "entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// OutcomeVerification is whether production recovered after a situation, kept apart from the actions recorded
// during it. A measured verdict is taken from a watch finding's recovery, one per watch with a finding; a stated
// verdict is one a person states, one per situation. Rezible does not judge which action helped, and no model sets
// the verdict.
type OutcomeVerification struct {
	ent.Schema
}

func (OutcomeVerification) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (OutcomeVerification) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"outcome_verification_has_source": "watch_id IS NOT NULL OR situation_id IS NOT NULL",
		}},
	}
}

func (OutcomeVerification) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("watch_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The watch the verdict is measured from; nil for a verdict a person stated"),
		field.UUID("situation_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The situation the verdict is about: the unmerged situation observing the watch's finding"),
		field.String("observation_key").
			NotEmpty().
			Comment("Identifies the observations the verdict was computed from, so the same ones count once"),
		field.Enum("recovery_verdict").
			Values("recovered", "unchanged_or_worse", "unknown"),
		field.Text("summary").Optional(),
		field.Time("evaluated_at").
			Comment("When the verdict last changed; what newer extraction compares against"),
	}
}

func (OutcomeVerification) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("watch", Watch.Type).
			Field("watch_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("situation", Situation.Type).
			Field("situation_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (OutcomeVerification) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("watch_id").Unique(),
		// A situation has at most one stated verdict.
		index.Fields("situation_id").
			Unique().
			StorageKey("outcomeverification_stated_situation").
			Annotations(entsql.IndexWhere("watch_id IS NULL")),
	}
}
