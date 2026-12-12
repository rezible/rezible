package schema

import (
	"context"
	"strconv"
	"strings"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/dialect/sql"
	entschema "entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"entgo.io/ent/schema/mixin"
	"github.com/google/uuid"

	gen "github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/intercept"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

var (
	knowledgeEntityCategories = []string{
		"system_function", // What the business needs done, whatever implements it; e.g. capability.
		"system",          // A coherent software or business system, including external ones; e.g. subsystem, external_system.
		"container",       // An independently deployable or runnable unit; e.g. service, worker, database, cache, message_queue, web_app, gateway.
		"component",       // A part inside a container; e.g. module, handler, scheduled_job.
		"infrastructure",  // Where things run or are deployed; e.g. cloud_account, region, kubernetes_cluster, kubernetes_namespace, load_balancer. An environment is not an entity: it is an `environment` property of the infrastructure that belongs to it.
		"code",            // A source artifact; e.g. repository, package, source_file.
		"actor",           // A person or a group of people; e.g. user, team, department, customer_segment, vendor.
		"process",         // A business or operational workflow, or one of its steps; e.g. business_process, operational_process, step.
		"concern",         // A force on the system: risk, hazard, requirement, regulation, target; e.g. system_hazard, risk, regulation, policy, slo.
		"decision",        // A chosen design or operating trade-off; e.g. adr, mitigation_choice.
		"signal",          // A definition that watches something; e.g. alert, synthetic_check, dashboard.
	}

	// Each predicate's family, dependency, roll-up and allowed endpoints live in pkg/knowledgegraph/model.go.
	knowledgeRelationshipPredicates = []string{
		"contains",        // The target is part of the source's structure; e.g. Commerce Core contains checkout.
		"runs_on",         // The source executes or is deployed there; e.g. checkout runs_on prod-use1/commerce.
		"built_from",      // The code produces the source; e.g. checkout built_from checkout-service.
		"owns",            // The actor is accountable for it; e.g. Commerce Team owns checkout.
		"member_of",       // A person belongs to a group (several allowed); e.g. Ava member_of Search Platform.
		"participates_in", // The actor takes part in the workflow; e.g. Commerce Team participates_in Checkout flow.
		"uses",            // People rely on it directly; e.g. Customers uses Customer Web App.
		"supports",        // The workflow needs it; e.g. checkout supports Checkout flow.
		"calls",           // Request and response; e.g. web_app calls public_api_gateway.
		"reads_from",      // The source reads its data; e.g. search_api reads_from elasticsearch_catalog.
		"writes_to",       // The source writes its data; e.g. orders_service writes_to orders_postgres.
		"publishes_to",    // The source sends messages to it; e.g. orders_service publishes_to order_events_queue.
		"consumes_from",   // The source takes messages from it; e.g. fulfilment_worker consumes_from order_events_queue.
		"depends_on",      // The source needs it, and no flow predicate above fits; e.g. checkout depends_on feature_flags.
		"observes",        // The monitor watches it; e.g. "Checkout error rate" observes checkout.
		"constrains",      // A rule or choice limits it; e.g. "Checkout p99 under 800 ms" constrains checkout.
		"addresses",       // The decision responds to the concern; e.g. ADR-12 addresses Duplicate payment capture.
		"mitigates",       // The source reduces the risk; e.g. payments_service mitigates Duplicate payment capture.
	}
)

type KnowledgeEntity struct {
	ent.Schema
}

func (KnowledgeEntity) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
		KnowledgeSubjectStateMixin{},
		MergeRedirectMixin{},
	}
}

func (KnowledgeEntity) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("category").
			Values(knowledgeEntityCategories...).
			Comment("Stable semantic category used by graph queries, generated views, and agent reasoning.").
			Immutable(),
		field.String("kind").
			NotEmpty().
			Comment("Canonical domain type within the entity category.").
			Immutable(),
		field.Bool("parent_is_fallback").
			Default(false).
			Comment("Set when a better-ranked current contains claim was skipped because it would close a cycle, so placement runs again when another parent changes. Only placement writes it."),
	}
}

func (KnowledgeEntity) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("aliases", KnowledgeSubjectAlias.Type).
			Ref("entity"),
		edge.From("linking_attributes", KnowledgeEntityLinkingAttribute.Type).
			Ref("entity"),
		edge.From("source_relationships", KnowledgeRelationship.Type).
			Ref("source_entity"),
		edge.From("target_relationships", KnowledgeRelationship.Type).
			Ref("target_entity"),
		// A survivor with redirects cannot be deleted: setting them null would make the merged rows current.
		edge.To("redirects", KnowledgeEntity.Type).
			Annotations(entsql.OnDelete(entsql.NoAction)).
			From("merged_into").
			Unique().
			Field("merged_into_id"),
	}
}

func (KnowledgeEntity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "category", "kind"),
		index.Fields("tenant_id", "kind", "state_effective_at"),
		index.Fields("tenant_id", "withdrawn_at"),
		index.Fields("tenant_id").
			StorageKey("knowledgeentity_tenant_id_parent_is_fallback").
			Annotations(entsql.IndexWhere("parent_is_fallback")),
	}
}

type KnowledgeEntityLinkingAttribute struct {
	ent.Schema
}

func (KnowledgeEntityLinkingAttribute) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
	}
}

func (KnowledgeEntityLinkingAttribute) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("entity_id", uuid.UUID{}).
			Comment("Changed only when a confirmed match merges two entities."),
		field.String("attribute").
			NotEmpty().
			Immutable(),
		field.String("value").
			NotEmpty().
			Immutable(),
	}
}

func (KnowledgeEntityLinkingAttribute) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("entity", KnowledgeEntity.Type).
			Field("entity_id").
			Unique().
			Required().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (KnowledgeEntityLinkingAttribute) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "attribute", "value").Unique(),
		index.Fields("tenant_id", "entity_id"),
	}
}

type KnowledgeRelationship struct {
	ent.Schema
}

func (KnowledgeRelationship) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"knowledge_relationship_parent_is_contains":  "NOT is_parent OR (predicate = 'contains' AND source_entity_id <> target_entity_id)",
			"knowledge_relationship_redirect_not_parent": "NOT (is_parent AND merged_into_id IS NOT NULL)",
		}},
	}
}

func (KnowledgeRelationship) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		TimestampsMixin{},
		KnowledgeSubjectStateMixin{},
		MergeRedirectMixin{},
	}
}

func (KnowledgeRelationship) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("predicate").
			Values(knowledgeRelationshipPredicates...).
			Comment("Canonical directional meaning from source entity to target entity.").
			Immutable(),
		field.UUID("source_entity_id", uuid.UUID{}).
			Comment("Changed only when a confirmed match merges two entities."),
		field.UUID("target_entity_id", uuid.UUID{}).
			Comment("Changed only when a confirmed match merges two entities."),
		field.Bool("is_parent").
			Default(false).
			Comment("Set on the one current contains relationship chosen as the target's parent; every reader of the tree uses it. Only placement, and a merge clearing it before endpoints move, write it."),
	}
}

func (KnowledgeRelationship) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("source_entity", KnowledgeEntity.Type).
			Field("source_entity_id").
			Unique().
			Required(),
		edge.To("target_entity", KnowledgeEntity.Type).
			Field("target_entity_id").
			Unique().
			Required(),
		edge.From("aliases", KnowledgeSubjectAlias.Type).
			Ref("relationship"),
		// A survivor with redirects cannot be deleted: setting them null would make the merged rows current.
		edge.To("redirects", KnowledgeRelationship.Type).
			Annotations(entsql.OnDelete(entsql.NoAction)).
			From("merged_into").
			Unique().
			Field("merged_into_id"),
	}
}

func (KnowledgeRelationship) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "predicate", "source_entity_id", "target_entity_id").Unique(),
		index.Fields("tenant_id", "source_entity_id"),
		index.Fields("tenant_id", "target_entity_id"),
		index.Fields("tenant_id", "target_entity_id").
			Unique().
			StorageKey("knowledgerelationship_tenant_id_target_entity_id_is_parent").
			Annotations(entsql.IndexWhere("is_parent")),
		index.Fields("tenant_id", "predicate"),
		index.Fields("tenant_id", "withdrawn_at"),
	}
}

type KnowledgeSubjectAlias struct {
	ent.Schema
}

func (KnowledgeSubjectAlias) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"knowledge_subject_alias_exactly_one_subject": "(subject_kind = 'entity' AND entity_id IS NOT NULL AND relationship_id IS NULL) OR (subject_kind = 'relationship' AND relationship_id IS NOT NULL AND entity_id IS NULL)",
			"knowledge_subject_alias_authority_defined":   knowledgeAuthorityDefined(),
		}},
	}
}

func (KnowledgeSubjectAlias) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
		ProviderResourceReferenceMixin{},
	}
}

func (KnowledgeSubjectAlias) Fields() []ent.Field {
	return []ent.Field{
		field.Enum("subject_kind").
			Values("entity", "relationship").
			Immutable(),
		field.UUID("entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("relationship_id", uuid.UUID{}).
			Optional().
			Nillable(),
		field.UUID("merged_by_proposal_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("The confirmed proposal whose merge moved the alias to its current subject."),
		// Stored as its rank, so SQL orders and compares authorities in authority order; the numeric order is
		// significant.
		field.String("authority").
			GoType(schematypes.KnowledgeAuthorityObserved).
			SchemaType(postgresSchemaType("smallint")).
			Comment("The highest authority of the alias's evidence; it only rises. Ranks the alias's fields and parent claims."),
		field.JSON("state", schematypes.KnowledgeAliasState{}).
			Optional().
			SchemaType(schemaTypeJsonB).
			Comment("What this alias's evidence says, field by field, with each field's effective time."),
		field.Time("first_observed_at").
			Optional().
			Nillable(),
		field.Time("last_observed_at").
			Optional().
			Nillable(),
		field.Time("withdrawn_at").
			Optional().
			Nillable().
			Comment("Set when the alias's latest evidence says the subject no longer exists."),
		field.Time("expires_at").
			Optional().
			Nillable().
			Comment("When the latest observation stops holding unless observed again; null never expires."),
	}
}

func (KnowledgeSubjectAlias) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "provider", "provider_namespace", "provider_resource_ref").Unique(),
		index.Fields("tenant_id", "entity_id"),
		index.Fields("tenant_id", "relationship_id"),
	}
}

func (KnowledgeSubjectAlias) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("entity", KnowledgeEntity.Type).
			Field("entity_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("relationship", KnowledgeRelationship.Type).
			Field("relationship_id").
			Unique().
			Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("merged_by_proposal", KnowledgeProposal.Type).
			Field("merged_by_proposal_id").
			Unique(),
		edge.From("evidence", KnowledgeEvidence.Type).
			Ref("subject_alias"),
	}
}

// knowledgeAuthorityDefined is the check that the authority column holds a defined rank.
func knowledgeAuthorityDefined() string {
	ranks := schematypes.KnowledgeAuthorityRanks()
	values := make([]string, len(ranks))
	for i, rank := range ranks {
		values[i] = strconv.Itoa(int(rank))
	}
	return "authority IN (" + strings.Join(values, ", ") + ")"
}

type KnowledgeEvidence struct {
	ent.Schema
}

func (KnowledgeEvidence) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		BaseMixin{},
		TenantMixin{},
		CreatedAtMixin{},
	}
}

func (KnowledgeEvidence) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.UUID{}).
			Immutable().
			Comment("Normalized event that produced this evidence record."),
		field.UUID("subject_alias_id", uuid.UUID{}).
			Immutable().
			Comment("Alias used to resolve a single entity or relationship."),
		field.Enum("kind").
			Immutable().
			Values("observed", "deleted").
			Comment("How this event affects evidence for the assertion: observed and deleted say whether the subject exists."),
		field.String("assertion").
			NotEmpty().
			Immutable().
			Comment("Domain assertion supported by this evidence (eg service_exists, team_owns_service)"),
		field.Time("effective_at").
			Immutable().
			Comment("Domain effective time (may differ from the event occurred_at)"),
		field.JSON("subject_state", schematypes.KnowledgeGraphSubjectState{}).
			SchemaType(schemaTypeJsonB).
			Immutable(),
		field.Enum("state_mode").
			Immutable().
			Values("merge", "replace").
			Default("merge").
			Comment("merge sets the fields stated; replace is a full snapshot that also unsets the properties it omits."),
		field.Time("reobserved_at").
			Optional().
			Nillable().
			Comment("Latest provider statement time repeating this time-bounded observation."),
		field.Time("expires_at").
			Optional().
			Nillable().
			Immutable().
			Comment("Effective time plus the producer's validity: the observation holds until then unless observed again."),
	}
}

func (KnowledgeEvidence) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("event", NormalizedEvent.Type).
			Field("event_id").
			Unique().
			Required().
			Immutable(),
		edge.To("subject_alias", KnowledgeSubjectAlias.Type).
			Field("subject_alias_id").
			Unique().
			Required().
			Immutable(),
	}
}

func (KnowledgeEvidence) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "event_id", "subject_alias_id").Unique(),
		index.Fields("tenant_id", "subject_alias_id", "effective_at"),
		index.Fields("tenant_id", "event_id"),
	}
}

// MergeRedirectMixin is a knowledge subject that a merge can leave as a redirect to its survivor. Queries, eager
// loads included, leave redirects out unless the context comes from gen.IncludeMerged; edge predicates
// (Has...With) still match them. Each schema declares its own redirects edge.
type MergeRedirectMixin struct {
	mixin.Schema
}

func (MergeRedirectMixin) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("merged_into_id", uuid.UUID{}).
			Optional().
			Nillable().
			Comment("Set when a merge leaves the row as a redirect to the one that survived it, which is not itself merged."),
	}
}

func (MergeRedirectMixin) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "merged_into_id"),
	}
}

func (MergeRedirectMixin) Annotations() []entschema.Annotation {
	// A check name only has to be unique within its table, so the mixin's name needs no table prefix.
	return []entschema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"not_merged_into_itself": "merged_into_id <> id",
		}},
	}
}

func (MergeRedirectMixin) Interceptors() []ent.Interceptor {
	return []ent.Interceptor{
		intercept.TraverseFunc(func(ctx context.Context, q intercept.Query) error {
			if !gen.MergedIncluded(ctx) {
				q.WhereP(sql.FieldIsNull("merged_into_id"))
			}
			return nil
		}),
	}
}

// KnowledgeSubjectStateMixin holds a subject's state merged from its aliases, and its observation times.
type KnowledgeSubjectStateMixin struct {
	mixin.Schema
}

func (KnowledgeSubjectStateMixin) Fields() []ent.Field {
	return []ent.Field{
		field.JSON("state", schematypes.KnowledgeGraphSubjectState{}).
			Optional().
			SchemaType(schemaTypeJsonB).
			Comment("Display name, description and properties, merged key by key from the live aliases."),
		field.JSON("state_sources", schematypes.KnowledgeStateSources{}).
			Optional().
			SchemaType(schemaTypeJsonB).
			Comment("For each field of the state, the alias that supplied it and its effective time."),
		field.Time("state_effective_at").
			Optional().
			Nillable().
			Comment("Latest effective time among the state's fields. For event entities this is when the event happened, as currently known: projections set an event's evidence effective time to the event's own time."),
		field.Time("last_observed_at").
			Optional().
			Nillable(),
		field.Time("withdrawn_at").
			Optional().
			Nillable().
			Comment("Set when the subject has aliases and all are withdrawn. Default reads exclude withdrawn subjects."),
		field.Time("expires_at").
			Optional().
			Nillable().
			Comment("When the subject goes stale; null when any live alias never expires."),
	}
}
