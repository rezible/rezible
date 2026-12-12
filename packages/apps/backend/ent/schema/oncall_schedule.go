package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

type OncallSchedule struct {
	ent.Schema
}

func (OncallSchedule) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (OncallSchedule) Fields() []ent.Field {
	return []ent.Field{
		field.String("name"),
		field.UUID("roster_id", uuid.UUID{}),
		field.String("timezone").Optional(),
	}
}

func (OncallSchedule) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("participants", OncallScheduleParticipant.Type),
		edge.From("roster", OncallRoster.Type).
			Ref("schedules").
			Field("roster_id").
			Unique().
			Required(),
	}
}

type OncallScheduleParticipant struct {
	ent.Schema
}

func (OncallScheduleParticipant) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (OncallScheduleParticipant) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("schedule_id", uuid.UUID{}),
		field.UUID("user_id", uuid.UUID{}),
		field.Int("index"),
	}
}

func (OncallScheduleParticipant) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("schedule", OncallSchedule.Type).
			Ref("participants").
			Field("schedule_id").
			Unique().
			Required(),
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required(),
	}
}
