package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

type InvestigationHypothesis struct {
	ent.Schema
}

func (InvestigationHypothesis) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (InvestigationHypothesis) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("investigation_id", uuid.UUID{}).Immutable(),
		field.String("key").
			NotEmpty().
			Immutable(),
	}
}

func (InvestigationHypothesis) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "investigation_id", "key").Unique(),
	}
}

func (InvestigationHypothesis) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("investigation", Investigation.Type).
			Ref("hypotheses").
			Field("investigation_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.From("versions", InvestigationHypothesisVersion.Type).Ref("hypothesis"),
	}
}

type InvestigationHypothesisVersion struct {
	ent.Schema
}

func (InvestigationHypothesisVersion) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
		FingerprintMixin{},
	}
}

func (InvestigationHypothesisVersion) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("hypothesis_id", uuid.UUID{}).Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).Immutable(),
		field.String("title").
			NotEmpty().
			Immutable(),
		field.Enum("status").
			Values("open", "supported", "disproven", "inconclusive").
			Immutable(),
		field.Text("justification").
			NotEmpty().
			Immutable(),
	}
}

func (InvestigationHypothesisVersion) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("hypothesis", InvestigationHypothesis.Type).
			Field("hypothesis_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("agent_turn", AgentTurn.Type).
			Field("agent_turn_id").
			Unique().
			Required().
			Immutable(),
		edge.From("output_references", InvestigationOutputReference.Type).Ref("hypothesis_version"),
	}
}

func (InvestigationHypothesisVersion) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_turn_id", "fingerprint").Unique(),
		index.Fields("tenant_id", "hypothesis_id", "agent_turn_id", "created_at", "id"),
	}
}

type InvestigationFinding struct {
	ent.Schema
}

func (InvestigationFinding) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (InvestigationFinding) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("investigation_id", uuid.UUID{}).Immutable(),
		field.String("key").
			NotEmpty().
			Immutable(),
		field.UUID("user_input_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
	}
}

func (InvestigationFinding) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "investigation_id", "key").Unique(),
		index.Fields("tenant_id", "user_input_id").Unique(),
	}
}

func (InvestigationFinding) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("investigation", Investigation.Type).
			Ref("findings").
			Field("investigation_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("user_input", InvestigationUserInput.Type).
			Field("user_input_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.From("versions", InvestigationFindingVersion.Type).Ref("finding"),
	}
}

type InvestigationFindingVersion struct {
	ent.Schema
}

func (InvestigationFindingVersion) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
		FingerprintMixin{},
	}
}

func (InvestigationFindingVersion) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("finding_id", uuid.UUID{}).Immutable(),
		field.UUID("agent_turn_id", uuid.UUID{}).Immutable(),
		field.String("title").
			NotEmpty().
			Immutable(),
		field.Text("body").
			NotEmpty().
			Immutable(),
	}
}

func (InvestigationFindingVersion) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("finding", InvestigationFinding.Type).
			Field("finding_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("agent_turn", AgentTurn.Type).
			Field("agent_turn_id").
			Unique().
			Required().
			Immutable(),
		edge.From("output_references", InvestigationOutputReference.Type).Ref("finding_version"),
		edge.From("outgoing_links", InvestigationFindingVersionLink.Type).Ref("source_version"),
		edge.From("incoming_links", InvestigationFindingVersionLink.Type).Ref("target_version"),
	}
}

func (InvestigationFindingVersion) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "agent_turn_id", "fingerprint").Unique(),
		index.Fields("tenant_id", "finding_id", "agent_turn_id", "created_at", "id"),
	}
}

type InvestigationFindingVersionLink struct {
	ent.Schema
}

func (InvestigationFindingVersionLink) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (InvestigationFindingVersionLink) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Checks: map[string]string{
		"investigation_finding_version_link_distinct_versions": "source_version_id <> target_version_id",
	}}}
}

func (InvestigationFindingVersionLink) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("source_version_id", uuid.UUID{}).Immutable(),
		field.Enum("relation").
			Values("supports", "contradicts", "invalidates").
			Immutable(),
		field.UUID("target_version_id", uuid.UUID{}).Immutable(),
	}
}

func (InvestigationFindingVersionLink) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("source_version", InvestigationFindingVersion.Type).
			Field("source_version_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("target_version", InvestigationFindingVersion.Type).
			Field("target_version_id").
			Unique().
			Required().
			Immutable(),
	}
}

func (InvestigationFindingVersionLink) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "source_version_id", "target_version_id", "relation").Unique(),
		index.Fields("tenant_id", "target_version_id"),
	}
}
