package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	entschema "entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/annotations"
)

type Incident struct {
	ent.Schema
}

func (Incident) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
		ArchiveMixin{},
		// The provider reference identifies an incident observed through a provider. A declared incident has none.
		ProviderResourceReferenceMixin{Optional: true},
	}
}

func (Incident) Fields() []ent.Field {
	return []ent.Field{
		field.Int("number").
			Positive().
			Immutable(),
		field.String("title"),
		field.UUID("severity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("type_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.String("summary").Optional(),
		field.String("chat_channel_id").Optional(),
		// The message in the response channel that shows the incident's details.
		field.String("chat_details_message_id").Optional(),
		field.Time("opened_at").Default(time.Now),
		field.Enum("response_state").
			Values("started", "mitigated", "resolved").
			Default("started"),
		field.Time("resolved_at").
			Optional().
			Nillable(),
		// The provider's time of the latest observation recorded for an observed incident. An observation at or
		// before it is stale. A declared incident has none.
		field.Time("provider_observed_at").
			Optional().
			Nillable(),
		// The user who declared the incident in Rezible, for attribution, channel invites and the default
		// retrospective owner. The provider reference, not the declarer, tells an observed incident apart.
		field.UUID("declared_by_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("system_analysis_id", uuid.UUID{}).
			Immutable().
			Comment("Its analysis, created with it: its actions and timeline, which its retrospective reads"),
	}
}

func (Incident) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "number").
			Unique().
			StorageKey("incidents_number_key"),
		index.Fields("tenant_id", "provider", "provider_namespace", "provider_resource_ref").
			Unique().
			Annotations(entsql.IndexWhere("provider IS NOT NULL")),
		// A chat channel is the response channel of one incident.
		index.Fields("tenant_id", "chat_channel_id").
			Unique().
			Annotations(entsql.IndexWhere("chat_channel_id IS NOT NULL")),
	}
}

func (Incident) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("severity", IncidentSeverity.Type).
			Field("severity_id").
			Unique(),
		edge.To("type", IncidentType.Type).
			Field("type_id").
			Unique(),
		edge.To("declared_by", User.Type).
			Field("declared_by_id").
			Unique(),
		edge.From("system_analysis", SystemAnalysis.Type).
			Ref("incident").
			Field("system_analysis_id").
			Unique().
			Required().
			Immutable(),
		edge.From("changes", IncidentChange.Type).Ref("incident"),
		edge.To("milestones", IncidentMilestone.Type),
		edge.To("retrospective", Retrospective.Type).Unique(),
		edge.From("role_assignments", IncidentRoleAssignment.Type).Ref("incident"),
		edge.To("linked_incidents", Incident.Type).Through("incident_links", IncidentLink.Type),
		edge.To("situations", Situation.Type),
		edge.To("field_selections", IncidentFieldOption.Type),
		edge.To("tag_assignments", IncidentTag.Type),
		edge.From("impacts", IncidentImpact.Type).Ref("incident"),
		edge.To("debriefs", IncidentDebrief.Type),
		edge.From("video_conferences", VideoConference.Type).Ref("incident"),
	}
}

// IncidentChange links an incident to a runtime change or a proposed change, as a candidate cause, a
// contributing cause or a fix. A fix linked to a runtime change is applied; one linked to a proposal is planned.
type IncidentChange struct {
	ent.Schema
}

func (IncidentChange) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (IncidentChange) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("incident_id", uuid.UUID{}).Immutable(),
		field.Enum("role").Values("candidate", "contributing", "fix"),
		field.UUID("change_point_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.UUID("change_proposal_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.Text("note").Optional(),
	}
}

func (IncidentChange) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"incident_change_exactly_one_change": "num_nonnulls(change_point_id, change_proposal_id) = 1",
		}},
	}
}

func (IncidentChange) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("incident", Incident.Type).
			Field("incident_id").
			Unique().
			Required().
			Immutable(),
		edge.To("change_point", ChangePoint.Type).
			Field("change_point_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("change_proposal", ChangeProposal.Type).
			Field("change_proposal_id").
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (IncidentChange) Indexes() []ent.Index {
	return []ent.Index{
		// A change is linked to an incident once, in one role.
		index.Fields("incident_id", "change_point_id").
			Unique().
			Annotations(entsql.IndexWhere("change_point_id IS NOT NULL")),
		index.Fields("incident_id", "change_proposal_id").
			Unique().
			Annotations(entsql.IndexWhere("change_proposal_id IS NOT NULL")),
		index.Fields("tenant_id", "change_point_id"),
	}
}

type IncidentLink struct {
	ent.Schema
}

func (IncidentLink) Mixin() []ent.Mixin {
	return []ent.Mixin{
		BaseMixin{},
		TenantMixin{},
	}
}

func (IncidentLink) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("incident_id", uuid.UUID{}),
		field.UUID("linked_incident_id", uuid.UUID{}),
		field.Enum("link_type").Values("parent", "child", "similar"),
		field.String("description").Optional(),
	}
}

func (IncidentLink) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("incident", Incident.Type).
			Field("incident_id").
			Unique().
			Required(),
		edge.To("linked_incident", Incident.Type).
			Field("linked_incident_id").
			Unique().
			Required(),
	}
}

type IncidentImpact struct {
	ent.Schema
}

func (IncidentImpact) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (IncidentImpact) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("incident_id", uuid.UUID{}),
		field.UUID("knowledge_entity_id", uuid.UUID{}),
		field.String("source").Optional(),
		field.Text("note").Optional(),
	}
}

func (IncidentImpact) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("incident", Incident.Type).
			Field("incident_id").
			Unique().
			Required(),
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Field("knowledge_entity_id").
			Unique().
			Required().
			Annotations(annotations.EntityMergeDeletesDuplicateRows()),
	}
}

func (IncidentImpact) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "incident_id", "knowledge_entity_id").Unique(),
		index.Fields("tenant_id", "knowledge_entity_id"),
	}
}

type IncidentMilestone struct {
	ent.Schema
}

func (IncidentMilestone) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

var incidentMilestoneKinds = []string{"impact", "detection", "investigation", "mitigation", "resolution"}

func (IncidentMilestone) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("incident_id", uuid.UUID{}),
		field.UUID("user_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Enum("kind").Values(incidentMilestoneKinds...),
		field.Time("timestamp"),
		field.String("description").Optional(),
		field.String("source").Optional(),
		field.JSON("metadata", map[string]string{}).Optional(),
	}
}

func (IncidentMilestone) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("incident", Incident.Type).
			Ref("milestones").
			Field("incident_id").
			Unique().
			Required(),
		edge.From("user", User.Type).
			Ref("incident_milestones").
			Field("user_id").
			Unique(),
	}
}
