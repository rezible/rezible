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

// AutoWatchDefinition is a standing rule that creates a watch for each deployment its scope matches, with a copy of
// its check. A definition is never deleted: it is disabled, and keeps its observation source for the observations
// that refer to it.
type AutoWatchDefinition struct {
	ent.Schema
}

func (AutoWatchDefinition) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (AutoWatchDefinition) Fields() []ent.Field {
	return []ent.Field{
		// EnvironmentID and KnowledgeEntityID are the definition's scope: what it matches. At least one is set. A
		// watch copies them when it is created, so editing them leaves earlier watches on their scope.
		field.UUID("environment_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// KnowledgeEntityID is a service or any other entity of the graph. An entity merge re-points it.
		field.UUID("knowledge_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// Title names the definition.
		field.String("title").
			NotEmpty(),
		// Reasoning is why the definition exists.
		field.Text("reasoning").
			Optional(),
		field.Enum("mode").
			Values("shadow", "notices_enabled").
			Default("shadow"),
		// Check is what the definition's watches check. Its installation is not a foreign key: a check whose
		// installation is gone is not eligible to read.
		field.JSON("check", schematypes.WatchCheckConfig{}).
			StorageKey("check_json").
			SchemaType(schemaTypeJsonB),
		// CheckRevision counts edits of the definition, so a verification finishing after an edit does not mark
		// the edited definition verified.
		field.Int("check_revision").
			NonNegative().
			Default(0),
		// Verification is the latest check of the definition's current check; nil until it is first checked.
		field.JSON("verification", schematypes.WatchVerification{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
		// VerifiedAt is when the current definition passed verification. Editing the definition clears it, and a
		// definition without it creates no watches.
		field.Time("verified_at").
			Optional().
			Nillable(),
		// DisabledAt is when the definition stopped watching: an admin disabled it or its scope's environment was
		// archived. A disabled definition creates nothing and opens nothing.
		field.Time("disabled_at").
			Optional().
			Nillable(),
	}
}

func (AutoWatchDefinition) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Field("knowledge_entity_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		// The source that produces the observations of the definition's watches' findings, created with the
		// definition.
		edge.To("observation_source", ObservationSource.Type).
			Unique(),
	}
}

func (AutoWatchDefinition) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"auto_watch_definition_scoped": "num_nonnulls(environment_id, knowledge_entity_id) >= 1",
		}},
	}
}

func (AutoWatchDefinition) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "environment_id"),
		index.Fields("tenant_id", "knowledge_entity_id"),
	}
}

// Watch is a check that runs from its start until its end or a stop, over the scope it resolved when it was
// created. Its error ratio check compares a baseline window before the start with an evaluation window after it,
// each read in buckets aligned to the start. A deployment's watch links its definition and change and places its
// windows at the deployment boundary; only a provisional evaluation end, and the end that follows it, move once
// the finish arrives. A standalone watch has neither link and evaluates until its end.
type Watch struct {
	ent.Schema
}

func (Watch) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (Watch) Fields() []ent.Field {
	return []ent.Field{
		// ChangePointID is the change that created the watch; nil for a standalone watch.
		field.UUID("change_point_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// AutoWatchDefinitionID is the definition that created the watch; nil for a standalone watch.
		field.UUID("auto_watch_definition_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// EnvironmentID and KnowledgeEntityID are the scope resolved when the watch was created: its definition's,
		// with the deployment's environment when the definition names none. At least one is set.
		field.UUID("environment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// KnowledgeEntityID changes only when an entity merge re-points it.
		field.UUID("knowledge_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// StartsAt is when the watch starts running.
		field.Time("starts_at").
			Immutable(),
		// EndsAt is the watch's effective end, after which no check starts: a deployment's timing correction may
		// move it while the watch runs, and a stop brings it forward. Nil is reserved for an endless watch.
		field.Time("ends_at").
			Optional().
			Nillable(),
		// StopReason is why the watch was stopped before its end; nil unless it was.
		field.Text("stop_reason").
			Optional().
			Nillable(),
		field.Enum("mode").
			Values("shadow", "notices_enabled").
			Immutable(),
		// WindowKind is which deployment phases placed the windows; nil for a standalone watch. finish_only places
		// the baseline before the finish, so it may include rollout traffic. start_only places a provisional
		// evaluation end, extended once the finish arrives.
		field.Enum("window_kind").
			Values("start_and_finish", "finish_only", "start_only").
			Optional().
			Nillable().
			Immutable(),
		field.Time("baseline_start").
			Immutable(),
		field.Time("baseline_end").
			Immutable(),
		field.Time("eval_start").
			Immutable(),
		field.Time("eval_end"),
		// EvalEndProvisional is an evaluation end placed without a finish, extended once the finish arrives.
		field.Bool("eval_end_provisional").
			Default(false),
		// Check is the definition's check when the watch was created, with thresholds, the datasource it reads and
		// whether it could read.
		field.JSON("check", schematypes.WatchCheckConfig{}).
			StorageKey("check_json").
			SchemaType(schemaTypeJsonB).
			Immutable(),
		// OverlappingChangePointIDs are the deployments of the definition's other watches whose windows overlap this
		// watch's.
		field.JSON("overlapping_change_point_ids", []uuid.UUID{}).
			SchemaType(schemaTypeJsonB).
			Default([]uuid.UUID{}),
		// Status, ConfirmedAt and RegressionFinishedAt are the watch's current assessment, recomputed from its stored
		// results by its check kind whenever a result is recorded, a deadline passes, its timing is corrected or it
		// stops.
		field.Enum("status").
			GoType(schematypes.WatchStatusWatching).
			Default(string(schematypes.WatchStatusWatching)),
		// ConfirmedAt is the end of the evaluation bucket that confirms the assessment's regression; nil without one.
		field.Time("confirmed_at").
			Optional().
			Nillable(),
		// RegressionFinishedAt is the end of the bucket that recovered the regression, or when its recovery went
		// unverified: the recovery cap or the watch's earlier end. Nil while the regression is watched or without one.
		field.Time("regression_finished_at").
			Optional().
			Nillable(),
		// AssessmentRevision increases whenever the assessment changes, so the situations observing the watch's
		// finding see the change.
		field.Int("assessment_revision").
			NonNegative().
			Default(0),
		// FirstReadAt is when the watch's first provider read completed.
		field.Time("first_read_at").
			Optional().
			Nillable(),
		// ReadsConsumed counts the provider queries the watch sent.
		field.Int("reads_consumed").
			NonNegative().
			Default(0),
	}
}

func (Watch) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("change_point", ChangePoint.Type).
			Field("change_point_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("auto_watch_definition", AutoWatchDefinition.Type).
			Field("auto_watch_definition_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Field("knowledge_entity_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.From("check_results", WatchCheckResult.Type).
			Ref("watch"),
		edge.To("finding", WatchFinding.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (Watch) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"watch_scoped": "num_nonnulls(environment_id, knowledge_entity_id) >= 1",
		}},
	}
}

func (Watch) Indexes() []ent.Index {
	return []ent.Index{
		// A deployment's duplicate events reuse its watch of each definition. A standalone watch has neither.
		index.Fields("change_point_id", "auto_watch_definition_id").
			Unique(),
		index.Fields("auto_watch_definition_id", "eval_start"),
		index.Fields("tenant_id", "environment_id"),
		index.Fields("tenant_id", "knowledge_entity_id"),
	}
}

// WatchCheckResult is what one execution of a watch's check recorded: its execution status, the check kind's values
// and the evidence it read. A completed result is never changed: a timing correction only places it outside the
// windows its watch assesses. An error ratio result covers one bucket, [bucket_start, bucket_end), of its phase, and
// links the provider read that filled it; buckets filled from one range read share it.
type WatchCheckResult struct {
	ent.Schema
}

func (WatchCheckResult) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (WatchCheckResult) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("watch_id", uuid.UUID{}).
			Immutable(),
		// Phase is the window the bucket belongs to.
		field.Enum("phase").
			Values("baseline", "evaluation", "recovery").
			Immutable(),
		field.Time("bucket_start").
			Immutable(),
		field.Time("bucket_end").
			Immutable(),
		// Status is how the check's execution went. A failed execution says nothing about the signal and has a
		// reason; a no_signal one succeeded and matched nothing to measure.
		field.Enum("status").
			Values("succeeded", "no_signal", "failed").
			Immutable(),
		// Reason is why the execution failed or found no signal; nil for a successful one.
		field.String("reason").
			GoType(schematypes.WatchCheckReason("")).
			Optional().
			Nillable().
			Immutable(),
		// Values are a successful execution's values for the check's kind; unset otherwise.
		field.JSON("values", schematypes.WatchCheckValues{}).
			StorageKey("values_json").
			SchemaType(schemaTypeJsonB).
			Optional().
			Immutable(),
		// ProviderReadID is the provider read that holds the result's queries and explore links; nil when no read
		// was sent.
		field.UUID("provider_read_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
	}
}

func (WatchCheckResult) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("watch", Watch.Type).
			Field("watch_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("provider_read", ProviderRead.Type).
			Field("provider_read_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
	}
}

func (WatchCheckResult) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("watch_id", "phase", "bucket_start").
			Unique(),
		index.Fields("provider_read_id"),
	}
}

// WatchFinding is the regression a watch's check first confirmed, with the notice decision made then. A watch has
// at most one, so retried checks and corrections decide once. The regression's current state is the watch's
// assessment: a timing correction changes it and keeps the finding, its decision and the situations observing it.
// Only an allowed finding is observed by situations.
type WatchFinding struct {
	ent.Schema
}

func (WatchFinding) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (WatchFinding) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("watch_id", uuid.UUID{}).
			Immutable(),
		// ConfirmedAt is the end of the evaluation bucket that first confirmed the regression.
		field.Time("confirmed_at").
			Immutable(),
		// Notice is whether the regression could open a situation when it was first confirmed.
		field.Enum("notice").
			Values("allowed", "suppressed").
			Immutable(),
		// SuppressionReason is why a suppressed notice was suppressed; nil for an allowed one.
		field.Enum("suppression_reason").
			Values("standalone_watch", "shadow_watch", "definition_disabled", "definition_shadow").
			Optional().
			Nillable().
			Immutable(),
	}
}

func (WatchFinding) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("watch", Watch.Type).
			Ref("finding").
			Field("watch_id").
			Unique().
			Required().
			Immutable(),
		edge.To("observation_scope", ObservationScope.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("situation_observations", SituationObservation.Type).
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (WatchFinding) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"watch_finding_suppression_reason": "(notice = 'suppressed') = (suppression_reason IS NOT NULL)",
		}},
	}
}
