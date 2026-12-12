package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// User holds the schema definition for the User entity.
type User struct {
	ent.Schema
}

func (User) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		KnowledgeEntityLinkMixin{},
	}
}

// Fields of the User.
func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("email"),
		field.String("name").Default(""),
		field.String("chat_id").Optional(),
		field.String("timezone").Optional(),
		field.String("auth_provider_id").Optional(),
		field.Enum("role").
			Values("admin", "member").
			Default("member"),
		// deactivated_at offboards the user: their sessions and agent access tokens are rejected. User rows are
		// never deleted.
		field.Time("deactivated_at").
			Optional().
			Nillable(),
	}
}

// Edges of the User.
func (User) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("teams", Team.Type).
			Through("team_memberships", TeamMembership.Type),

		edge.To("watched_oncall_rosters", OncallRoster.Type),

		edge.From("oncall_schedules", OncallScheduleParticipant.Type).Ref("user"),
		edge.From("oncall_shifts", OncallShift.Type).Ref("user"),

		edge.From("event_annotations", EventAnnotation.Type).Ref("creator"),

		edge.From("integration_oauth_states", IntegrationUserInstallState.Type).Ref("user"),

		edge.To("incident_milestones", IncidentMilestone.Type),

		edge.To("incident_debriefs", IncidentDebrief.Type),

		edge.From("review_requests", Review.Type).Ref("requester"),
		edge.From("review_responses", Review.Type).Ref("reviewer"),

		edge.From("discussion_threads", DiscussionThread.Type).Ref("user"),
		edge.From("discussion_comments", DiscussionComment.Type).Ref("user"),

		edge.From("document_accesses", DocumentAccess.Type).Ref("user"),
	}
}

func (User) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "auth_provider_id").Unique(),
		index.Fields("tenant_id", "email").Unique(),
	}
}
