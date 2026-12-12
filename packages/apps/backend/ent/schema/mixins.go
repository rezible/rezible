package schema

import (
	"context"
	"fmt"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"entgo.io/ent/schema/mixin"
	"github.com/google/uuid"

	gen "github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/hook"
	"github.com/rezible/rezible/ent/intercept"
	"github.com/rezible/rezible/ent/privacy"
	"github.com/rezible/rezible/ent/schema/rules"
)

func postgresSchemaType(schemaType string) map[string]string {
	return map[string]string{dialect.Postgres: schemaType}
}

var schemaTypeJsonB = postgresSchemaType("jsonb")

type BaseMixin struct {
	mixin.Schema
}

func (BaseMixin) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Schema("rezible"),
	}
}

func (BaseMixin) Policy() ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			rules.DenyIfNoAccessScope(),
			rules.AllowIfSystemRole(),
		},
		Mutation: privacy.MutationPolicy{
			rules.DenyIfNoAccessScope(),
			rules.DenyIfAnonymous(),
		},
	}
}

// IDMixin defines a UUID primary key that defaults to a time-ordered UUIDv7.
type IDMixin struct {
	mixin.Schema
}

func (IDMixin) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(func() uuid.UUID {
			return uuid.Must(uuid.NewV7())
		}),
	}
}

type TenantMixin struct {
	mixin.Schema
}

func (TenantMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Int("tenant_id").Immutable(),
	}
}

func (TenantMixin) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id"),
	}
}

// Edges cascades the deletion of a tenant to every row that names it, so deleting a tenant deletes its data.
func (TenantMixin) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("tenant", Tenant.Type).
			Field("tenant_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (TenantMixin) Policy() ent.Policy {
	return rules.FilterTenantRule()
}

type TimestampsMixin struct {
	mixin.Schema
}

func (TimestampsMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Time("created_at").Default(time.Now),
		field.Time("updated_at").
			Default(time.Now).
			UpdateDefault(time.Now),
	}
}

type CreatedAtMixin struct {
	mixin.Schema
}

func (CreatedAtMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Time("created_at").
			Default(time.Now).
			Immutable(),
	}
}

type FingerprintMixin struct {
	mixin.Schema
}

func (FingerprintMixin) Fields() []ent.Field {
	return []ent.Field{
		field.String("fingerprint").
			MinLen(64).
			MaxLen(64).
			Immutable(),
	}
}

// ProviderResourceReferenceMixin holds the provider's reference to the resource a row is about. With Optional, a
// row may have no reference, but never part of one.
type ProviderResourceReferenceMixin struct {
	mixin.Schema
	Optional bool
}

func (m ProviderResourceReferenceMixin) Fields() []ent.Field {
	provider := field.String("provider").NotEmpty().Immutable()
	namespace := field.String("provider_namespace").Immutable()
	resourceRef := field.String("provider_resource_ref").NotEmpty().Immutable()
	if m.Optional {
		provider.Optional().Nillable()
		namespace.Optional().Nillable()
		resourceRef.Optional().Nillable()
	}
	return []ent.Field{provider, namespace, resourceRef}
}

func (m ProviderResourceReferenceMixin) Annotations() []schema.Annotation {
	if !m.Optional {
		return nil
	}
	// A check name only has to be unique within its table, so the mixin's name needs no table prefix.
	return []schema.Annotation{
		entsql.Annotation{Checks: map[string]string{
			"provider_reference_all_or_none": "num_nulls(provider, provider_namespace, provider_resource_ref) IN (0, 3)",
		}},
	}
}

// ArchiveMixin implements the soft delete pattern for schemas.
type ArchiveMixin struct {
	mixin.Schema
}

func (ArchiveMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Time("archive_time").
			Optional().
			Nillable(),
	}
}

func (d ArchiveMixin) Interceptors() []ent.Interceptor {
	return []ent.Interceptor{
		intercept.TraverseFunc(func(ctx context.Context, q intercept.Query) error {
			// Skip archive, means include archived entities.
			if gen.ArchivedIncluded(ctx) {
				return nil
			}
			d.P(q)
			return nil
		}),
	}
}

func (d ArchiveMixin) Hooks() []ent.Hook {
	type ArchiveableMutation interface {
		SetOp(ent.Op)
		Client() *gen.Client
		SetArchiveTime(time.Time)
		WhereP(...func(*sql.Selector))
	}
	return []ent.Hook{
		hook.On(
			func(next ent.Mutator) ent.Mutator {
				return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
					if gen.ArchivedIncluded(ctx) {
						return next.Mutate(ctx, m)
					}
					mx, ok := m.(ArchiveableMutation)
					if !ok {
						return nil, fmt.Errorf("unexpected mutation type %T (not archivable)", m)
					}
					d.P(mx)
					mx.SetOp(ent.OpUpdate)
					mx.SetArchiveTime(time.Now())
					return mx.Client().Mutate(ctx, m)
				})
			},
			ent.OpDeleteOne|ent.OpDelete,
		),
	}
}

func (d ArchiveMixin) P(w interface{ WhereP(...func(*sql.Selector)) }) {
	w.WhereP(
		sql.FieldIsNull(d.Fields()[0].Descriptor().Name),
	)
}

type KnowledgeEntityLinkMixin struct {
	mixin.Schema
}

func (i KnowledgeEntityLinkMixin) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("knowledge_entity_id", uuid.UUID{}).
			Optional().
			Nillable(),
	}
}

func (i KnowledgeEntityLinkMixin) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("knowledge_entity", KnowledgeEntity.Type).
			Field("knowledge_entity_id").
			Unique(),
	}
}

func (i KnowledgeEntityLinkMixin) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "knowledge_entity_id").Unique(),
	}
}

type KnowledgeRelationshipLinkMixin struct {
	mixin.Schema
}

func (i KnowledgeRelationshipLinkMixin) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("knowledge_relationship_id", uuid.UUID{}).
			Optional().
			Nillable(),
	}
}

func (i KnowledgeRelationshipLinkMixin) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("knowledge_relationship", KnowledgeRelationship.Type).
			Field("knowledge_relationship_id").
			Unique(),
	}
}

func (i KnowledgeRelationshipLinkMixin) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "knowledge_relationship_id").Unique(),
	}
}
