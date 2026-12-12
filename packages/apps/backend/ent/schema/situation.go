package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	entschema "entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

type Situation struct {
	ent.Schema
}

func (Situation) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"situation_merged_into_exactly_when_merged": "(close_reason IS NOT DISTINCT FROM 'merged') = (merged_into_id IS NOT NULL)",
		}},
	}
}

func (Situation) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (Situation) Fields() []ent.Field {
	return []ent.Field{
		field.Int("number").Positive().Immutable(),
		field.UUID("environment_id", uuid.UUID{}).
			Immutable().
			Comment("The environment of every one of its observations"),
		field.String("title").NotEmpty(),
		field.Text("summary").Optional(),
		field.Time("opened_at").
			Comment("The earliest start of its observations; lowered when an earlier one joins, never raised"),
		field.Time("raised_at").
			Optional().
			Nillable().
			Comment("Processing time it was raised; unset while a candidate"),
		field.Time("muted_at").Optional().Nillable(),
		field.Enum("mute_reason").
			Values("not_noteworthy", "expected").
			Optional().
			Nillable(),
		field.Time("hold_until").
			Optional().
			Nillable().
			Comment("Automatic closure is delayed until this time"),
		field.Time("closed_at").Optional().Nillable(),
		field.Enum("close_reason").
			Values("closed", "stabilized", "expired", "merged", "dismissed").
			Comment("closed: a person closed it; stabilized, expired and dismissed: Rezible closed it; merged: a person merged it").
			Optional().
			Nillable(),
		field.UUID("investigation_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The investigation of its observations; several situations may share one"),
		field.UUID("system_analysis_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Its analysis, created on the first action capture or investigation start; its investigation uses it"),
		field.Enum("investigation_not_started_reason").
			Values("automatic_limit", "budget").
			Optional().
			Nillable().
			Comment("Why it was raised without an investigation; cleared when one starts"),
		field.UUID("merged_into_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The situation it was merged into, which is not itself merged"),
		field.UUID("declared_incident_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The incident it was created for, when declaring that incident without a situation"),
	}
}

func (Situation) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("investigation", Investigation.Type).
			Field("investigation_id").
			Unique(),
		edge.From("system_analysis", SystemAnalysis.Type).
			Ref("situation").
			Unique().
			Field("system_analysis_id"),
		edge.From("observation_groups", SituationObservationGroup.Type).
			Ref("situation"),
		edge.From("incidents", Incident.Type).
			Ref("situations"),
		edge.From("observations", SituationObservation.Type).
			Ref("situation"),
		edge.From("actions", SituationAction.Type).
			Ref("situation"),
		edge.From("judgments", SituationJudgment.Type).
			Ref("situation"),
		edge.To("notices", SituationNotice.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
		// A target with merged sources cannot be deleted: setting them null would break the merge check.
		edge.To("merged_sources", Situation.Type).
			Annotations(entsql.OnDelete(entsql.NoAction)).
			From("merged_into").
			Unique().
			Field("merged_into_id"),
		edge.To("declared_incident", Incident.Type).
			Field("declared_incident_id").
			Unique().
			Immutable(),
	}
}

func (Situation) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "number").
			Unique().
			StorageKey("situations_number_key"),
		index.Fields("tenant_id", "opened_at"),
		index.Fields("tenant_id", "closed_at"),
		index.Fields("tenant_id", "investigation_id"),
		index.Fields("tenant_id", "merged_into_id"),
		// One situation is created for an incident declared without one.
		index.Fields("declared_incident_id").Unique(),
	}
}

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
			Required().
			Unique(),
		edge.From("observations", SituationObservation.Type).
			Ref("observation_group"),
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
			NonNegative().
			Default(0).
			Comment("The evidence revision the situation's investigation last saw"),
	}
}

func (SituationObservation) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("situation", Situation.Type).
			Field("situation_id").
			Required().
			Unique(),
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

// SituationAction is an append-only log of lifecycle decisions, by people or by the system. Creation,
// attachment and evidence changes are not actions.
type SituationAction struct {
	ent.Schema
}

func (SituationAction) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (SituationAction) Fields() []ent.Field {
	return []ent.Field{
		// Time-ordered, so actions recorded at one processing time keep their order.
		field.UUID("situation_id", uuid.UUID{}).Immutable(),
		field.Enum("action").
			Values("raised", "muted", "unmuted", "held", "hold_cleared", "closed", "merged").
			Immutable(),
		field.String("reason").Optional().Immutable(),
		field.UUID("user_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("Unset for system actions"),
		field.Time("at").Immutable(),
	}
}

func (SituationAction) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("situation", Situation.Type).
			Field("situation_id").
			Required().
			Unique().
			Immutable(),
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Immutable(),
	}
}

func (SituationAction) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "situation_id", "at"),
	}
}

// SituationJudgment is one stored evaluation of a candidate: the facts it was judged on, every reason met
// or not, the decision and its explanation. Append-only.
type SituationJudgment struct {
	ent.Schema
}

func (SituationJudgment) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (SituationJudgment) Fields() []ent.Field {
	return []ent.Field{
		// Time-ordered, so judgments recorded at one processing time keep their order.
		field.UUID("situation_id", uuid.UUID{}).Immutable(),
		field.Time("judged_at").
			Immutable().
			Comment("Processing time of the judgment"),
		field.Enum("outcome").
			Values("no_reason", "needs_decision", "raise").
			Immutable(),
		field.Enum("decision").
			Values("hold", "raise").
			Immutable(),
		field.JSON("reasons", []schematypes.SituationReasonResult{}).
			SchemaType(schemaTypeJsonB).
			Immutable().
			Comment("All reasons, met or not"),
		field.JSON("cited_reasons", []schematypes.SituationRaiseReason{}).
			SchemaType(schemaTypeJsonB).
			Immutable().
			Comment("The reasons the decision rests on"),
		field.JSON("facts", schematypes.SituationFacts{}).
			SchemaType(schemaTypeJsonB).
			Immutable(),
		field.Text("explanation").Immutable(),
		field.String("judge").
			Immutable().
			Comment("Which judge decided"),
		field.String("fingerprint").
			Immutable().
			Comment("Hash of the inputs that can change the decision"),
	}
}

func (SituationJudgment) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("situation", Situation.Type).
			Field("situation_id").
			Required().
			Unique().
			Immutable(),
	}
}

func (SituationJudgment) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "situation_id", "judged_at"),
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
			Immutable().
			Comment("The alert definition that owns it"),
		field.UUID("auto_watch_definition_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The auto watch definition that owns it"),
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
			Unique().
			Field("attention_set_by_user_id").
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

// OutcomeVerification is whether production recovered after a situation, kept apart from the actions recorded
// during it. A measured verdict is taken from a watch finding's recovery, one per watch with a finding; a stated
// verdict is one a person states, one per situation. Rezible does not judge which action helped, and no model sets
// the verdict.
type OutcomeVerification struct {
	ent.Schema
}

func (OutcomeVerification) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (OutcomeVerification) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"outcome_verification_has_source": "watch_id IS NOT NULL OR situation_id IS NOT NULL",
		}},
	}
}

func (OutcomeVerification) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("watch_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The watch the verdict is measured from; nil for a verdict a person stated"),
		field.UUID("situation_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The situation the verdict is about: the unmerged situation observing the watch's finding"),
		field.String("observation_key").
			NotEmpty().
			Comment("Identifies the observations the verdict was computed from, so the same ones count once"),
		field.Enum("recovery_verdict").
			Values("recovered", "unchanged_or_worse", "unknown"),
		field.Text("summary").
			Optional(),
		field.Time("evaluated_at").
			Comment("When the verdict last changed; what newer extraction compares against"),
	}
}

func (OutcomeVerification) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("watch", Watch.Type).
			Field("watch_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("situation", Situation.Type).
			Field("situation_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (OutcomeVerification) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("watch_id").
			Unique(),
		// A situation has at most one stated verdict.
		index.Fields("situation_id").
			Unique().
			Annotations(entsql.IndexWhere("watch_id IS NULL")).
			StorageKey("outcomeverification_stated_situation"),
	}
}
