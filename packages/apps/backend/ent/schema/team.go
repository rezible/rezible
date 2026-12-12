package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

type Team struct {
	ent.Schema
}

func (Team) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		ArchiveMixin{},
		KnowledgeEntityLinkMixin{},
	}
}

func (Team) Fields() []ent.Field {
	return []ent.Field{
		field.String("slug"),
		field.String("name"),
		field.String("chat_channel_id").Optional(),
		field.String("timezone").Optional(),
	}
}

func (Team) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "slug").
			Unique().
			StorageKey("teams_slug_key"),
	}
}

func (Team) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("users", User.Type).Ref("teams").
			Through("team_memberships", TeamMembership.Type),
		edge.To("oncall_rosters", OncallRoster.Type),
		edge.From("scheduled_meetings", MeetingSchedule.Type).Ref("owning_team"),
		edge.From("document_accesses", DocumentAccess.Type).Ref("team"),
	}
}

type TeamMembership struct {
	ent.Schema
}

func (TeamMembership) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		KnowledgeRelationshipLinkMixin{},
	}
}

func (TeamMembership) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("team_id", uuid.UUID{}),
		field.UUID("user_id", uuid.UUID{}),
		field.Enum("role").
			Values("admin", "member").
			Default("member"),
	}
}

func (TeamMembership) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("team", Team.Type).
			Field("team_id").
			Unique().
			Required(),
		edge.To("user", User.Type).
			Field("user_id").
			Unique().
			Required(),
	}
}

func (TeamMembership) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("team_id", "user_id").Unique(),
	}
}
