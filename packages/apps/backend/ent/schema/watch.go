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
		// environment_id and knowledge_entity_id are the definition's scope. A watch copies them when it is created,
		// so editing them leaves earlier watches on their scope.
		field.UUID("environment_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// Any entity of the graph. An entity merge re-points it.
		field.UUID("knowledge_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.String("title").NotEmpty(),
		// Why the definition exists.
		field.Text("reasoning").Optional(),
		field.Enum("mode").
			Values("shadow", "notices_enabled").
			Default("shadow"),
		// The check's installation is not a foreign key: a check whose installation is gone is not eligible to read.
		field.JSON("check", schematypes.WatchCheckConfig{}).
			StorageKey("check_json").
			SchemaType(schemaTypeJsonB),
		// Counts edits of the definition, so a verification finishing after an edit does not mark the edited
		// definition verified.
		field.Int("check_revision").
			Default(0).
			NonNegative(),
		// The latest verification of the current check.
		field.JSON("verification", schematypes.WatchVerification{}).
			SchemaType(schemaTypeJsonB).
			Optional(),
		// Editing the definition clears it, and a definition without it creates no watches.
		field.Time("verified_at").
			Optional().
			Nillable(),
		// Set when an admin disables the definition or its scope's environment is archived. A disabled definition
		// creates nothing and opens nothing.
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
		// Created with the definition. It produces the observations of the definition's watches' findings.
		edge.To("observation_source", ObservationSource.Type).Unique(),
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
		field.UUID("change_point_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("auto_watch_definition_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// environment_id and knowledge_entity_id are the scope resolved when the watch was created: its
		// definition's, with the deployment's environment when the definition names none.
		field.UUID("environment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// KnowledgeEntityID changes only when an entity merge re-points it.
		field.UUID("knowledge_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Time("starts_at").Immutable(),
		// No check starts after the effective end. A deployment's timing correction may move it while the watch
		// runs, and a stop brings it forward. Nil is reserved for an endless watch.
		field.Time("ends_at").
			Optional().
			Nillable(),
		// Set only when the watch was stopped before its end.
		field.Text("stop_reason").
			Optional().
			Nillable(),
		field.Enum("mode").
			Values("shadow", "notices_enabled").
			Immutable(),
		// The deployment phases that placed the windows; nil for a standalone watch. finish_only places the
		// baseline before the finish, so it may include rollout traffic. start_only places a provisional
		// evaluation end, extended once the finish arrives.
		field.Enum("window_kind").
			Values("start_and_finish", "finish_only", "start_only").
			Optional().
			Nillable().
			Immutable(),
		field.Time("baseline_start").Immutable(),
		field.Time("baseline_end").Immutable(),
		field.Time("eval_start").Immutable(),
		field.Time("eval_end"),
		// Marks an evaluation end placed without a finish, extended once the finish arrives.
		field.Bool("eval_end_provisional").Default(false),
		// A copy of the definition's check when the watch was created, with thresholds, the datasource it reads
		// and whether it could read.
		field.JSON("check", schematypes.WatchCheckConfig{}).
			StorageKey("check_json").
			SchemaType(schemaTypeJsonB).
			Immutable(),
		// Deployments of the definition's other watches whose windows overlap this watch's.
		field.JSON("overlapping_change_point_ids", []uuid.UUID{}).
			SchemaType(schemaTypeJsonB).
			Default([]uuid.UUID{}),
		// status, confirmed_at and regression_finished_at are the watch's current assessment, recomputed from its
		// stored results by its check kind whenever a result is recorded, a deadline passes, its timing is
		// corrected or it stops.
		field.Enum("status").
			GoType(schematypes.WatchStatusWatching).
			Default(string(schematypes.WatchStatusWatching)),
		// End of the evaluation bucket that confirms the assessment's regression.
		field.Time("confirmed_at").
			Optional().
			Nillable(),
		// End of the bucket that recovered the regression, or when its recovery went unverified: the recovery cap
		// or the watch's earlier end. Nil while the regression is watched or without one.
		field.Time("regression_finished_at").
			Optional().
			Nillable(),
		// Increases whenever the assessment changes, so the situations observing the watch's finding see the
		// change.
		field.Int("assessment_revision").
			Default(0).
			NonNegative(),
		field.Time("first_read_at").
			Optional().
			Nillable(),
		// Counts the provider queries charged against the check's read limit: the queries each read sent, and the
		// whole reservation of a claim that expired with a read outstanding.
		field.Int("reads_consumed").
			Default(0).
			NonNegative(),
		// read_claim_id and read_claim_expires_at are the live claim of the one owner allowed to read the watch's
		// buckets and commit their results. Each acquisition issues a fresh claim; it lapses at its expiry.
		field.UUID("read_claim_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Time("read_claim_expires_at").
			Optional().
			Nillable(),
		// The River job that holds the claim or the retry hold; nil for a direct owner or without either.
		field.Int64("read_job_id").
			Optional().
			Nillable(),
		// Queries reserved by the claim's read in flight and not yet reconciled.
		field.Int("reads_reserved").
			Default(0).
			NonNegative(),
		// The fixed cutoff until which only read_job_id may read the watch after a retryable failure.
		field.Time("retry_until").
			Optional().
			Nillable(),
		// retry_phase, retry_range_start, retry_range_end and retry_reason are the buckets of the latest read whose
		// retryable failure the retry hold protects, and why it failed. The buckets still missing at the cutoff are
		// recorded failed for that reason while the watch's windows include them.
		field.Enum("retry_phase").
			Values("baseline", "evaluation", "recovery").
			Optional().
			Nillable(),
		field.Time("retry_range_start").
			Optional().
			Nillable(),
		field.Time("retry_range_end").
			Optional().
			Nillable(),
		field.String("retry_reason").
			GoType(schematypes.WatchCheckReason("")).
			Optional().
			Nillable(),
		// The River job whose retry hold the latest cutoff settled. It refuses that job's later attempts, including
		// one already running when the job was cancelled, whichever owners claimed the watch since.
		field.Int64("retry_settled_job_id").
			Optional().
			Nillable(),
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
		edge.From("check_results", WatchCheckResult.Type).Ref("watch"),
		edge.To("finding", WatchFinding.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (Watch) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"watch_scoped": "num_nonnulls(environment_id, knowledge_entity_id) >= 1",
			// A claim has an expiry, only a claim reserves queries, and a retry hold names its job and the failed
			// read it protects.
			"watch_read_claim":      "(read_claim_id IS NULL) = (read_claim_expires_at IS NULL)",
			"watch_reads_reserved":  "reads_reserved = 0 OR read_claim_id IS NOT NULL",
			"watch_retry_hold_job":  "retry_until IS NULL OR read_job_id IS NOT NULL",
			"watch_retry_hold_read": "num_nulls(retry_until, retry_phase, retry_range_start, retry_range_end, retry_reason) IN (0, 5)",
		}},
	}
}

func (Watch) Indexes() []ent.Index {
	return []ent.Index{
		// A deployment's duplicate events reuse its watch of each definition. A standalone watch has neither.
		index.Fields("change_point_id", "auto_watch_definition_id").Unique(),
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
		field.UUID("watch_id", uuid.UUID{}).Immutable(),
		// The window the bucket belongs to.
		field.Enum("phase").
			Values("baseline", "evaluation", "recovery").
			Immutable(),
		field.Time("bucket_start").Immutable(),
		field.Time("bucket_end").Immutable(),
		// A failed execution says nothing about the signal and has a reason; a no_signal one succeeded and matched
		// nothing to measure.
		field.Enum("status").
			Values("succeeded", "no_signal", "failed").
			Immutable(),
		// Nil for a successful execution.
		field.String("reason").
			GoType(schematypes.WatchCheckReason("")).
			Optional().
			Nillable().
			Immutable(),
		// Set only for a successful execution, in the shape of the check's kind.
		field.JSON("values", schematypes.WatchCheckValues{}).
			StorageKey("values_json").
			SchemaType(schemaTypeJsonB).
			Optional().
			Immutable(),
		// Holds the result's queries and explore links; nil when no read was sent.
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
		index.Fields("watch_id", "phase", "bucket_start").Unique(),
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
		field.UUID("watch_id", uuid.UUID{}).Immutable(),
		// End of the evaluation bucket that first confirmed the regression.
		field.Time("confirmed_at").Immutable(),
		// Whether the regression could open a situation when it was first confirmed.
		field.Enum("notice").
			Values("allowed", "suppressed").
			Immutable(),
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
