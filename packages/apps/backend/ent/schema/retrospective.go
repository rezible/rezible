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

type Retrospective struct {
	ent.Schema
}

func (Retrospective) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

var retrospectiveStates = []string{"draft", "in_review", "closed"}

func (Retrospective) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("incident_id", uuid.UUID{}),
		field.UUID("document_id", uuid.UUID{}),
		field.Enum("state").Values(retrospectiveStates...),
		field.UUID("owner_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Time("closed_at").
			Optional().
			Nillable(),
		field.UUID("closed_by_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.Text("skip_reason").
			Optional().
			Nillable(),
	}
}

func (Retrospective) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("owner", User.Type).
			Field("owner_id").
			Unique(),
		edge.To("closed_by", User.Type).
			Field("closed_by_id").
			Unique(),
		edge.From("incident", Incident.Type).
			Ref("retrospective").
			Field("incident_id").
			Unique().
			Required(),
		edge.From("document", Document.Type).
			Ref("retrospective").
			Field("document_id").
			Unique().
			Required(),
		edge.From("discussion_threads", DiscussionThread.Type).Ref("retrospective"),
		edge.From("reviews", Review.Type).Ref("retrospective"),
	}
}

// Review holds review metadata for a retrospective or system-analysis entry.
type Review struct {
	ent.Schema
}

func (Review) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
	}
}

func (Review) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{
			Checks: map[string]string{
				"review_exactly_one_subject": "num_nonnulls(retrospective_id, analysis_entry_id) = 1",
			},
		},
	}
}

func (Review) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("retrospective_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("analysis_entry_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("comment_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("requester_id", uuid.UUID{}),
		field.UUID("reviewer_id", uuid.UUID{}),
		field.Enum("state").Values("waiting", "request_changes", "approved"),
		field.Text("feedback").
			Optional().
			Nillable(),
		field.Time("message_failed_at").
			Optional().
			Nillable(),
	}
}

func (Review) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "retrospective_id", "reviewer_id").Unique(),
	}
}

func (Review) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("retrospective", Retrospective.Type).
			Field("retrospective_id").
			Unique(),
		edge.To("analysis_entry", SystemAnalysisEntry.Type).
			Field("analysis_entry_id").
			Unique(),
		edge.To("comment", DiscussionComment.Type).
			Field("comment_id").
			Unique(),
		edge.To("requester", User.Type).
			Field("requester_id").
			Unique().
			Required(),
		edge.To("reviewer", User.Type).
			Field("reviewer_id").
			Unique().
			Required(),
	}
}
