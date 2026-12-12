package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

type IncidentField struct {
	ent.Schema
}

func (IncidentField) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (IncidentField) Fields() []ent.Field {
	return []ent.Field{
		field.String("name"),
	}
}

func (IncidentField) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("options", IncidentFieldOption.Type),
		edge.From("debrief_questions", IncidentDebriefQuestion.Type).Ref("incident_fields"),
	}
}

type IncidentFieldOption struct {
	ent.Schema
}

func (IncidentFieldOption) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (IncidentFieldOption) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("incident_field_id", uuid.UUID{}),
		field.Enum("type").Values("custom", "derived"),
		field.String("value"),
	}
}

func (IncidentFieldOption) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("incident_field", IncidentField.Type).
			Ref("options").
			Field("incident_field_id").
			Unique().
			Required(),
		edge.From("incidents", Incident.Type).Ref("field_selections"),
	}
}

type IncidentTag struct {
	ent.Schema
}

func (IncidentTag) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (IncidentTag) Fields() []ent.Field {
	return []ent.Field{
		field.String("key"),
		field.String("value"),
	}
}

func (IncidentTag) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("incidents", Incident.Type).Ref("tag_assignments"),
		edge.From("debrief_questions", IncidentDebriefQuestion.Type).Ref("incident_tags"),
	}
}

type IncidentType struct {
	ent.Schema
}

func (IncidentType) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (IncidentType) Fields() []ent.Field {
	return []ent.Field{
		field.String("name"),
	}
}

func (IncidentType) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("incidents", Incident.Type).Ref("type"),
		edge.From("debrief_questions", IncidentDebriefQuestion.Type).Ref("incident_types"),
	}
}

func (IncidentType) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "name").Unique(),
	}
}

type IncidentSeverity struct {
	ent.Schema
}

func (IncidentSeverity) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (IncidentSeverity) Fields() []ent.Field {
	return []ent.Field{
		field.String("name"),
		field.Int("rank"),
		field.String("color").Optional(),
		field.String("description").Optional(),
	}
}

func (IncidentSeverity) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("incidents", Incident.Type).Ref("severity"),
		edge.From("debrief_questions", IncidentDebriefQuestion.Type).Ref("incident_severities"),
	}
}

func (IncidentSeverity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "name").Unique(),
	}
}
