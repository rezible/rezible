package schema

import (
	"entgo.io/ent/schema/edge"
	"github.com/google/uuid"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

var (
	taskKinds  = []string{"cleanup", "detect", "mitigate", "prevent"}
	taskStates = []string{"open", "completed", "cancelled"}
)

type Task struct {
	ent.Schema
}

func (Task) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
		ArchiveMixin{},
	}
}

func (Task) Fields() []ent.Field {
	return []ent.Field{
		field.Int("version").Default(1),
		field.String("title"),
		field.Text("description").Default(""),
		field.Enum("kind").Values(taskKinds...),
		field.Enum("state").
			Values(taskStates...).
			Default("open"),
		field.Time("due_at").
			Optional().
			Nillable(),
		field.UUID("incident_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("origin_entry_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("assignee_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("creator_id", uuid.UUID{}).
			Optional().
			Nillable(),
	}
}

func (Task) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("tickets", Ticket.Type),
		edge.To("origin_entry", SystemAnalysisEntry.Type).
			Field("origin_entry_id").
			Unique(),
		edge.To("incident", Incident.Type).
			Field("incident_id").
			Unique(),
		edge.To("assignee", User.Type).
			Field("assignee_id").
			Unique(),
		edge.To("creator", User.Type).
			Field("creator_id").
			Unique(),
	}
}

type Ticket struct {
	ent.Schema
}

func (Ticket) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (Ticket) Fields() []ent.Field {
	return []ent.Field{
		field.String("title"),
		field.String("reference").
			Optional().
			Nillable(),
		field.String("url").
			Optional().
			Nillable(),
		field.String("provider").
			Optional().
			Nillable(),
		field.String("provider_namespace").
			Optional().
			Nillable(),
		field.String("provider_resource_ref").
			Optional().
			Nillable(),
	}
}

func (Ticket) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("tasks", Task.Type).Ref("tickets"),
	}
}
