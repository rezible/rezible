package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

type OncallShift struct {
	ent.Schema
}

func (OncallShift) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (OncallShift) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("user_id", uuid.UUID{}),
		field.UUID("roster_id", uuid.UUID{}),
		field.Enum("role").
			Values("primary", "secondary", "shadow", "covering").
			Default("primary").
			Optional(),
		field.UUID("primary_shift_id", uuid.UUID{}).Optional(),
		field.Time("start_at"),
		field.Time("end_at"),
	}
}

func (OncallShift) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required(),
		edge.To("roster", OncallRoster.Type).
			Field("roster_id").
			Unique().
			Required(),
		edge.To("primary_shift", OncallShift.Type).
			Field("primary_shift_id").
			Unique(),
		edge.To("handover", OncallShiftHandover.Type).Unique(),
		edge.To("metrics", OncallShiftMetrics.Type).Unique(),
	}
}

type OncallShiftHandover struct {
	ent.Schema
}

func (OncallShiftHandover) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (OncallShiftHandover) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("shift_id", uuid.UUID{}),
		field.Bool("reminder_sent").Default(false),
		field.Time("sent_at").Optional(),
		field.Bytes("contents"),
	}
}

func (OncallShiftHandover) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("shift", OncallShift.Type).
			Ref("handover").
			Field("shift_id").
			Unique().
			Required(),
		edge.To("pinned_annotations", EventAnnotation.Type),
	}
}

type OncallShiftMetrics struct {
	ent.Schema
}

func (OncallShiftMetrics) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (OncallShiftMetrics) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("shift_id", uuid.UUID{}),
		field.Time("updated_at").Default(time.Now),
		// Burden
		field.Float32("burden_score"),
		field.Float32("event_frequency"),
		field.Float32("life_impact"),
		field.Float32("time_impact"),
		field.Float32("response_requirements"),
		field.Float32("isolation"),
		// Incidents
		field.Float32("incidents_total"),
		field.Float32("incident_response_time"),
		// Interrupts
		field.Float32("events_total"),
		field.Float32("alerts_total"),
		field.Float32("interrupts_total"),
		field.Float32("interrupts_night"),
		field.Float32("interrupts_business_hours"),
	}
}

func (OncallShiftMetrics) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("shift", OncallShift.Type).
			Ref("metrics").
			Field("shift_id").
			Unique().
			Required(),
	}
}
