package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

// ChangeProposal is a proposed change before rollout, such as a pull request, projected from normalized
// code_change events of one identity. Its state is the latest event's. Each distinct pair of base and head
// revisions it had is an immutable ChangeProposalRevision.
type ChangeProposal struct {
	ent.Schema
}

func (ChangeProposal) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
		ProviderResourceReferenceMixin{},
	}
}

func (ChangeProposal) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("kind").
			Values("pull_request").
			Immutable(),
		field.UUID("latest_event_id", uuid.UUID{}).
			Comment("The event the state is from: the latest by occurred_at, then event ID."),
		field.Time("occurred_at").
			Comment("When the source reported the latest event's state."),
		field.Enum("state").
			Values("open", "merged", "closed"),
		field.Bool("is_draft").
			Default(false),
		field.Int("number").
			Optional().
			Comment("The proposal's number at its source, such as a pull request number; 0 when it has none."),
		field.String("title"),
		field.String("author").
			Optional(),
		field.UUID("repo_entity_id", uuid.UUID{}).
			Comment("The repository the proposal changes."),
		field.String("base_ref"),
		field.String("base_sha"),
		field.String("head_ref"),
		field.String("head_sha"),
		field.Bool("into_default_branch").
			Default(false).
			Comment("Whether the base ref is the repository's default branch."),
		field.String("merge_commit_sha").
			Optional().
			Nillable().
			Comment("The lower-case commit a merge produced; set only when merged."),
		field.Time("merged_at").
			Optional().
			Nillable(),
		field.String("external_url").
			Optional().
			Nillable(),
	}
}

func (ChangeProposal) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"change_proposal_merged_has_merge": "(state = 'merged') = (merged_at IS NOT NULL AND merge_commit_sha IS NOT NULL)",
		}},
	}
}

func (ChangeProposal) Edges() []ent.Edge {
	return []ent.Edge{
		// A proposal records its latest event, so it goes with it.
		edge.To("latest_event", NormalizedEvent.Type).
			Field("latest_event_id").
			Required().
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("repo_entity", KnowledgeEntity.Type).
			Field("repo_entity_id").
			Required().
			Unique().
			Annotations(entsql.OnDelete(entsql.NoAction)),
		edge.From("revisions", ChangeProposalRevision.Type).
			Ref("change_proposal"),
		edge.From("change_links", ChangeLink.Type).
			Ref("change_proposal"),
	}
}

func (ChangeProposal) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "kind", "provider", "provider_namespace", "provider_resource_ref").
			Unique(),
		index.Fields("tenant_id", "repo_entity_id", "merge_commit_sha"),
		index.Fields("tenant_id", "repo_entity_id", "merged_at"),
	}
}

// ChangeProposalRevision is one distinct pair of base and head revisions a proposal had, recorded once and never
// changed, with the files it changes and the repository evidence of the event that introduced it.
type ChangeProposalRevision struct {
	ent.Schema
}

func (ChangeProposalRevision) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (ChangeProposalRevision) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("change_proposal_id", uuid.UUID{}).
			Immutable(),
		field.String("base_sha").
			Immutable(),
		field.String("head_sha").
			Immutable(),
		field.JSON("changed_files_summary", schematypes.ChangedFilesSummary{}).
			Immutable(),
		field.Time("recorded_at").
			Immutable().
			Comment("When the source reported the state of the event that introduced the revision."),
		field.UUID("repository_evidence_id", uuid.UUID{}).
			Immutable().
			Comment("The change_repository evidence of the event that introduced the revision: what to cite."),
	}
}

func (ChangeProposalRevision) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("change_proposal", ChangeProposal.Type).
			Field("change_proposal_id").
			Required().
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("repository_evidence", KnowledgeEvidence.Type).
			Field("repository_evidence_id").
			Required().
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (ChangeProposalRevision) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("change_proposal_id", "base_sha", "head_sha").
			Unique(),
	}
}

// ChangeLink records that a runtime change includes a proposal, and how that was matched.
type ChangeLink struct {
	ent.Schema
}

func (ChangeLink) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (ChangeLink) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("change_point_id", uuid.UUID{}).
			Immutable(),
		field.UUID("change_proposal_id", uuid.UUID{}).
			Immutable(),
		field.Enum("match_method").
			Values("compare_range", "exact_sha", "window_fallback"),
	}
}

func (ChangeLink) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("change_point", ChangePoint.Type).
			Field("change_point_id").
			Required().
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("change_proposal", ChangeProposal.Type).
			Field("change_proposal_id").
			Required().
			Unique().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (ChangeLink) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("change_point_id", "change_proposal_id").
			Unique(),
	}
}
