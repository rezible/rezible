package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

type IncidentRole struct {
	ent.Schema
}

func (IncidentRole) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (IncidentRole) Fields() []ent.Field {
	return []ent.Field{
		field.String("name"),
		field.Int("max_assignees").
			Optional().
			Nillable(),
	}
}

func (IncidentRole) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("assignments", IncidentRoleAssignment.Type).Ref("role"),
		edge.From("debrief_questions", IncidentDebriefQuestion.Type).Ref("incident_roles"),
	}
}

type IncidentRoleAssignment struct {
	ent.Schema
}

func (IncidentRoleAssignment) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (IncidentRoleAssignment) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("incident_id", uuid.UUID{}),
		field.UUID("user_id", uuid.UUID{}),
		field.UUID("role_id", uuid.UUID{}),
	}
}

func (IncidentRoleAssignment) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "incident_id", "user_id", "role_id").Unique(),
	}
}

func (IncidentRoleAssignment) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("incident", Incident.Type).
			Field("incident_id").
			Unique().
			Required(),
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required(),
		edge.To("role", IncidentRole.Type).
			Field("role_id").
			Unique().
			Required(),
	}
}
