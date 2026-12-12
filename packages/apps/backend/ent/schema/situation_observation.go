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

// SituationObservationGroup is a titled group of some of a situation's observations.
type SituationObservationGroup struct {
	ent.Schema
}

func (SituationObservationGroup) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (SituationObservationGroup) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("situation_id", uuid.UUID{}),
		field.String("title").NotEmpty(),
		field.Text("body").Optional(),
	}
}

func (SituationObservationGroup) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("situation", Situation.Type).
			Field("situation_id").
			Unique().
			Required(),
		edge.From("observations", SituationObservation.Type).Ref("observation_group"),
	}
}

// SituationObservation links an observation, an alert episode, a watch finding or a person's report, to a
// situation. An observation can belong to several situations, closed ones included, but to each only once. A report
// belongs to one situation only.
type SituationObservation struct {
	ent.Schema
}

func (SituationObservation) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (SituationObservation) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"situation_observation_observed_revision_nonnegative": "observed_revision >= 0",
			// Each observation kind's reference is one nullable column; exactly one is set.
			"situation_observation_exactly_one_reference": "num_nonnulls(alert_episode_id, watch_finding_id, human_report_id) = 1",
		}},
	}
}

func (SituationObservation) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("situation_id", uuid.UUID{}),
		field.UUID("observation_group_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("A group of the same situation"),
		field.UUID("alert_episode_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("watch_finding_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("human_report_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("observation_source_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The source that produced the observed occurrence; unset for one-off observations"),
		field.Time("attached_at").
			Comment("Processing time of attachment"),
		field.Text("match_explanation").
			Optional().
			Comment("A person's reason for a manual attachment or merge"),
		field.Int("observed_revision").
			Default(0).
			NonNegative().
			Comment("The evidence revision the situation's investigation last saw"),
	}
}

func (SituationObservation) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("situation", Situation.Type).
			Field("situation_id").
			Unique().
			Required(),
		edge.To("observation_group", SituationObservationGroup.Type).
			Field("observation_group_id").
			Unique(),
		edge.From("alert_episode", AlertEpisode.Type).
			Ref("situation_observations").
			Field("alert_episode_id").
			Unique(),
		edge.From("watch_finding", WatchFinding.Type).
			Ref("situation_observations").
			Field("watch_finding_id").
			Unique(),
		edge.From("human_report", HumanReport.Type).
			Ref("situation_observations").
			Field("human_report_id").
			Unique(),
		// A source that observations reference is kept, so the reference stays valid.
		edge.To("observation_source", ObservationSource.Type).
			Field("observation_source_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
	}
}

func (SituationObservation) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "situation_id", "alert_episode_id").Unique(),
		index.Fields("tenant_id", "alert_episode_id"),
		index.Fields("tenant_id", "situation_id", "watch_finding_id").Unique(),
		index.Fields("tenant_id", "watch_finding_id"),
		// A report belongs to one situation; a merge moves it.
		index.Fields("human_report_id").Unique(),
		index.Fields("tenant_id", "observation_source_id"),
	}
}

// ObservationSource is a recurring producer of situation observations, such as an alert definition or a service
// watch, with how much it may raise situations. It references its producer through the producer kind's column,
// and the producer owns its lifecycle.
type ObservationSource struct {
	ent.Schema
}

func (ObservationSource) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (ObservationSource) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("alert_definition_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("auto_watch_definition_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.Enum("attention_level").
			Values("default", "watch_only", "join_only").
			Default("default").
			Comment("How much the source may raise situations"),
		field.Time("attention_set_at").
			Optional().
			Nillable().
			Comment("Processing time the level last changed; unset until it first changes"),
		field.UUID("attention_set_by_user_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The person who last changed the level; unset if that user was deleted"),
	}
}

func (ObservationSource) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("attention_set_by_user", User.Type).
			Field("attention_set_by_user_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.From("alert_definition", AlertDefinition.Type).
			Ref("observation_source").
			Field("alert_definition_id").
			Unique().
			Immutable(),
		edge.From("auto_watch_definition", AutoWatchDefinition.Type).
			Ref("observation_source").
			Field("auto_watch_definition_id").
			Unique().
			Immutable(),
	}
}

func (ObservationSource) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			// Each producer kind has its own nullable reference column; exactly one is set.
			"observation_source_exactly_one_reference": "num_nonnulls(alert_definition_id, auto_watch_definition_id) = 1",
		}},
	}
}

// HumanReport is a person's report that something may be wrong, observed by the one situation reporting it opened.
// It has no observation source. It stays unfinished until its situation closes, so its situation, or the target it
// is merged into, never closes on its own.
type HumanReport struct {
	ent.Schema
}

func (HumanReport) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (HumanReport) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("environment_id", uuid.UUID{}).
			Immutable().
			Comment("The environment the reporter says it happens in"),
		field.UUID("service_entity_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The service the reporter picked; an entity merge re-points it to the surviving entity"),
		field.String("title").
			NotEmpty().
			Immutable(),
		field.Text("description").
			Optional().
			Immutable(),
		field.UUID("reported_by_user_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Unset if that user was deleted"),
		field.Time("reported_at").
			Immutable().
			Comment("Processing time of the report"),
		field.String("reference").
			Optional().
			Nillable().
			Immutable().
			Comment("Identifies the request that reported it, such as a chat message, so a retry reports it once"),
	}
}

func (HumanReport) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("service_entity", KnowledgeEntity.Type).
			Field("service_entity_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("reported_by_user", User.Type).
			Field("reported_by_user_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
		edge.To("observation_scope", ObservationScope.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("situation_observations", SituationObservation.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (HumanReport) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "reference").Unique(),
		index.Fields("tenant_id", "service_entity_id"),
	}
}
