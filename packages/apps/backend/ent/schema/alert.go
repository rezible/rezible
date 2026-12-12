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

type AlertDefinition struct {
	ent.Schema
}

func (AlertDefinition) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		KnowledgeEntityLinkMixin{},
	}
}

func (AlertDefinition) Fields() []ent.Field {
	return []ent.Field{
		field.String("title"),
		field.String("description").Optional(),
		field.String("definition").Optional(),
		field.String("expression").
			Optional().
			Comment("The query the newest notification stated; empty when it stated none"),
		field.String("expression_origin").
			Optional().
			Comment("Scheme, host and port of the source that stated the expression"),
		field.Int("resolution_timeout_seconds").
			NonNegative().
			Comment("How long after its last firing notification a window is assumed ended; 0 never"),
		field.JSON("identity_group_labels", []string{}).
			Optional().
			Comment("Label names that group instances"),
		field.Time("metadata_observed_at").
			Comment("occurred_at of the notification whose metadata is stored"),
		field.String("metadata_event_ref").
			Comment("provider_event_ref of that notification, which breaks ties"),
	}
}

func (AlertDefinition) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("playbooks", Playbook.Type).Ref("alert_definitions"),
		edge.To("episodes", AlertEpisode.Type),
		// The source its episodes are observed from, created with the definition. Deleting the definition deletes
		// its source, unless observations still reference the source.
		edge.To("observation_source", ObservationSource.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

type AlertInstance struct {
	ent.Schema
}

func (AlertInstance) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (AlertInstance) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("alert_episode_id", uuid.UUID{}).Immutable(),
		field.String("instance_key").
			Immutable().
			Comment("The source instance's identity"),
		field.String("grouping_key").
			Immutable().
			Comment("Grouping for detection counts"),
		field.JSON("labels", map[string]string{}).
			Optional().
			Comment("From the window's newest notification"),
		field.String("summary").
			Optional().
			Comment("From the window's newest notification"),
		field.Enum("severity").
			GoType(schematypes.SignalSeverityUnknown).
			Default(string(schematypes.SignalSeverityUnknown)).
			Comment("Peak severity of the window's notifications"),
		field.Time("fired_at").
			Immutable().
			Comment("The provider's window start"),
		field.Time("last_observed_at").
			Comment("Latest firing notification; a timeout counts from it"),
		field.Time("resolved_at").
			Optional().
			Nillable().
			Comment("Latest reported resolution"),
		field.Time("ended_at").
			Optional().
			Nillable().
			Comment("Effective end; nil while firing"),
		field.Enum("end_reason").
			Values("resolved", "superseded", "timeout").
			Optional().
			Nillable(),
	}
}

func (AlertInstance) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("episode", AlertEpisode.Type).
			Ref("instances").
			Field("alert_episode_id").
			Unique().
			Required().
			Immutable(),
		edge.To("events", AlertInstanceEvent.Type),
		edge.From("feedback", AlertFeedback.Type).
			Ref("alert_instance"),
	}
}

func (AlertInstance) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "alert_episode_id", "instance_key", "fired_at").Unique(),
	}
}

// AlertInstanceEvent links a notification's normalized event to its window.
type AlertInstanceEvent struct {
	ent.Schema
}

func (AlertInstanceEvent) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (AlertInstanceEvent) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("alert_instance_id", uuid.UUID{}).Immutable(),
		field.UUID("event_id", uuid.UUID{}).Immutable(),
	}
}

func (AlertInstanceEvent) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("instance", AlertInstance.Type).
			Ref("events").
			Field("alert_instance_id").
			Unique().
			Required().
			Immutable(),
		edge.To("event", NormalizedEvent.Type).
			Field("event_id").
			Unique().
			Required().
			Immutable(),
	}
}

func (AlertInstanceEvent) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "event_id").Unique(),
	}
}

type AlertEpisode struct {
	ent.Schema
}

func (AlertEpisode) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (AlertEpisode) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("alert_definition_id", uuid.UUID{}).Immutable(),
		field.UUID("environment_id", uuid.UUID{}).
			Immutable().
			Comment("The environment of every window in the episode"),
		field.UUID("environment_segment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The segment of every window in the episode, in its environment; nil when none was stated"),
		field.Time("started_at").
			Comment("Earliest window start"),
		field.Time("closed_at").
			Optional().
			Nillable().
			Comment("Effective closure; nil while open"),
		field.Enum("highest_severity").
			GoType(schematypes.SignalSeverityUnknown).
			Default(string(schematypes.SignalSeverityUnknown)).
			Comment("Highest severity of the episode's windows"),
		field.JSON("identity_group_labels", []string{}).
			Optional().
			Immutable().
			Comment("The definition's identity group labels when the episode opened"),
	}
}

func (AlertEpisode) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("alert_definition", AlertDefinition.Type).
			Ref("episodes").
			Field("alert_definition_id").
			Unique().
			Required().
			Immutable(),
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("environment_segment", EnvironmentSegment.Type).
			Field("environment_segment_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("instances", AlertInstance.Type),
		edge.To("situation_observations", SituationObservation.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("observation_scope", ObservationScope.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (AlertEpisode) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "alert_definition_id", "environment_id", "environment_segment_id", "started_at").
			StorageKey("alertepisode_tenant_id_alert_definition_id_scope_started_at"),
	}
}

type AlertFeedback struct {
	ent.Schema
}

func (AlertFeedback) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (AlertFeedback) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("alert_instance_id", uuid.UUID{}),
		field.Bool("actionable"),
		field.Enum("accurate").Values("yes", "no", "unknown"),
		field.Bool("documentation_available"),
		field.Bool("documentation_needs_update"),
	}
}

func (AlertFeedback) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("alert_instance", AlertInstance.Type).
			Field("alert_instance_id").
			Unique().
			Required(),
	}
}

type AlertMetrics struct {
	ent.View
}

func (AlertMetrics) Mixin() []ent.Mixin {
	return []ent.Mixin{
		BaseMixin{},
	}
}

func (AlertMetrics) Fields() []ent.Field {
	return []ent.Field{
		field.Int("event_count"),
		field.Int("interrupt_count"),
		field.Int("night_interrupt_count"),
		field.Int("incidents"),
		field.Int("feedback_count"),
		field.Int("feedback_actionable"),
		field.Int("feedback_accurate"),
		field.Int("feedback_accurate_unknown"),
		field.Int("feedback_docs_available"),
		field.Int("feedback_docs_need_update"),
	}
}
