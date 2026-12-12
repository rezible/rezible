package schema

import (
	"fmt"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

var weekdays = map[string]bool{"sun": true, "mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true}

func validateWeekdaysValue(v []string) error {
	for _, f := range v {
		if _, ok := weekdays[f]; !ok {
			return fmt.Errorf(`invalid weekday: %s`, f)
		}
	}
	return nil
}

type MeetingSchedule struct {
	ent.Schema
}

func (MeetingSchedule) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
	}
}

func (MeetingSchedule) Fields() []ent.Field {
	return []ent.Field{
		field.String("name"),
		field.String("description").Optional(),
		// Minutes after midnight, so 9am is 540.
		field.Int("begin_minute"),
		field.Int("duration_minutes"),
		field.Time("start_date"),
		field.Enum("repeats").Values("daily", "weekly", "monthly"),
		// Repeats every N days, weeks or months.
		field.Int("repetition_step").Default(1),
		// Used by weekly schedules.
		field.Strings("week_days").
			Validate(validateWeekdaysValue).
			Optional(),
		// Used by monthly schedules.
		field.Enum("monthly_on").
			Values("same_day", "same_weekday").
			Optional(),
		field.Time("until_date").Optional(),
		field.Int("num_repetitions").Optional(),
	}
}

func (MeetingSchedule) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("owning_team", Team.Type),
		edge.From("sessions", MeetingSession.Type).Ref("schedule"),
	}
}

type MeetingSession struct {
	ent.Schema
}

func (MeetingSession) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (MeetingSession) Fields() []ent.Field {
	return []ent.Field{
		field.String("title"),
		field.Time("started_at").Default(time.Now),
		field.Time("ended_at").Optional(),
		field.String("document_name"),
	}
}

func (MeetingSession) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("video_conference", VideoConference.Type).Unique(),
		edge.To("schedule", MeetingSchedule.Type).Unique(),
	}
}
