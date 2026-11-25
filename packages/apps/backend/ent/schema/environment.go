package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// Environment is one of the organization's running copies of its system, such as production or staging. It is
// configuration, not a knowledge entity, and incoming events never create one.
type Environment struct {
	ent.Schema
}

func (Environment) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (Environment) Fields() []ent.Field {
	return []ent.Field{
		field.String("display_name").
			NotEmpty(),
		// IsProduction states a fact about the environment. It selects no behaviour.
		field.Bool("is_production"),
		// WatchMode selects what Rezible does with the environment's events. Watched environments project
		// alerts and deployments, open situations, run investigations and send notices. Passive environments
		// only settle alert windows and update deployments already recorded.
		field.Enum("watch_mode").
			Values("watched", "passive"),
		// ArchivedAt is set when the environment is archived. Historical operational facts still reference it,
		// so queries read archived environments unless filtered to active ones.
		field.Time("archived_at").
			Optional().
			Nillable(),
	}
}

func (Environment) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("aliases", EnvironmentAlias.Type).
			Ref("environment"),
		edge.From("segments", EnvironmentSegment.Type).
			Ref("environment"),
	}
}

// EnvironmentSegment is a part of an environment that runs alongside its other parts, such as a region, cell,
// cluster or single-customer deployment. A segment belongs to one environment for life and has at most one
// parent, in the same environment. Neither changes after creation.
type EnvironmentSegment struct {
	ent.Schema
}

func (EnvironmentSegment) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (EnvironmentSegment) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("environment_id", uuid.UUID{}).
			Immutable(),
		// ParentID is the segment this one is part of, in the same environment; nil for a top-level segment.
		field.UUID("parent_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.String("display_name").
			NotEmpty(),
		// ArchivedAt is set when the segment is archived. Historical operational facts still reference it,
		// so queries read archived segments unless filtered to active ones.
		field.Time("archived_at").
			Optional().
			Nillable(),
	}
}

func (EnvironmentSegment) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("children", EnvironmentSegment.Type).
			Annotations(entsql.OnDelete(entsql.NoAction)).
			From("parent").
			Field("parent_id").
			Unique().
			Immutable(),
		edge.From("aliases", EnvironmentAlias.Type).
			Ref("segment"),
	}
}

func (EnvironmentSegment) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("environment_id"),
		index.Fields("parent_id"),
	}
}

// maxEnvironmentAliasLength bounds an alias value, and a reported value recorded as unresolved.
const maxEnvironmentAliasLength = 255

// EnvironmentAlias is a value tools report and the environment or segment it names. Aliases belong to the
// organization, not to an integration, and are the only reported names an environment or segment has.
type EnvironmentAlias struct {
	ent.Schema
}

func (EnvironmentAlias) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (EnvironmentAlias) Fields() []ent.Field {
	return []ent.Field{
		// EnvironmentID is the environment the alias names, or the environment of the segment it names.
		field.UUID("environment_id", uuid.UUID{}).
			Immutable(),
		// EnvironmentSegmentID is the segment the alias names; nil when it names the environment.
		field.UUID("environment_segment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// Value is normalized with projections.NormalizeString.
		field.String("value").
			NotEmpty().
			MaxLen(maxEnvironmentAliasLength).
			Immutable(),
	}
}

func (EnvironmentAlias) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("segment", EnvironmentSegment.Type).
			Field("environment_segment_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (EnvironmentAlias) Indexes() []ent.Index {
	return []ent.Index{
		// A value names at most one environment in the organization, and at most one segment within an
		// environment.
		index.Fields("tenant_id", "value").
			Unique().
			Annotations(entsql.IndexWhere("environment_segment_id IS NULL")).
			StorageKey("environmentalias_tenant_id_value_environment"),
		index.Fields("environment_id", "value").
			Unique().
			Annotations(entsql.IndexWhere("environment_segment_id IS NOT NULL")).
			StorageKey("environmentalias_environment_id_value_segment"),
		index.Fields("environment_segment_id"),
	}
}

// UnresolvedEnvironmentAlias is a value an integration's events reported that named nothing: as their
// environment, or, with an environment, as a segment inside it. Each integration keeps a bounded number of the
// most recently seen values.
type UnresolvedEnvironmentAlias struct {
	ent.Schema
}

func (UnresolvedEnvironmentAlias) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (UnresolvedEnvironmentAlias) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("integration_id", uuid.UUID{}).
			Immutable(),
		// EnvironmentID is the environment a segment value failed in; nil for an environment value.
		field.UUID("environment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		// Value is normalized with projections.NormalizeString. An environment value is empty when the events
		// reported no usable one: none, one with no letter or digit, or one too long to be an alias.
		field.String("value").
			MaxLen(maxEnvironmentAliasLength).
			Immutable(),
		// Sample is the latest value as reported, trimmed and truncated, for display.
		field.String("sample").
			MaxLen(maxEnvironmentAliasLength),
		field.Int("count").
			Positive(),
		field.Time("last_seen_at"),
	}
}

func (UnresolvedEnvironmentAlias) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("integration", Integration.Type).
			Field("integration_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (UnresolvedEnvironmentAlias) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("integration_id", "value").
			Unique().
			Annotations(entsql.IndexWhere("environment_id IS NULL")).
			StorageKey("unresolvedenvironmentalias_integration_id_value_environment"),
		index.Fields("integration_id", "environment_id", "value").
			Unique().
			Annotations(entsql.IndexWhere("environment_id IS NOT NULL")).
			StorageKey("unresolvedenvironmentalias_integration_id_value_segment"),
		index.Fields("integration_id", "last_seen_at"),
		index.Fields("environment_id"),
	}
}
