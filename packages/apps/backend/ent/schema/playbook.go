package schema

import (
	"entgo.io/ent/schema/edge"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

type Playbook struct {
	ent.Schema
}

func (Playbook) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (Playbook) Fields() []ent.Field {
	return []ent.Field{
		field.String("title"),
		field.Bytes("content"),
	}
}

func (Playbook) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("alert_definitions", AlertDefinition.Type),
	}
}
