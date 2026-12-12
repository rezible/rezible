package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// ChangePoint is an evidence-backed runtime change in one environment and optional segment, such as a
// deployment. Its events share one identity; the row points at the latest of them. When it was first observed is
// kept apart from when it took effect, which may be exact, bounded or unknown. Proposals it realizes are linked
// through ChangeLink.
type ChangePoint struct {
	ent.Schema
}

func (ChangePoint) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
		ProviderResourceReferenceMixin{},
	}
}

func (ChangePoint) Fields() []ent.Field {
	return []ent.Field{
		field.String("kind").
			NotEmpty().
			Immutable().
			Comment("The normalized event kind of its events, for example deployment."),
		field.Time("occurred_at").
			Comment("The change point time: for a deployment, its latest event time."),
		field.UUID("latest_event_id", uuid.UUID{}),
		field.Time("first_observed_at").
			Comment("When the earliest of its events was received."),
		field.Time("effective_at").
			Optional().
			Nillable().
			Comment("When the change took effect, as its source reported it."),
		field.String("external_url").
			Optional().
			Nillable().
			Comment("The change at its source."),
		field.UUID("environment_id", uuid.UUID{}).
			Immutable().
			Comment("The environment, pinned by the event that created the change point."),
		field.UUID("environment_segment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable().
			Comment("The segment, in its environment, pinned with it; nil when none was stated."),
	}
}

func (ChangePoint) Edges() []ent.Edge {
	return []ent.Edge{
		// A change point records its latest event, so it goes with it.
		edge.To("latest_event", NormalizedEvent.Type).
			Field("latest_event_id").
			Unique().
			Required().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.From("involvement", ChangePointInvolvement.Type).
			Ref("change_point"),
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
		// A deployment's details go with it.
		edge.To("deployment_details", DeploymentChangeDetails.Type).
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.From("change_links", ChangeLink.Type).
			Ref("change_point"),
	}
}

func (ChangePoint) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "kind", "provider", "provider_namespace", "provider_resource_ref").
			Unique(),
		index.Fields("tenant_id", "kind", "occurred_at"),
	}
}

// ChangePointInvolvement is one entity a change point involves, in a role: a copy of the involvement evidence on
// the entity's alias of the event that provides it. A deployment's changed subject comes from its highest ranked
// phase that names one.
type ChangePointInvolvement struct {
	ent.Schema
}

func (ChangePointInvolvement) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (ChangePointInvolvement) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("change_point_id", uuid.UUID{}),
		field.String("role").
			NotEmpty().
			Comment("How the entity is involved, for example changed_subject."),
		field.UUID("subject_alias_id", uuid.UUID{}),
		field.UUID("evidence_id", uuid.UUID{}).
			Comment("The involvement evidence the row copies: what to cite."),
	}
}

func (ChangePointInvolvement) Edges() []ent.Edge {
	return []ent.Edge{
		// An involvement row goes with the change point it belongs to and the evidence it copies.
		edge.To("change_point", ChangePoint.Type).
			Field("change_point_id").
			Unique().
			Required().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("subject_alias", KnowledgeSubjectAlias.Type).
			Field("subject_alias_id").
			Unique().
			Required(),
		edge.To("evidence", KnowledgeEvidence.Type).
			Field("evidence_id").
			Unique().
			Required().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (ChangePointInvolvement) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("change_point_id", "subject_alias_id", "role").
			Unique(),
		index.Fields("tenant_id", "subject_alias_id", "role"),
	}
}

// DeploymentChangeDetails is a deployment change point's rollout, recomputed from all its phases whenever one is
// recorded. Phases rank by projections.ChangePointEventAfter; each fact comes from the highest ranked phase that
// provides it.
type DeploymentChangeDetails struct {
	ent.Schema
}

func (DeploymentChangeDetails) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (DeploymentChangeDetails) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("change_point_id", uuid.UUID{}).
			Immutable(),
		field.UUID("repo_entity_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The repository of the highest ranked phase that names one; nil when none does."),
		field.Time("started_at").
			Optional().
			Nillable().
			Comment("The earliest start any phase reported, unless after the finish, else when a start report stating no time was received."),
		field.Bool("started_at_from_receipt").
			Default(false).
			Comment("Whether started_at is when a start report stating no time was received, rather than a reported start."),
		field.Time("finished_at").
			Optional().
			Nillable().
			Comment("The finish of the highest ranked phase, when it is terminal."),
		field.Enum("rollout_status").
			Values("started", "succeeded", "failed"),
		field.String("revision_sha").
			Optional().
			Nillable().
			Comment("The revision of the highest ranked phase that states one."),
		field.String("version_label").
			Optional().
			Nillable().
			Comment("The version of the highest ranked phase that states one."),
		field.UUID("reverts_change_point_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The deployment this one rolls back: the one it superseded, when it redeploys an earlier succeeded revision."),
		field.Enum("linkage_coverage").
			Values(
				"complete",
				"partial_no_previous_deploy",
				"partial_no_revision",
				"partial_uninstalled",
				"partial_truncated",
				"rollback",
			).
			Optional().
			Nillable().
			Comment("How completely the deployment's proposals were attributed through ChangeLink; nil until attributed, or with no repository."),
		field.String("compared_rollback_key").
			Optional().
			Nillable().
			Comment("The repository, previous succeeded deployment and revision pair a comparison showed reversed, so attribution keeps the rollback without comparing them again; any other inputs ignore it."),
	}
}

func (DeploymentChangeDetails) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"deployment_change_details_finished_when_terminal": "(rollout_status = 'started') = (finished_at IS NULL)",
		}},
	}
}

func (DeploymentChangeDetails) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("change_point", ChangePoint.Type).
			Ref("deployment_details").
			Field("change_point_id").
			Unique().
			Required().
			Immutable(),
		edge.To("repo_entity", KnowledgeEntity.Type).
			Field("repo_entity_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("reverts_change_point", ChangePoint.Type).
			Field("reverts_change_point_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
	}
}
