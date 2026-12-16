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

// EntityHealthProfile is the health objectives a knowledge entity declares in one environment. Every effective edit
// and every enablement change increments its version, which starts a fresh schedule and leaves earlier versions'
// assessments as history only. A profile is never deleted: a merge that finds the survivor already configured in the
// environment retires it.
type EntityHealthProfile struct {
	ent.Schema
}

func (EntityHealthProfile) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (EntityHealthProfile) Fields() []ent.Field {
	return []ent.Field{
		// An entity merge re-points it.
		field.UUID("knowledge_entity_id", uuid.UUID{}),
		field.UUID("environment_id", uuid.UUID{}).Immutable(),
		// An enabled profile polls its checks. Only a profile in a watched environment with valid bindings is
		// enabled.
		field.Bool("enabled").Default(false),
		field.Int("version").Positive(),
		// The anchor of the checks' poll schedule: when the current version was enabled. Nil while disabled.
		field.Time("activated_at").
			Optional().
			Nillable(),
		// Set when a merge retires the profile in favour of the survivor's profile in the same environment.
		field.Time("retired_at").
			Optional().
			Nillable(),
	}
}

func (EntityHealthProfile) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Field("knowledge_entity_id").
			Unique().
			Required().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("environment", Environment.Type).
			Field("environment_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.From("checks", EntityHealthCheck.Type).Ref("profile"),
	}
}

func (EntityHealthProfile) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"entity_health_profile_enabled_activated": "enabled = (activated_at IS NOT NULL)",
			"entity_health_profile_retired_disabled":  "retired_at IS NULL OR NOT enabled",
		}},
	}
}

func (EntityHealthProfile) Indexes() []ent.Index {
	return []ent.Index{
		// An entity has at most one profile in an environment, besides those a merge retired.
		index.Fields("tenant_id", "knowledge_entity_id", "environment_id").
			Unique().
			Annotations(entsql.IndexWhere("retired_at IS NULL")),
		index.Fields("environment_id"),
	}
}

// EntityHealthCheck is one objective of a profile, with the read binding a manager verified and confirmed, and the
// state of its polling. A check removed from its profile keeps its row, so its assessments stay interpretable.
type EntityHealthCheck struct {
	ent.Schema
}

func (EntityHealthCheck) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (EntityHealthCheck) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("profile_id", uuid.UUID{}).Immutable(),
		field.String("name").NotEmpty(),
		// The responsibility the check declares the entity meets.
		field.Text("responsibility").Optional(),
		// A segment of the profile's environment the check's read is confined to; nil for the whole environment.
		field.UUID("environment_segment_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Enum("kind").
			GoType(schematypes.EntityHealthCheckKind("")),
		field.JSON("config", schematypes.EntityHealthCheckConfig{}).
			SchemaType(schemaTypeJsonB),
		// The installation the configuration reads. Deleting the installation clears it, which invalidates the
		// binding for good: a new installation needs fresh verification and confirmation.
		field.UUID("integration_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.JSON("attribution", schematypes.EntityHealthAttribution{}).
			SchemaType(schemaTypeJsonB),
		// invalidated_at and invalidation mark a binding known to be invalid. The check reads nothing, and its
		// evidence is not current, until it is verified and confirmed again.
		field.Time("invalidated_at").
			Optional().
			Nillable(),
		field.Enum("invalidation").
			GoType(schematypes.EntityHealthBindingInvalidation("")).
			Optional().
			Nillable(),
		// When the check's next poll is due; nil while its profile is disabled or its binding is invalid.
		field.Time("next_due_at").
			Optional().
			Nillable(),
		// claim_token and claim_expires_at are the live claim of the one poll allowed to read the check and record
		// its assessment. Every version change and invalidation revokes it.
		field.UUID("claim_token", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Time("claim_expires_at").
			Optional().
			Nillable(),
		// Set when a save removes the check from its profile.
		field.Time("removed_at").
			Optional().
			Nillable(),
	}
}

func (EntityHealthCheck) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("profile", EntityHealthProfile.Type).
			Field("profile_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("environment_segment", EnvironmentSegment.Type).
			Field("environment_segment_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("integration", Integration.Type).
			Field("integration_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.SetNull)),
	}
}

func (EntityHealthCheck) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"entity_health_check_claim":        "(claim_token IS NULL) = (claim_expires_at IS NULL)",
			"entity_health_check_invalidation": "(invalidated_at IS NULL) = (invalidation IS NULL)",
		}},
	}
}

func (EntityHealthCheck) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("profile_id"),
		// Live claims are counted per installation.
		index.Fields("integration_id", "claim_expires_at"),
		index.Fields("environment_segment_id"),
	}
}

// EntityHealthAssessment is the immutable decision on one window of one check: the rule as it was, the subject and
// scope it was about, the evidence, the verdict and its reasons. Expiry and later edits change only the status
// derived from it.
type EntityHealthAssessment struct {
	ent.Schema
}

func (EntityHealthAssessment) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (EntityHealthAssessment) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("profile_id", uuid.UUID{}).Immutable(),
		field.Int("profile_version").
			Positive().
			Immutable(),
		field.UUID("check_id", uuid.UUID{}).Immutable(),
		// The entity the profile named when the assessment was recorded. It is a snapshot, not a reference: a
		// merge leaves it naming the original subject.
		field.UUID("subject_entity_id", uuid.UUID{}).Immutable(),
		field.UUID("environment_id", uuid.UUID{}).Immutable(),
		field.UUID("environment_segment_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.Enum("kind").
			GoType(schematypes.EntityHealthCheckKind("")).
			Immutable(),
		// The check's configuration when it was judged.
		field.JSON("config", schematypes.EntityHealthCheckConfig{}).
			SchemaType(schemaTypeJsonB).
			Immutable(),
		field.Enum("verdict").
			GoType(schematypes.EntityHealthVerdict("")).
			Immutable(),
		field.JSON("reasons", []schematypes.EntityHealthReason{}).
			SchemaType(schemaTypeJsonB).
			Immutable(),
		field.Bool("sufficient").Immutable(),
		field.JSON("evidence", schematypes.EntityHealthEvidence{}).
			SchemaType(schemaTypeJsonB).
			Immutable(),
		field.Time("evidence_at").Immutable(),
		field.Time("recorded_at").Immutable(),
		field.Time("valid_until").Immutable(),
		// The provider read of the window's range, with its queries; nil when no read was sent.
		field.UUID("provider_read_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
	}
}

func (EntityHealthAssessment) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("profile", EntityHealthProfile.Type).
			Field("profile_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.To("check", EntityHealthCheck.Type).
			Field("check_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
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
		edge.To("provider_read", ProviderRead.Type).
			Field("provider_read_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.NoAction)),
	}
}

func (EntityHealthAssessment) Indexes() []ent.Index {
	return []ent.Index{
		// At most one assessment per check, version and window.
		index.Fields("tenant_id", "profile_id", "profile_version", "check_id", "evidence_at").
			Unique(),
		// A check's latest and historical assessments.
		index.Fields("check_id", "evidence_at"),
		index.Fields("profile_id", "evidence_at"),
		// Retention prunes assessments by age, and keeps the provider reads they refer to.
		index.Fields("recorded_at"),
		index.Fields("provider_read_id"),
	}
}
