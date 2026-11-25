package rez

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/firebase/genkit/go/ai"
	aix "github.com/firebase/genkit/go/ai/exp"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/texm/prosemirror-go"
	"golang.org/x/oauth2"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/user"

	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/ent/incidentmilestone"
	ifvl "github.com/rezible/rezible/ent/investigationfindingversionlink"
	ihv "github.com/rezible/rezible/ent/investigationhypothesisversion"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	"github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/review"
	"github.com/rezible/rezible/ent/situation"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/ent/task"
)

type (
	// LifecycleService runs until it is shut down or fails. Run closes ready
	// exactly once after the service can accept work.
	LifecycleService interface {
		Run(context.Context, chan<- struct{}) error
		Shutdown(context.Context) error
	}

	// ShutdownSignal reports that the application has started shutting down.
	ShutdownSignal interface {
		// Context is cancelled when shutdown starts, before any lifecycle service is stopped.
		Context() context.Context
	}

	LifecycleServiceProvider interface {
		LifecycleService() LifecycleService
	}
)

type (
	Database interface {
		Client(context.Context) *ent.Client
		WithTx(context.Context, func(context.Context, *ent.Client) error, ...ent.TxOption) error
		AcquireTxLocks(context.Context, string, ...string) error
		IsTransientError(error) bool
		IsConstraintError(error) (string, bool)
		Shutdown() error
	}
)

type (
	// Clock is the source of processing time for decisions that depend on it.
	Clock interface {
		Now() time.Time
	}
)

type (
	MessageEvent interface {
		MessageName() string
	}

	MessageEventHandler interface {
		HandlerName() string
		NewEvent() any
		Handle(context.Context, any) error
	}

	MessageEventScopes []string

	MessageEventSubscriptionOpts struct {
		Scopes MessageEventScopes
	}

	MessageQueue interface {
		Publish(context.Context, any) error
		PublishLive(context.Context, any) error
		Subscribe(context.Context, *MessageEventSubscriptionOpts, ...MessageEventHandler) error
	}
)

type (
	JobService interface {
		Insert(context.Context, river.JobArgs, *river.InsertOpts) (*rivertype.JobInsertResult, error)
		InsertMany(context.Context, []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
		Cancel(context.Context, int64) error
		// DeleteTenantJobs asks the tenant's running jobs to cancel and deletes its others, in the transaction in
		// ctx.
		DeleteTenantJobs(ctx context.Context, tenantID int) (cancelled int, deleted int, deleteErr error)
	}
)

type ProviderResourceRef struct {
	Provider          string `json:"provider"`
	ProviderNamespace string `json:"provider_namespace"`
	ResourceRef       string `json:"resource_ref"`
}

func (ref ProviderResourceRef) Validate() error {
	if strings.TrimSpace(ref.Provider) == "" {
		return fmt.Errorf("provider is required")
	}
	if strings.TrimSpace(ref.ResourceRef) == "" {
		return fmt.Errorf("resource_ref is required")
	}
	if ref.Provider != "rezible" && strings.TrimSpace(ref.ProviderNamespace) == "" {
		return fmt.Errorf("provider_namespace is required for provider %q", ref.Provider)
	}
	return nil
}

type (
	// KnowledgeEntityLinkingAttributes contains stable, provider-independent values that
	// may identify the same knowledge entity across provider aliases.
	KnowledgeEntityLinkingAttributes interface {
		Values() map[string]string
	}

	KnowledgeEntityRef struct {
		Category            kne.Category
		Kind                string
		ProviderResourceRef ProviderResourceRef
		LinkingAttributes   KnowledgeEntityLinkingAttributes
	}

	KnowledgeRelationshipRef struct {
		Predicate           knr.Predicate
		ProviderResourceRef ProviderResourceRef
		Source              KnowledgeEntityRef
		Target              KnowledgeEntityRef
	}

	KnowledgeSubjectRef struct {
		Entity       *KnowledgeEntityRef
		Relationship *KnowledgeRelationshipRef
	}

	KnowledgeSubjectState = schematypes.KnowledgeGraphSubjectState

	KnowledgeEvidenceRef struct {
		Kind         ke.Kind
		Assertion    string
		EffectiveAt  time.Time
		Subject      KnowledgeSubjectRef
		SubjectState KnowledgeSubjectState
		// Authority is required: declared when the source is a system of record for the subject, observed when
		// it mentions the subject while reporting something else. The subject's alias takes the highest
		// authority of its evidence.
		Authority schematypes.KnowledgeAuthority
		// StateMode is merge (the default) or replace: a full snapshot that unsets the properties it omits.
		StateMode ke.StateMode
		// ValidFor, when set, is how long the observation holds unless observed again. Only periodic snapshot
		// sources set it.
		ValidFor time.Duration
	}

	KnowledgeGraphIngestionService interface {
		IngestEvidence(context.Context, *ent.NormalizedEvent, ...KnowledgeEvidenceRef) error
		// ReobserveEvidence refreshes repeatable evidence for an already-projected event. It must run inside
		// the caller's transaction under the event's projection lock, before any identity locks are acquired.
		ReobserveEvidence(ctx context.Context, eventID uuid.UUID, at time.Time) error
		ResolveInternalSubject(context.Context, KnowledgeSubjectRef) (*ent.KnowledgeSubjectAlias, error)
		// MergeEntities merges the two entities holding a proposal's values into the older one, in the caller's
		// transaction when there is one. It refuses, with ErrConflict, entities that are not services or
		// repositories of one kind.
		MergeEntities(context.Context, MergeEntitiesParams) (*MergeEntitiesResult, error)
	}

	MergeEntitiesParams struct {
		// ProposalID is the proposal being confirmed. Each moved alias is marked with it.
		ProposalID uuid.UUID
		// EntityIDs are the two entities the caller found holding the proposal's values.
		EntityIDs [2]uuid.UUID
	}

	MergeEntitiesResult struct {
		// SurvivorID is the entity that holds both values.
		SurvivorID uuid.UUID
		// Merged is false when the values were already on one entity, so nothing was merged.
		Merged bool
	}
)

type (
	ListKnowledgeEntitiesParams struct {
		// ListParams.Search keeps entities whose display name or a linking value contains it, ignoring case.
		ent.ListParams
		Predicates []predicate.KnowledgeEntity
		// Categories, when set, limits the entities to these categories.
		Categories []kne.Category
		// LinkingAttribute, when set, limits the entities to those holding that linking attribute, and
		// LinkingValueContains, when also set, to those whose value contains it.
		LinkingAttribute, LinkingValueContains string
		// WithLinkingAttributes loads each entity's linking attributes.
		WithLinkingAttributes bool
		// IncludeWithdrawn also lists withdrawn entities.
		IncludeWithdrawn bool
	}

	// KnowledgeEntityExpand names what GetEntity loads beyond the entity and its aliases.
	KnowledgeEntityExpand struct {
		// AliasEvidence loads every evidence row on each alias. SummarizeEvidence is cheaper when only counts
		// and the latest evidence are needed.
		AliasEvidence     bool
		LinkingAttributes bool
	}

	ListKnowledgeRelationshipsParams struct {
		ent.ListParams
		Predicates []predicate.KnowledgeRelationship
		// EntityID lists the entity's relationships in either direction.
		EntityID uuid.UUID
		// NewestEvidenceFirst orders by the effective time of each relationship's latest evidence, then ID,
		// instead of by ID.
		NewestEvidenceFirst bool
		Expand              KnowledgeRelationshipExpand
		// IncludeWithdrawn also lists withdrawn relationships, and those with a withdrawn endpoint.
		IncludeWithdrawn bool
	}

	// KnowledgeRelationshipExpand names what ListRelationships loads beyond the relationships and their aliases.
	KnowledgeRelationshipExpand struct {
		Endpoints bool
	}

	// KnowledgeEvidenceExpand names what GetEvidence loads beyond the evidence and its alias.
	KnowledgeEvidenceExpand struct {
		// Subject loads the alias's entity, or its relationship and the relationship's endpoints.
		Subject bool
	}

	SummarizeKnowledgeEvidenceParams struct {
		ent.ListParams
		// EntityID summarizes the evidence on the entity and on its relationships. The entity must exist.
		EntityID uuid.UUID
		AliasIDs []uuid.UUID
		// Start and End bound effective time. A zero time leaves that side unbounded.
		Start, End time.Time
		// ByAssertion summarizes each assertion on an alias separately.
		ByAssertion bool
		Expand      KnowledgeEvidenceSummaryExpand
	}

	// KnowledgeEvidenceSummaryExpand names what SummarizeEvidence loads beyond the summaries.
	KnowledgeEvidenceSummaryExpand struct {
		// Alias loads each summary's alias, and a relationship alias's relationship and its endpoints.
		Alias bool
	}

	// KnowledgeEvidenceSummary describes the evidence recorded against one alias, or one alias and assertion.
	KnowledgeEvidenceSummary struct {
		SubjectAliasID uuid.UUID
		// Alias is loaded when asked for.
		Alias *ent.KnowledgeSubjectAlias
		// Assertion is set when summarizing by assertion.
		Assertion   string
		Count       int
		EarliestAt  time.Time
		LatestAt    time.Time
		LatestID    uuid.UUID
		LatestState KnowledgeSubjectState
	}

	// KnowledgeEntityAlias is one of an entity's aliases, with the name its provider uses for the entity and when
	// Rezible last recorded evidence from it.
	KnowledgeEntityAlias struct {
		// Alias is loaded with the proposal whose merge moved it, if any, and that proposal's decisions and their
		// users.
		Alias *ent.KnowledgeSubjectAlias
		// IntegrationDisplayName is the display name of the integration named by the alias's provider, empty
		// when none is registered by that name.
		IntegrationDisplayName string
		// Name is the display name in the alias's state, or its resource ref when it states none.
		Name string
		// LastRecordedAt is when the alias was last observed, zero when it never was.
		LastRecordedAt time.Time
	}

	// KnowledgeEntityWithAliases is an entity with its aliases, most recently recorded first.
	KnowledgeEntityWithAliases struct {
		Entity  *ent.KnowledgeEntity
		Aliases []KnowledgeEntityAlias
		// Ancestors (outermost first) and OtherParentClaims (with their aliases) are filled by
		// GetEntityWithAliases.
		Ancestors         []*ent.KnowledgeEntity
		OtherParentClaims []*ent.KnowledgeRelationship
	}

	ListKnowledgeSubjectAliasesParams struct {
		ent.ListParams
		Predicates []predicate.KnowledgeSubjectAlias
	}

	ListKnowledgeEvidenceParams struct {
		ent.ListParams
		Predicates []predicate.KnowledgeEvidence
	}

	KnowledgeGraphQueryService interface {
		ListEntities(context.Context, ListKnowledgeEntitiesParams) (*ent.ListResult[ent.KnowledgeEntity], error)
		GetEntity(context.Context, uuid.UUID, KnowledgeEntityExpand) (*ent.KnowledgeEntity, error)

		ListRelationships(context.Context, ListKnowledgeRelationshipsParams) (*ent.ListResult[ent.KnowledgeRelationship], error)
		GetRelationship(context.Context, uuid.UUID) (*ent.KnowledgeRelationship, error)

		ListSubjectAliases(context.Context, ListKnowledgeSubjectAliasesParams) (*ent.ListResult[ent.KnowledgeSubjectAlias], error)
		GetSubjectAlias(context.Context, uuid.UUID) (*ent.KnowledgeSubjectAlias, error)

		ListEvidence(context.Context, ListKnowledgeEvidenceParams) (*ent.ListResult[ent.KnowledgeEvidence], error)
		GetEvidence(context.Context, uuid.UUID, KnowledgeEvidenceExpand) (*ent.KnowledgeEvidence, error)
		// SummarizeEvidence groups evidence by alias, and by assertion when asked, newest group first.
		SummarizeEvidence(context.Context, SummarizeKnowledgeEvidenceParams) (*ent.ListResult[KnowledgeEvidenceSummary], error)

		SelectGraphEntities(context.Context, SelectKnowledgeGraphEntitiesParams) (*KnowledgeGraphEntitiesPage, error)
		ExpandGraphRelationships(context.Context, ExpandKnowledgeGraphRelationshipsParams) (*KnowledgeGraphRelationshipsPage, error)

		// ListAncestors returns each entity's ancestors along its parent claims, nearest first, stopping at a
		// withdrawn ancestor or before a cycle in the parent claims. Entities with no parent are omitted.
		ListAncestors(ctx context.Context, entityIDs []uuid.UUID) (map[uuid.UUID][]*ent.KnowledgeEntity, error)
		// ListParentClaims returns, for each entity, the current contains relationships targeting it other than
		// the one chosen as its parent, best ranked first, with their live aliases. Entities with none are omitted.
		ListParentClaims(ctx context.Context, entityIDs []uuid.UUID) (map[uuid.UUID][]*ent.KnowledgeRelationship, error)
		// ResolveRepresentatives returns, for each entity, its nearest ancestor-or-self in one of the categories,
		// climbing at most maxDepth steps. Withdrawn entities, and those represented by nothing, are omitted.
		ResolveRepresentatives(ctx context.Context, entityIDs []uuid.UUID, categories []kne.Category, maxDepth int) (map[uuid.UUID]uuid.UUID, error)
	}

	// KnowledgeEntityAliasService reads entities' aliases with what people need to review them.
	KnowledgeEntityAliasService interface {
		// ListEntityAliases lists, by entity ID, each entity's aliases, most recently recorded first.
		ListEntityAliases(ctx context.Context, entityIDs []uuid.UUID) (map[uuid.UUID][]KnowledgeEntityAlias, error)
		// ListEntitiesWithAliases lists entities as KnowledgeGraphQueryService.ListEntities does, with their aliases.
		ListEntitiesWithAliases(context.Context, ListKnowledgeEntitiesParams) (*ent.ListResult[KnowledgeEntityWithAliases], error)
		// GetEntityWithAliases gets an entity as KnowledgeGraphQueryService.GetEntity does, with its aliases.
		GetEntityWithAliases(context.Context, uuid.UUID, KnowledgeEntityExpand) (*KnowledgeEntityWithAliases, error)
	}

	// AttributePath is a path into a change point's event attributes, one segment per JSON key, separated by
	// "/". Paths are the constants pkg/projections defines next to the event attribute structs.
	AttributePath string

	// ChangePointAttribute compares the change point's attribute at Path with Value as text.
	ChangePointAttribute struct {
		Path  AttributePath
		Value string
	}

	ListChangePointsParams struct {
		// Kind is the normalized event kind, for example projections.KindDeployment. Required.
		Kind string
		// EntityID selects change points with involvement on one of the entity's aliases. Required. A merged
		// entity's ID is resolved to the survivor first.
		EntityID uuid.UUID
		// Roles, when set, keeps only involvement with one of these roles, which must be roles of Kind. When
		// empty, every role of Kind counts (projections.InvolvementAssertions(Kind)).
		Roles []string
		// From and To bound the change point time. A zero time leaves that side unbounded.
		From, To                   time.Time
		FromInclusive, ToInclusive bool
		// AttributeEquals compares the change point's attribute at the path with the value as text.
		// AttributeAbsent requires the path to be missing or JSON null.
		AttributeEquals []ChangePointAttribute
		AttributeAbsent []AttributePath
		// EnvironmentID, when set, keeps only change points in the environment, or with OutsideEnvironment only
		// those in another one.
		EnvironmentID      *uuid.UUID
		OutsideEnvironment bool
		// Segments, when set, keeps only change points in one of its segments, or stating none when it says so.
		Segments *SegmentSelection
		// RankedSegments, when set, keeps only change points matching one of the selections and orders them by
		// the earliest matching selection before OccurredAt descending.
		RankedSegments []SegmentSelection
		// Limit is 1 to 100.
		Limit int
	}

	ChangePoint struct {
		// ChangePoint is the row, with its latest event and environment, archived or not, loaded.
		ChangePoint *ent.ChangePoint
		// Involvement is the change point's involvement on the queried entity, matching Roles, lowest evidence
		// ID first. Its evidence is what to cite.
		Involvement *ent.ChangePointInvolvement
		// Involved is every involvement row of the change point, each with its alias.
		Involved []*ent.ChangePointInvolvement
	}

	ChangePoints struct {
		// ChangePoints are ordered by change point time descending, then change point ID.
		ChangePoints []ChangePoint
		// Cut is set when more matched than Limit.
		Cut bool
	}

	// ChangePointService owns change points: provider-reported changes at a point in time, each a ChangePoint
	// row over its latest normalized event, with that event's involvement.
	ChangePointService interface {
		// RecordChangePoint makes the event the change point's latest if it sorts after the current one
		// (projections.ChangePointEventAfter), and replaces the change point's involvement with the event's. The
		// event's involvement evidence must already be ingested.
		RecordChangePoint(ctx context.Context, params RecordChangePointParams) error
		// ListChangePoints lists change points of one kind involving the entity, newest first.
		ListChangePoints(context.Context, ListChangePointsParams) (*ChangePoints, error)
		// ListServiceChanges lists a service's deployments in a window with the merged changes linked to each.
		ListServiceChanges(ctx context.Context, params ListServiceChangesParams) (*ServiceChanges, error)
	}

	RecordChangePointParams struct {
		Event      *ent.NormalizedEvent
		OccurredAt time.Time
		// EnvironmentID and EnvironmentSegmentID are a deployment's place, pinned by the event that creates the change
		// point. Other kinds have none.
		EnvironmentID        *uuid.UUID
		EnvironmentSegmentID *uuid.UUID
		// UpdateOnly records the event only on an existing change point.
		UpdateOnly bool
	}

	ListProposalsParams struct {
		ent.ListParams
		Statuses []kp.Status
		// EntityIDs keeps proposals naming a linking value one of the entities holds now.
		EntityIDs []uuid.UUID
	}

	// UnconfirmedMatch is a pending proposal naming one of an entity's linking values, seen from that entity:
	// the other value may belong to the same entity.
	UnconfirmedMatch struct {
		ProposalID uuid.UUID
		Rationale  string
		// Value is the proposal's other value, and Entity the entity that holds it now.
		Value  string
		Entity *ent.KnowledgeEntity
	}

	// KnowledgeLinkingValue is one value of a linking attribute, such as service.name checkout.
	KnowledgeLinkingValue struct {
		Attribute string
		Value     string
	}

	// KnowledgeValueHolders are the entities holding linking values now. A value no entity holds is absent.
	KnowledgeValueHolders map[KnowledgeLinkingValue]*ent.KnowledgeEntity

	// KnowledgeProposalValue is one of a proposal's values, with the entity holding it now.
	KnowledgeProposalValue struct {
		Value string
		// Holder is the entity holding the value, with its aliases; nil when no entity holds it.
		Holder *KnowledgeEntityWithAliases
	}

	// KnowledgeProposalWithValues is a proposal with the entities holding its values.
	KnowledgeProposalWithValues struct {
		Proposal       *ent.KnowledgeProposal
		ValueA, ValueB KnowledgeProposalValue
		// EvidenceIntegrationDisplayName is the display name of the integration named by the cited evidence's
		// alias, empty when none is registered by that name.
		EvidenceIntegrationDisplayName string
	}

	// KnowledgeProposalService reads the identity matches Rezible proposes, and records people's decisions on them.
	KnowledgeProposalService interface {
		// ListProposals lists proposals, newest first unless OrderAsc, each with the evidence it cites and that
		// evidence's alias, and its decisions with their users, oldest first.
		ListProposals(context.Context, ListProposalsParams) (*ent.ListResult[ent.KnowledgeProposal], error)
		// ListProposalsWithValues lists proposals as ListProposals does, with the entities holding their values.
		ListProposalsWithValues(context.Context, ListProposalsParams) (*ent.ListResult[KnowledgeProposalWithValues], error)
		// GetProposalWithValues gets a proposal in any status, loaded as ListProposals loads them, with the entities holding its values.
		GetProposalWithValues(context.Context, uuid.UUID) (*KnowledgeProposalWithValues, error)
		// ListImpliedProposals lists the other proposals that confirming the proposal would also confirm, because
		// the merge would put both their values on one entity. It is empty when confirming would merge nothing.
		ListImpliedProposals(context.Context, *ent.KnowledgeProposal) ([]*ent.KnowledgeProposal, error)
		// ConfirmProposal confirms a pending or rejected proposal as the user in the context, merging the two
		// entities holding its values. Confirming is final. It returns the proposal as GetProposalWithValues does.
		ConfirmProposal(context.Context, uuid.UUID) (*KnowledgeProposalWithValues, error)
		// RejectProposal rejects a pending proposal as the user in the context. It returns the proposal as
		// GetProposalWithValues does.
		RejectProposal(context.Context, uuid.UUID) (*KnowledgeProposalWithValues, error)
		// ListUnconfirmedMatches lists, by entity ID, the pending proposals naming each entity, oldest first.
		// A proposal whose other value no entity holds, or the same entity holds, is left out.
		ListUnconfirmedMatches(ctx context.Context, entityIDs []uuid.UUID) (map[uuid.UUID][]UnconfirmedMatch, error)
	}

	KnowledgeEntityFilter struct {
		Categories []kne.Category
		Kinds      []string
	}

	EntitySelectionCursor string

	SelectKnowledgeGraphEntitiesParams struct {
		Filter KnowledgeEntityFilter
		Cursor *EntitySelectionCursor
		Limit  *int
	}

	EntitySelectionRef string

	KnowledgeGraphEntitiesPage struct {
		Entities           []*ent.KnowledgeEntity
		EntitySelectionRef EntitySelectionRef
		NextCursor         *EntitySelectionCursor
		// OtherParentIDs are the sources of each entity's other parent claims, oldest claim first.
		OtherParentIDs map[uuid.UUID][]uuid.UUID
	}

	RelationshipExpansionCursor string

	ExpandKnowledgeGraphRelationshipsParams struct {
		EntitySelectionRef EntitySelectionRef
		Predicates         []knr.Predicate
		Cursor             *RelationshipExpansionCursor
		Limit              *int
	}

	KnowledgeGraphRelationshipsPage struct {
		Relationships []*ent.KnowledgeRelationship
		NextCursor    *RelationshipExpansionCursor
	}
)

// Of returns the entities holding the proposal's two values, nil for a value no entity holds.
func (h KnowledgeValueHolders) Of(p *ent.KnowledgeProposal) (a, b *ent.KnowledgeEntity) {
	a = h[KnowledgeLinkingValue{Attribute: p.Attribute, Value: p.ValueA}]
	b = h[KnowledgeLinkingValue{Attribute: p.Attribute, Value: p.ValueB}]
	return a, b
}

type (
	ListSystemAnalysisEntitiesParams struct {
		ent.ListParams
		Predicates []predicate.SystemAnalysisEntity
	}

	ListSystemAnalysisRelationshipsParams struct {
		ent.ListParams
		Predicates []predicate.SystemAnalysisRelationship
	}

	ListSystemAnalysisEntriesParams struct {
		ent.ListParams
		Predicates []predicate.SystemAnalysisEntry
		Kinds      []sae.Kind
	}

	SetSystemAnalysisEntryParams struct {
		AnalysisID  uuid.UUID
		Reference   *string
		Kind        sae.Kind
		Title       string
		Body        string
		OccurredAt  *time.Time
		SetSubjects []SetSystemAnalysisEntrySubjectParams
	}

	SetSystemAnalysisEntrySubjectParams struct {
		Role                    string
		KnowledgeEntityID       *uuid.UUID
		KnowledgeRelationshipID *uuid.UUID
		KnowledgeEvidenceID     *uuid.UUID
	}

	IncludeSystemAnalysisSubjectsParams struct {
		AnalysisId      uuid.UUID
		EntityIds       []uuid.UUID
		RelationshipIds []uuid.UUID
	}

	SystemAnalysisService interface {
		GetSystemAnalysis(context.Context, uuid.UUID) (*ent.SystemAnalysis, error)
		SetSystemAnalysis(context.Context, uuid.UUID, func(*ent.SystemAnalysisMutation)) (*ent.SystemAnalysis, error)

		IncludeSystemAnalysisSubjects(context.Context, IncludeSystemAnalysisSubjectsParams) error

		ListSystemAnalysisEntities(context.Context, ListSystemAnalysisEntitiesParams) (*ent.ListResult[ent.SystemAnalysisEntity], error)
		SetSystemAnalysisEntity(context.Context, uuid.UUID, func(*ent.SystemAnalysisEntityMutation)) (*ent.SystemAnalysisEntity, error)
		HasSystemAnalysisEntity(context.Context, uuid.UUID, uuid.UUID) (bool, error)
		DeleteSystemAnalysisEntity(context.Context, uuid.UUID) error

		ListSystemAnalysisRelationships(context.Context, ListSystemAnalysisRelationshipsParams) (*ent.ListResult[ent.SystemAnalysisRelationship], error)
		SetSystemAnalysisRelationship(context.Context, uuid.UUID, func(*ent.SystemAnalysisRelationshipMutation)) (*ent.SystemAnalysisRelationship, error)
		DeleteSystemAnalysisRelationship(context.Context, uuid.UUID) error

		ListSystemAnalysisEntries(context.Context, ListSystemAnalysisEntriesParams) (*ent.ListResult[ent.SystemAnalysisEntry], error)
		LookupSystemAnalysisEntry(context.Context, predicate.SystemAnalysisEntry) (*ent.SystemAnalysisEntry, error)
		SetSystemAnalysisEntry(context.Context, uuid.UUID, SetSystemAnalysisEntryParams) (*ent.SystemAnalysisEntry, error)
		DeleteSystemAnalysisEntry(context.Context, uuid.UUID) error

		SetSystemAnalysisEntrySubject(context.Context, uuid.UUID, func(*ent.SystemAnalysisEntrySubjectMutation)) (*ent.SystemAnalysisEntrySubject, error)
		DeleteSystemAnalysisEntrySubject(context.Context, uuid.UUID) error
	}
)

type (
	ProviderEvent struct {
		// IntegrationID is the installation the event came from. Events made outside an installation, such as
		// evaluation fixtures, have none.
		IntegrationID       *uuid.UUID
		Provider            string
		ProviderNamespace   string
		ProviderEventSource string
		ProviderEventRef    string
		Attributes          json.RawMessage
		ReceivedAt          time.Time
	}

	ProviderEventQueryResult struct {
		Event                          ProviderEvent
		ProviderEventSourceCursorAfter *string
	}

	ProviderEventQuerier interface {
		QueryProviderEvents(context.Context, ProviderEventSourceCursors) iter.Seq2[*ProviderEventQueryResult, error]
	}

	ProviderEventProcessor interface {
		ProcessProviderEvent(context.Context, ProviderEvent) (ent.NormalizedEvents, error)
	}

	ProviderEventProcessorRegistry map[string]ProviderEventProcessor

	NormalizedEventProjector interface {
		ProjectEvent(context.Context, *ent.NormalizedEvent) ([]ProjectedEntityRef, error)
	}

	ProjectedEntityRef struct {
		Kind string
		Id   uuid.UUID
	}

	EventProjectorFunc func(context.Context, *ent.NormalizedEvent) ([]ProjectedEntityRef, error)

	EventProjectionService interface {
		GetEventProjectorFunc(*ent.NormalizedEvent) (EventProjectorFunc, bool)
	}

	ProviderEventSyncResult struct {
		SourceSyncDurations map[string]time.Duration
		SourceCursorsAfter  ProviderEventSourceCursors
		SyncErrors          []error
		EventsPulled        int
		EventsIngested      int
		NumDuplicates       int
	}

	ProviderEventPipelineService interface {
		Ingest(context.Context, ProviderEvent) error
		IngestMany(context.Context, []ProviderEvent) error
		// SyncEvents pulls the installation's events from its querier and ingests them as the installation's,
		// and records when it last synced once a sync finishes without errors.
		SyncEvents(ctx context.Context, integrationID uuid.UUID, querier ProviderEventQuerier, cursors ProviderEventSourceCursors) ProviderEventSyncResult
	}

	NormalizedEventReobservation struct {
		EventID uuid.UUID
		At      time.Time
	}
	NormalizedEventIngestResult struct {
		NewEventIDs    []uuid.UUID
		Reobservations []NormalizedEventReobservation
	}
	ProviderEventIngester interface {
		ProcessProviderEvent(context.Context, ProviderEvent) (*NormalizedEventIngestResult, error)
		ReobserveNormalizedEvent(context.Context, uuid.UUID, time.Time) error
		ProjectNormalizedEvent(ctx context.Context, eventID uuid.UUID, retryMissingEndpoints bool) error
	}
)

type ProviderEventSourceCursors map[string]string

func (c ProviderEventSourceCursors) GetForSource(source string) (string, bool) {
	sc, ok := c[source]
	return sc, ok || len(c) == 0
}

type (
	IntegrationDefinition interface {
		Name() string
		Provider() string
		DisplayName() string
		Description() string
		Capabilities() []string
		IsAvailable() (bool, error)
		MaxInstalls() *int
		OAuthInstallRequired() bool
		InstallationLinks() []IntegrationInstallationLink
		ValidateInstallationConfig([]byte) (IntegrationInstallationConfig, error)
		ValidateUserSettings([]byte) error
		GetInstalledIntegration(*ent.Integration) (InstalledIntegration, error)
	}

	IntegrationInstallationConfig interface {
		Encode() ([]byte, error)
		InstallationTargetRef() ProviderResourceRef
	}

	InstalledIntegration interface {
		Integration() *ent.Integration
		Config() IntegrationInstallationConfig
		Capabilities() []string
	}

	// IntegrationInstallationLink is an external page that helps users set up or manage an integration installation.
	IntegrationInstallationLink struct {
		Kind  string
		Label string
		URL   string
	}

	OAuth2FlowIntegration interface {
		OAuth2Config() *oauth2.Config
		RetrieveInstallationTargetOptions(context.Context, *oauth2.Token) ([]IntegrationInstallationTarget, error)
	}

	ListIntegrationsParams struct {
		ent.ListParams
		Predicates []predicate.Integration
	}

	CompleteIntegrationOAuth2FlowParams struct {
		Code           string
		State          *string
		ClientVerifier *string
	}

	CompleteIntegrationOAuth2FlowResult struct {
		Installed                           []InstalledIntegration
		InstallationTargetSelectionRequired bool
		InstallationTargetOptions           []IntegrationInstallationTarget
	}

	IntegrationInstallationTarget struct {
		DisplayName string
		Config      IntegrationInstallationConfig
	}

	GetAvailableAiAgentToolsParams struct {
		AgentName string
	}

	// IntegrationInstallationLookup reads saved installations without resolving integration definitions,
	// so integrations can depend on it without depending on the integration registry.
	IntegrationInstallationLookup interface {
		LookupInstallation(context.Context, predicate.Integration) (*ent.Integration, error)
		ListInstallations(context.Context, ...predicate.Integration) ([]*ent.Integration, error)
	}

	// InstalledIntegrationGetter resolves saved installations through their integration definitions.
	// Unlike IntegrationInstallationLookup, it depends on the integration registry.
	InstalledIntegrationGetter interface {
		GetInstalledIntegration(context.Context, uuid.UUID) (InstalledIntegration, error)
		ListAllInstalled(ctx context.Context, predicates ...predicate.Integration) ([]InstalledIntegration, error)
	}

	IntegrationService interface {
		IntegrationInstallationLookup
		InstalledIntegrationGetter

		ListInstallable(context.Context) ([]IntegrationDefinition, error)
		// GetIntegrationDisplayName returns the display name of the named registered integration, or empty
		// when none is registered by that name.
		GetIntegrationDisplayName(ctx context.Context, name string) string

		InstallNew(context.Context, string, []byte) (InstalledIntegration, error)
		ListUserInstallationTargets(ctx context.Context) ([]IntegrationInstallationTarget, error)
		InstallFromTarget(context.Context, IntegrationInstallationTarget) (InstalledIntegration, error)

		UpdateInstallation(ctx context.Context, id uuid.UUID, setFn func(*ent.IntegrationMutation)) (InstalledIntegration, error)
		DeleteInstalled(ctx context.Context, id uuid.UUID) error
		// IssueWebhookToken replaces the installation's webhook token and returns its full webhook URL. The URL
		// is a secret and is only available here.
		IssueWebhookToken(ctx context.Context, id uuid.UUID) (string, error)

		AsInstalledIntegration(i *ent.Integration) (InstalledIntegration, error)
		GetAvailableAgentTools(context.Context, GetAvailableAiAgentToolsParams) ([]ai.Tool, error)

		StartOAuth2Flow(ctx context.Context, integrationName string) (string, error)
		CompleteOAuth2Flow(ctx context.Context, integrationName string, params CompleteIntegrationOAuth2FlowParams) (*CompleteIntegrationOAuth2FlowResult, error)

		RequestIntegrationEventSync(ctx context.Context, id uuid.UUID, sources []string) error
		ListIntegrationEventSyncRuns(ctx context.Context, id uuid.UUID) ([]*ent.IntegrationEventSyncRun, error)
	}
)

type (
	ExpandAnnotationsParams struct {
		WithCreator       bool
		WithRoster        bool
		WithAlertFeedback bool
		WithEvent         bool
	}

	ListAnnotationsParams struct {
		ent.ListParams
		From     time.Time
		To       time.Time
		UserIds  []uuid.UUID
		EventIds []uuid.UUID
		Expand   ExpandAnnotationsParams
	}

	ListEventsParams struct {
		ent.ListParams
		Kind                 string
		From                 time.Time
		To                   time.Time
		SituationID          uuid.UUID
		AnalysisID           uuid.UUID
		Predicates           []predicate.NormalizedEvent
		WithProjection       bool
		WithAnnotations      bool
		AnnotationPredicates []predicate.EventAnnotation
	}

	GetEventParams struct {
		WithProjection bool
	}

	EventsService interface {
		GetEvent(ctx context.Context, id uuid.UUID, params GetEventParams) (*ent.NormalizedEvent, error)
		ListEvents(ctx context.Context, params ListEventsParams) (*ent.ListResult[ent.NormalizedEvent], error)

		ListAnnotations(ctx context.Context, params ListAnnotationsParams) (*ent.ListResult[ent.EventAnnotation], error)

		QueryAnnotation(context.Context, predicate.EventAnnotation) (*ent.EventAnnotation, error)

		GetAnnotation(ctx context.Context, id uuid.UUID) (*ent.EventAnnotation, error)
		SetAnnotation(ctx context.Context, anno *ent.EventAnnotation) (*ent.EventAnnotation, error)
		DeleteAnnotation(ctx context.Context, id uuid.UUID) error
	}
)

type (
	CompleteOrgSetupParams struct {
		Name     string
		Timezone string
	}

	OrganizationService interface {
		Get(context.Context, predicate.Organization) (*ent.Organization, error)
		// CreateOrganization creates the organization in the context's tenant and runs each configured
		// OrganizationSeeder in the same transaction.
		CreateOrganization(context.Context, func(*ent.OrganizationMutation)) (*ent.Organization, error)
		SetPreferences(context.Context, uuid.UUID, func(*ent.OrganizationPreferencesMutation)) (*ent.OrganizationPreferences, error)
		IsIncidentManagementEnabled(context.Context) (bool, error)
		CompleteOrgSetup(context.Context, uuid.UUID, CompleteOrgSetupParams) (*ent.Organization, error)
	}

	// OrganizationSeeder initializes default state for a newly created organization in the creating
	// transaction.
	OrganizationSeeder interface {
		SeedOrganization(ctx context.Context, organization *ent.Organization) error
	}

	CreateEnvironmentParams struct {
		DisplayName  string
		IsProduction bool
		WatchMode    environment.WatchMode
		// Aliases are the values that name the environment, normalized when it is created.
		Aliases []string
	}

	// UpdateEnvironmentParams changes the set fields.
	UpdateEnvironmentParams struct {
		DisplayName  *string
		IsProduction *bool
		WatchMode    *environment.WatchMode
	}

	CreateEnvironmentSegmentParams struct {
		EnvironmentID uuid.UUID
		// ParentID is the segment, in the same environment, the new one is part of; nil for a top-level one.
		ParentID    *uuid.UUID
		DisplayName string
		// Aliases are the values that name the segment, normalized when it is created.
		Aliases []string
	}

	// IntegrationEnvironmentSettings says how an installation's events resolve to environments.
	IntegrationEnvironmentSettings struct {
		// DefaultEnvironmentID is nil when the installation has no default environment.
		DefaultEnvironmentID *uuid.UUID
		// Unresolved are the values that most recently named no environment, newest first.
		Unresolved []*ent.UnresolvedEnvironmentAlias
		// UnresolvedEvents counts every event that resolved to no environment, including those whose values
		// are no longer among the unresolved values.
		UnresolvedEvents int
	}

	// ReportedEnvironmentScope is where an event says it happened, as its integration read it.
	ReportedEnvironmentScope struct {
		// Environment is the reported environment, trimmed; empty when the event reported none.
		Environment string `json:"environment,omitempty"`
		// EnvironmentField names the field or label the environment came from.
		EnvironmentField string `json:"environment_field,omitempty"`
		// Segments are the reported segment values, trimmed and non-empty, in the integration's order.
		Segments []string `json:"segments,omitempty"`
	}

	// ResolvedEnvironmentScope is the environment, optional segment and watch mode an event's reported
	// environment scope resolved to when it was received.
	ResolvedEnvironmentScope struct {
		EnvironmentID uuid.UUID `json:"environment_id" validate:"required"`
		// EnvironmentSegmentID is the segment in EnvironmentID; nil when no candidate named one.
		EnvironmentSegmentID *uuid.UUID            `json:"environment_segment_id,omitempty"`
		WatchMode            environment.WatchMode `json:"watch_mode" validate:"oneof=watched passive"`
	}

	// EventEnvironmentScope is where an event happened: what it reported, and what that resolved to when it was
	// received. A nil Resolved means the event resolved to no environment. A later change to aliases, defaults
	// or watch modes never changes it.
	EventEnvironmentScope struct {
		Reported ReportedEnvironmentScope  `json:"reported"`
		Resolved *ResolvedEnvironmentScope `json:"resolved,omitempty"`
	}

	// EnvironmentResolver resolves the environment scopes installations' events report, at ingestion and before
	// they are queued. Every integration whose events happen in an environment resolves them through it.
	EnvironmentResolver interface {
		// ResolveEnvironmentScopes resolves each reported environment scope, in order, with the organization's
		// environment aliases, the installation's current default and the environments' watch modes. It records
		// a bounded unresolved value for each value that resolves to nothing.
		ResolveEnvironmentScopes(ctx context.Context, integrationID uuid.UUID, reported []ReportedEnvironmentScope) ([]EventEnvironmentScope, error)
	}

	// EnvironmentService manages the organization's environments, their segments and their aliases, and each
	// installation's default environment and unresolved values. The integration methods accept only
	// installations that report environments.
	EnvironmentService interface {
		// ListEnvironments returns the active environments with their aliases and active segments, each with its
		// aliases, loaded.
		ListEnvironments(ctx context.Context) ([]*ent.Environment, error)
		CreateEnvironment(ctx context.Context, params CreateEnvironmentParams) (*ent.Environment, error)
		UpdateEnvironment(ctx context.Context, id uuid.UUID, params UpdateEnvironmentParams) (*ent.Environment, error)
		// ArchiveEnvironment archives the environment and its segments and deletes their aliases. It is a
		// conflict while an installation defaults to the environment.
		ArchiveEnvironment(ctx context.Context, id uuid.UUID) error
		// AddEnvironmentAlias adds the normalized value as an alias of the environment, and deletes the
		// unresolved values it now resolves. It returns the environment with its aliases loaded.
		AddEnvironmentAlias(ctx context.Context, environmentID uuid.UUID, value string) (*ent.Environment, error)
		// RemoveEnvironmentAlias removes an alias of an environment or of a segment.
		RemoveEnvironmentAlias(ctx context.Context, aliasID uuid.UUID) error

		// CreateEnvironmentSegment creates a segment in an active environment, under an active parent in the
		// same environment when one is given. It returns the segment with its aliases loaded.
		CreateEnvironmentSegment(ctx context.Context, params CreateEnvironmentSegmentParams) (*ent.EnvironmentSegment, error)
		RenameEnvironmentSegment(ctx context.Context, id uuid.UUID, displayName string) (*ent.EnvironmentSegment, error)
		// ArchiveEnvironmentSegment archives the segment and every segment beneath it, and deletes their aliases.
		ArchiveEnvironmentSegment(ctx context.Context, id uuid.UUID) error
		// AddEnvironmentSegmentAlias adds the normalized value as an alias of the segment, unique within its
		// environment. It returns the segment with its aliases loaded.
		AddEnvironmentSegmentAlias(ctx context.Context, segmentID uuid.UUID, value string) (*ent.EnvironmentSegment, error)

		GetIntegrationEnvironmentSettings(ctx context.Context, integrationID uuid.UUID) (*IntegrationEnvironmentSettings, error)
		// SetIntegrationDefaultEnvironment sets the installation's default environment, or clears it when the
		// ID is nil.
		SetIntegrationDefaultEnvironment(ctx context.Context, integrationID uuid.UUID, environmentID *uuid.UUID) (*IntegrationEnvironmentSettings, error)
	}

	TenantService interface {
		DescribeTenant(ctx context.Context, tenantID int) (*TenantSummary, error)
		// DeleteTenant deletes the tenant and all its data, its jobs and its outbox messages, in one
		// transaction. Only the system can delete a tenant.
		DeleteTenant(ctx context.Context, tenantID int) (*TenantDeletion, error)
	}

	TenantSummary struct {
		TenantID         int
		OrganizationName string
		AuthProviderID   string
		UserCount        int
	}

	// TenantDeletion is what deleting a tenant removed.
	TenantDeletion struct {
		// CancelledJobs counts the running jobs asked to cancel. A worker that finishes first completes its job.
		CancelledJobs int
		DeletedJobs   int
	}
)

type (
	ListUsersParams = struct {
		ent.ListParams
		TeamID uuid.UUID
	}

	UserService interface {
		Get(context.Context, predicate.User) (*ent.User, error)
		Set(context.Context, uuid.UUID, func(*ent.UserMutation)) (*ent.User, error)
		List(context.Context, ListUsersParams) (*ent.ListResult[ent.User], error)
	}
)

type (
	// InboxItemKind is what an inbox item asks of the member.
	InboxItemKind string

	// InboxItem is one thing waiting for the member. Exactly one of its records is set, matching Kind.
	InboxItem struct {
		Kind       InboxItemKind
		OccurredAt time.Time

		// Incident is loaded with the member's role assignments and their roles.
		Incident *ent.Incident
		// Review is loaded with its requester and its retrospective's incident.
		Review *ent.Review
		// Proposal is a catalogue match waiting for a decision.
		Proposal *ent.KnowledgeProposal
	}

	// InboxService lists what waits for the member in the context.
	InboxService interface {
		// ListItems lists at most limit items, in order: unresolved incidents where the member holds a role,
		// reviews waiting for the member, and catalogue matches waiting for a decision, each group newest first.
		ListItems(ctx context.Context, limit int) ([]*InboxItem, error)
	}
)

const (
	InboxItemKindIncidentRole   InboxItemKind = "incident_role"
	InboxItemKindReview         InboxItemKind = "review"
	InboxItemKindCatalogueMatch InboxItemKind = "catalogue_match"
)

type (
	AppAuthSessionCookie interface {
		Set(http.ResponseWriter, *ent.UserAuthSession)
		Get(*http.Request) (uuid.UUID, error)
		Clear(http.ResponseWriter)
	}

	UserAuthProviderSession struct {
		User ent.User
		Org  ent.Organization
		Role user.Role
		// RefreshToken refreshes the session with the provider. Empty when the provider issued none.
		RefreshToken string
		ExpiresAt    time.Time
	}

	// AuthSessionRefreshExchange sends a refresh token to the provider and returns the refreshed provider session.
	// It returns errs.ErrAuthSessionInvalid when the provider refuses the token.
	AuthSessionRefreshExchange func(ctx context.Context, refreshToken string) (*UserAuthProviderSession, error)

	AuthSessionService interface {
		CreateFromUserAuthResponse(context.Context, *UserAuthProviderSession) (*ent.UserAuthSession, error)
		CreateForToken(context.Context, string) (*ent.UserAuthSession, error)
		Refresh(context.Context, uuid.UUID, AuthSessionRefreshExchange) (*ent.UserAuthSession, error)
		LookupSession(context.Context, uuid.UUID) (*ent.UserAuthSession, error)
		DeleteSession(context.Context, uuid.UUID) error
	}
)

type (
	ChatService interface {
		SendMessage(ctx context.Context, id string, msg *ContentNode) (string, error)
		SendReply(ctx context.Context, channelId string, threadId string, text string) (string, error)
		SendTextMessage(ctx context.Context, id string, text string) (string, error)
	}
)

type (
	ListTeamsParams struct {
		ent.ListParams
		TeamIds []uuid.UUID
		UserIds []uuid.UUID
	}
	TeamService interface {
		GetById(context.Context, uuid.UUID) (*ent.Team, error)
		List(context.Context, ListTeamsParams) (ent.Teams, error)
	}
)

type (
	ContentNode = prosemirror.Node

	DocumentSessionAuth struct {
		ServerUrl    *url.URL
		DocumentName string
		Token        string
	}

	DocumentsService interface {
		GetDocument(context.Context, uuid.UUID) (*ent.Document, error)
		GetUserDocumentAccess(ctx context.Context, docId uuid.UUID, userId uuid.UUID) (*ent.DocumentAccess, error)
		CreateDocumentEditorSessionAuth(ctx context.Context, docId uuid.UUID, userId uuid.UUID) (*DocumentSessionAuth, error)
	}
)

type (
	ValidatingInput interface {
		Validate() error
	}
)

type (
	AiWorkflow[I, O any] interface {
		Run(context.Context, I) (O, error)
	}

	AiWorkflowRunner interface {
		ExecuteWorkflow(context.Context, string, func(context.Context) error) error
	}

	AiAgentTurnInput struct {
		Message *ai.Message     `json:"message,omitempty"`
		Resume  *aix.ToolResume `json:"resume,omitempty"`
	}

	AiAgentTurnChunk struct {
		Artifact            *aix.Artifact          `json:"artifact,omitempty"`
		ModelChunk          *ai.ModelResponseChunk `json:"model_chunk,omitempty"`
		TurnEndFinishReason *aix.AgentFinishReason `json:"finish_reason,omitempty"`
	}

	AiAgentTurnState struct {
		Messages  []*ai.Message
		Artifacts []*aix.Artifact
	}

	InvokeAiAgentTurnParams struct {
		Session *ent.AgentSession
		Turn    *ent.AgentTurn
		State   AiAgentTurnState
		Input   *AiAgentTurnInput
		// ContinueFromState resumes committed messages without sending Input again.
		// Input remains available to invocation middleware as the turn's assignment.
		ContinueFromState bool
		OnChunk           func(AiAgentTurnChunk)
	}

	AiAgentInvocationResult struct {
		State        AiAgentTurnState
		Response     *ai.Message
		FinishReason aix.AgentFinishReason
		Error        error
	}

	AiAgentConfig struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
		Model       string `json:"model"`
	}

	AiAgentInvoker interface {
		Config() AiAgentConfig
		DecodeSessionInput([]byte) (ValidatingInput, error)
		MakeInitialTurnInput(context.Context, *ent.AgentSession) (*AiAgentTurnInput, error)
		Invoke(context.Context, InvokeAiAgentTurnParams) (*AiAgentInvocationResult, error)
	}

	AiAgentCatalogue interface {
		GetConfigs() []AiAgentConfig
		ValidateSessionInput(string, []byte) (ValidatingInput, error)
		MakeInitialTurnInput(context.Context, *ent.AgentSession) (*AiAgentTurnInput, error)
		InvokeAgentTurn(context.Context, InvokeAiAgentTurnParams) (*AiAgentInvocationResult, error)
	}

	ListAiAgentSessionsParams struct {
		ent.ListParams
		Predicates []predicate.AgentSession
		Metadata   map[string]any
	}

	CreateAiAgentSessionParams struct {
		AgentName        string
		PermissionScopes []string
		Input            ValidatingInput
		Metadata         map[string]any
		Bindings         []AiAgentSessionBindingParams
		// InitialTurnBinding, when set, binds a provider resource to the session's first turn, which is created
		// with the session.
		InitialTurnBinding *AiAgentSessionBindingParams
	}

	AiAgentSessionBindingParams struct {
		ProviderResourceRef
		IntegrationID *uuid.UUID
		Metadata      map[string]any
	}

	ListAiAgentSessionBindingsParams struct {
		ent.ListParams
		Predicates []predicate.AgentSessionBinding
	}

	ListAiAgentTurnsParams struct {
		ent.ListParams
		Predicates []predicate.AgentTurn
	}

	ListAiAgentMessagesParams struct {
		ent.ListParams
		Predicates []predicate.AgentMessage
	}

	ListAiAgentArtifactsParams struct {
		ent.ListParams
		Predicates []predicate.AgentArtifact
	}

	RequestAiAgentTurnParams struct {
		Input *AiAgentTurnInput
		// ProviderResourceRef, when set, is bound to the requested turn. A request naming a resource already
		// bound to a turn of the session returns that turn instead of creating another.
		ProviderResourceRef *ProviderResourceRef
	}

	// AgentTokenBudget is the organization's model token budget for the calendar month (UTC) and what its
	// agent turns used of it.
	AgentTokenBudget struct {
		UsedTokens   int
		BudgetTokens int
		PeriodStart  time.Time
		ResetsAt     time.Time
	}

	AiAgentSessionService interface {
		// GetAgentTokenBudget reads the caller's organization's budget for the current month.
		GetAgentTokenBudget(context.Context) (*AgentTokenBudget, error)
		// CheckAgentTokenBudget returns errs.ErrAgentTokenBudgetUsed once the budget is used. Creating a
		// session and requesting or retrying a turn check it; callers check it first only to refuse earlier.
		CheckAgentTokenBudget(context.Context) error
		ListAgentSessions(context.Context, ListAiAgentSessionsParams) (*ent.ListResult[ent.AgentSession], error)
		CreateAgentSession(context.Context, CreateAiAgentSessionParams) (*ent.AgentSession, error)
		GetAgentSession(context.Context, uuid.UUID) (*ent.AgentSession, error)

		RequestAgentTurn(context.Context, uuid.UUID, *RequestAiAgentTurnParams) (*ent.AgentTurn, error)

		ListAgentTurns(context.Context, ListAiAgentTurnsParams) (*ent.ListResult[ent.AgentTurn], error)
		GetAgentTurn(context.Context, uuid.UUID) (*ent.AgentTurn, error)
		RetryAgentTurn(context.Context, uuid.UUID) (*ent.AgentTurn, error)
		AbortAgentTurn(context.Context, uuid.UUID) (*ent.AgentTurn, error)

		ListAgentMessages(context.Context, ListAiAgentMessagesParams) (*ent.ListResult[ent.AgentMessage], error)
		ListAgentArtifacts(context.Context, ListAiAgentArtifactsParams) (*ent.ListResult[ent.AgentArtifact], error)

		ListAgentSessionBindings(context.Context, ListAiAgentSessionBindingsParams) (ent.AgentSessionBindings, error)
		LookupAgentSessionBinding(context.Context, ...predicate.AgentSessionBinding) (*ent.AgentSessionBinding, error)
	}

	StartAgentProviderReadParams struct {
		AgentTurnID uuid.UUID
		ToolName    string
		// SubjectEntityID is the entity the read is about: a service, or an alert.
		SubjectEntityID uuid.UUID
		// IntegrationID is the installation that runs the read.
		IntegrationID uuid.UUID
		// Input is the tool's input as the agent sent it.
		Input json.RawMessage
	}

	FinishAgentProviderReadParams struct {
		ID uuid.UUID
		// Read describes the read that ran, when the provider got as far as building it.
		Read json.RawMessage
		// Error is why the read failed; empty when it succeeded.
		Error string
	}

	// AgentProviderReadService records the provider reads agents make and holds each turn to its budget.
	AgentProviderReadService interface {
		// StartProviderRead records a provider read as running, unless the turn's reads from all its attempts
		// already use its budget, which is refused. It returns the read and how many the turn has used,
		// including this one.
		StartProviderRead(context.Context, StartAgentProviderReadParams) (*ent.AgentProviderRead, int, error)
		// FinishProviderRead records the outcome of a started read.
		FinishProviderRead(context.Context, FinishAgentProviderReadParams) error
		// CountTurnProviderReads counts the turn's provider reads from all its attempts, including any left
		// running.
		CountTurnProviderReads(ctx context.Context, turnID uuid.UUID) (int, error)
	}
)

// Exhausted reports whether usage reached the budget, when no agent work may start.
func (b AgentTokenBudget) Exhausted() bool {
	return b.UsedTokens >= b.BudgetTokens
}

type (
	ListAlertsParams struct {
		ent.ListParams
		// AttentionLevel lists definitions whose observation source is at that attention level. Empty lists
		// every level.
		AttentionLevel observationsource.AttentionLevel
	}

	GetAlertMetricsParams struct {
		AlertId  uuid.UUID
		RosterId uuid.UUID
		From     time.Time
		To       time.Time
	}

	RecordAlertInstanceParams struct {
		Event      *ent.NormalizedEvent
		Definition AlertDefinitionValues
		Instance   AlertInstanceValues
	}

	SettleAlertWindowParams struct {
		Event *ent.NormalizedEvent
		// DefinitionRef is the provider resource ref of the definition's knowledge entity.
		DefinitionRef ProviderResourceRef
		Instance      AlertInstanceValues
	}

	AlertDefinitionValues struct {
		KnowledgeEntityID        uuid.UUID
		Title                    string
		Description              string
		Definition               string
		ResolutionTimeoutSeconds *int
		IdentityGroupLabels      []string
		// Expression is the query the notification states, with the scheme, host and port of the source that
		// stated it. Both are empty when it states none.
		Expression       string
		ExpressionOrigin string
	}

	AlertInstanceValues struct {
		InstanceID string
		Labels     map[string]string
		// EnvironmentID and EnvironmentSegmentID are the notification's place. A new window joins or opens an
		// episode in that place; an existing window keeps the place of its episode.
		EnvironmentID        uuid.UUID
		EnvironmentSegmentID *uuid.UUID
		Summary              string
		Severity             schematypes.SignalSeverity
		Firing               bool
		StartedAt            time.Time
		EndedAt              *time.Time
	}

	// AlertServiceMatchSummary counts an installation's recent alerts by whether they named a service. An alert
	// is one fingerprint, counted once however many notifications it sent, whatever became of them after
	// receipt; its newest notification decides.
	AlertServiceMatchSummary struct {
		// Since is AlertServiceMatchWindow before now.
		Since       time.Time
		Alerts      int
		WithService int
		// UnmatchedLabels are the label names carried by alerts that named no service, with how many of them
		// carried each, most first, then by name.
		UnmatchedLabels []AlertLabelCount
	}

	AlertLabelCount struct {
		Name   string
		Alerts int
	}

	AlertService interface {
		ListAlerts(context.Context, ListAlertsParams) (*ent.ListResult[ent.AlertDefinition], error)
		// GetAlertEpisode returns the episode with its definition and its windows, oldest fired first.
		GetAlertEpisode(context.Context, uuid.UUID) (*ent.AlertEpisode, error)
		GetAlert(context.Context, uuid.UUID) (*ent.AlertDefinition, error)
		GetAlertInstance(context.Context, uuid.UUID) (*ent.AlertInstance, error)
		GetAlertMetrics(context.Context, GetAlertMetricsParams) (*ent.AlertMetrics, error)

		// SummarizeAlertServiceMatches reports which of the alerts an installation delivered in the last
		// AlertServiceMatchWindow named a service.
		SummarizeAlertServiceMatches(ctx context.Context, integrationID uuid.UUID) (*AlertServiceMatchSummary, error)

		RecordAlertInstance(context.Context, RecordAlertInstanceParams) (*ent.AlertDefinition, error)
		// SettleAlertWindow applies a resolution that may not open records, such as one from an environment
		// that is not watched, to its open window in the window's episode. Without an existing definition
		// and open window it records nothing.
		SettleAlertWindow(context.Context, SettleAlertWindowParams) error
		SetAlertIdentityGroupLabels(ctx context.Context, id uuid.UUID, labels []string) (*ent.AlertDefinition, error)
	}
)

// AlertServiceMatchWindow is how far back SummarizeAlertServiceMatches reads.
const AlertServiceMatchWindow = 24 * time.Hour

// MaxServiceChangesWindow is the longest window ListServiceChanges accepts.
const MaxServiceChangesWindow = 7 * 24 * time.Hour

type (
	// EnvironmentScope is where facts are compared: an environment and the segments stated in it, uuid.Nil
	// standing for a fact that stated none. No segments compares as only uuid.Nil.
	EnvironmentScope struct {
		EnvironmentID uuid.UUID
		SegmentIDs    []uuid.UUID
	}

	// SegmentSelection selects facts by segment: those in one of IDs, and with NoSegment those stating none.
	SegmentSelection struct {
		IDs       []uuid.UUID
		NoSegment bool
	}

	// EnvironmentScopeSegment is a segment as facts show it.
	EnvironmentScopeSegment struct {
		ID uuid.UUID
		// Path is the display names from the top segment down to this one.
		Path []string
	}

	// EnvironmentScopeRelation is how a fact's environment and segment relate to an EnvironmentScope. Only
	// EnvironmentScopeSame means the same running copy.
	EnvironmentScopeRelation string
)

const (
	// EnvironmentScopeSame facts are in the environment in one of its segments, including both stating none.
	EnvironmentScopeSame EnvironmentScopeRelation = "same"
	// EnvironmentScopeMayOverlap facts are in the environment, and only one of the two sides states a segment,
	// or one's segment is an ancestor of the other's.
	EnvironmentScopeMayOverlap EnvironmentScopeRelation = "may_overlap"
	// EnvironmentScopeOtherSegment facts are in the environment in a segment that is neither an ancestor nor a
	// descendant of any of its stated ones.
	EnvironmentScopeOtherSegment EnvironmentScopeRelation = "other_segment"
	// EnvironmentScopeDifferent facts are in another environment.
	EnvironmentScopeDifferent EnvironmentScopeRelation = "different"
)

type (
	ListServiceChangesParams struct {
		// ServiceEntityID is a container/service entity.
		ServiceEntityID uuid.UUID
		Start, End      time.Time
		// EnvironmentScope, when set, ranks the deployments in its environment by their relation to it and lists
		// those in other environments apart. Nil lists every deployment, most recent first, with no relation.
		EnvironmentScope *EnvironmentScope
	}

	ServiceChanges struct {
		// Deployments are the service's deployments in the window: with an environment scope, those in its
		// environment, same first, then may overlap, then other segment, each most recent first; without one,
		// every deployment, most recent first.
		Deployments []ServiceDeployment
		// OtherEnvironments are, with an environment scope, the deployments in other environments, most recent
		// first.
		OtherEnvironments []ServiceDeployment
		// Limits describes, in plain words, each limit that cut the result.
		Limits []string
	}

	// ServiceDeployment is a deployment with the merged changes linked to it.
	ServiceDeployment struct {
		// Deployment holds the change point, with its environment, and the service's involvement, whose
		// evidence to cite.
		Deployment ChangePoint
		DeployedAt time.Time
		// Segment is where in its environment the deployment landed; nil when it stated none.
		Segment *EnvironmentScopeSegment
		// Relation is the deployment's relation to the listed environment scope; empty when none was given.
		Relation EnvironmentScopeRelation
		Status   string
		Sha      string
		Version  string
		URL      string
		// RepositoryEntityID is the repository the deployment touches; nil when it names none.
		RepositoryEntityID *uuid.UUID
		// RepositoryName is the repository's display name, empty when the deployment names none.
		RepositoryName string
		// RepositorySeenByCodeForge is whether a code forge has reported the repository. Merged changes are
		// only linked when one has.
		RepositorySeenByCodeForge bool
		// PreviousDeployedAt is when the previous successful deployment of the same service, environment,
		// segment and repository was deployed, if there is one.
		PreviousDeployedAt *time.Time
		MergedChanges      []LinkedMergedChange
		// MergedChangesCut is set when the merged change limit cut MergedChanges.
		MergedChangesCut bool
	}

	// LinkedMergedChange is a merged change linked to a deployment.
	LinkedMergedChange struct {
		// Change holds the change point and the repository's involvement, whose evidence to cite.
		Change         ChangePoint
		Title          string
		MergedAt       time.Time
		MergeCommitSha string
		BaseRef        string
		// IntoDefaultBranch is whether the change was merged into the repository's default branch.
		IntoDefaultBranch bool
		Number            int
		URL               string
		Author            string
		Link              MergedChangeLink
	}

	// MergedChangeLink is how a merged change was linked to a deployment.
	MergedChangeLink string
)

const (
	// MergedChangeLinkMergeCommit links a change whose merge commit is the deployed commit.
	MergedChangeLinkMergeCommit MergedChangeLink = "merge_commit"
	// MergedChangeLinkMergedSincePrevious links a change merged into the default branch after the previous
	// deployment.
	MergedChangeLinkMergedSincePrevious MergedChangeLink = "merged_since_previous_deployment"
	// MergedChangeLinkMergedInLookback links a change merged into the default branch within the lookback
	// before a deployment with no previous deployment.
	MergedChangeLinkMergedInLookback MergedChangeLink = "merged_in_lookback"
)

const (
	// MaxBriefServices is how many of a situation's services its brief shows.
	MaxBriefServices = 10
	// BriefChangesLeadIn is how long before a situation opened its brief lists deployments.
	BriefChangesLeadIn = 24 * time.Hour
)

type (
	// SituationBrief is what code states about a situation: its services, their changes and what Rezible
	// cannot see.
	SituationBrief struct {
		// Services are the situation's services, matching ones first, then by name, at most MaxBriefServices.
		Services []BriefService
		// Environment is the situation's environment.
		Environment *ent.Environment
		// Segments are the distinct segments the situation's observations stated, sorted by path.
		Segments []EnvironmentScopeSegment
		Changes  SituationBriefChanges
		Unseen   []SituationBriefUnseen
	}

	// BriefService is one of a situation's services in its brief.
	BriefService struct {
		Entity             *ent.KnowledgeEntity
		UnconfirmedMatches []UnconfirmedMatch
	}

	SituationBriefChanges struct {
		// Available is whether any installation reports deployments; without one, nothing is looked up and
		// UnavailableReason says why.
		Available         bool
		UnavailableReason string
		// Start is BriefChangesLeadIn before the situation opened, and End when it closed, or now.
		Start, OpenedAt, End time.Time
		// Services holds the changes of each of Services, in the same order.
		Services []SituationBriefServiceChanges
	}

	SituationBriefServiceChanges struct {
		ServiceEntityID uuid.UUID
		// UnavailableReason says, for people, why the service's changes could not be looked up; empty when they
		// were. Without them, Deployments and Limits are empty.
		UnavailableReason string
		// Deployments are the deployments in the situation's environment, ranked by their relation to the
		// segments the service was observed in: same first, then may overlap, then other segment. Within
		// each, those after the situation opened, then those before, each newest first.
		Deployments []SituationBriefDeployment
		// OtherEnvironments are the deployments in other environments, after the situation opened, then
		// before, each newest first.
		OtherEnvironments []SituationBriefDeployment
		// Limits describes, in plain words, each limit that cut the lookups.
		Limits []string
	}

	SituationBriefDeployment struct {
		ServiceDeployment
		AfterOpened bool
		// MergedChangesUnlinked says why merged changes cannot be linked; empty when they can.
		MergedChangesUnlinked SituationBriefUnlinkedReason
	}

	SituationBriefUnlinkedReason string

	SituationBriefUnseen struct {
		Kind SituationBriefUnseenKind
		// Text is written for people.
		Text string
	}

	SituationBriefUnseenKind string

	// SituationLatestDeployment is the deployment of one of a situation's services before it opened that its
	// notice shows.
	SituationLatestDeployment struct {
		Service    *ent.KnowledgeEntity
		DeployedAt time.Time
		// Environment is the situation's, which the deployment is in.
		Environment *ent.Environment
		// Segment is where in the environment it landed; nil when it stated none.
		Segment *EnvironmentScopeSegment
		// Relation is EnvironmentScopeSame or EnvironmentScopeMayOverlap, to the segments the service was
		// observed in.
		Relation EnvironmentScopeRelation
		Status   string
		Version  string
		Sha      string
	}

	SituationBriefService interface {
		GetSituationBrief(ctx context.Context, situationID uuid.UUID) (*SituationBrief, error)
		// ListBriefServices returns the services the situation's brief lists, in its order, without their changes.
		ListBriefServices(ctx context.Context, situationID uuid.UUID) ([]*ent.KnowledgeEntity, error)
		// ListBriefSegments returns the segments the brief shows.
		ListBriefSegments(ctx context.Context, situationID uuid.UUID) ([]EnvironmentScopeSegment, error)
		// LatestDeploymentBefore returns a deployment of the brief's services in the situation's environment
		// from BriefChangesLeadIn before the situation opened until it opened, of any status, or nil. For a
		// service whose observations stated no segment, its candidate is its newest deployment in the
		// environment. For a service whose observations state at least one segment, its candidate is its newest
		// EnvironmentScopeSame deployment, or else its newest EnvironmentScopeMayOverlap one; deployments to
		// other segments are left out. Of the services' candidates, an EnvironmentScopeSame one comes before an
		// EnvironmentScopeMayOverlap one, then the newer, then the lower change point ID.
		LatestDeploymentBefore(ctx context.Context, situationID uuid.UUID) (*SituationLatestDeployment, error)
	}
)

const (
	SituationBriefUnlinkedNoRepository       SituationBriefUnlinkedReason = "no_repository"
	SituationBriefUnlinkedRepositoryNotForge SituationBriefUnlinkedReason = "repository_not_from_code_forge"

	SituationBriefUnseenSourceUnavailable SituationBriefUnseenKind = "source_unavailable"
	SituationBriefUnseenServicesCut       SituationBriefUnseenKind = "services_cut"
	SituationBriefUnseenNotRead           SituationBriefUnseenKind = "not_read"
)

type (
	CreateInvestigationParams struct {
		AnalysisID uuid.UUID
		Query      string
		// StartedAutomaticallyAt is set when Rezible starts the investigation on its own.
		StartedAutomaticallyAt *time.Time
	}

	SubmitInvestigationUserInputParams struct {
		InvestigationID uuid.UUID
		Text            string
		SubmissionKey   string
	}

	ListInvestigationUserInputsParams struct {
		ent.ListParams
		InvestigationID uuid.UUID
	}

	RecordInvestigationEvidenceRevisionParams struct {
		InvestigationID uuid.UUID
		Explanation     string
		CallerKey       string
	}

	ListInvestigationEvidenceRevisionsParams struct {
		ent.ListParams
		InvestigationID uuid.UUID
	}

	InvestigationDetail struct {
		Investigation  *ent.Investigation
		Query          string
		HasPendingWork bool
		LatestTurn     *ent.AgentTurn
		ActiveTurn     *ent.AgentTurn

		// PendingEvidenceRevisions counts revisions not yet assigned to a turn.
		PendingEvidenceRevisions int
		// AutomaticUpdatesPaused is set when revisions are pending and the evidence turn limit is reached.
		AutomaticUpdatesPaused bool
		// EvidenceCurrentAsOf is when the newest revision reflected by a completed turn was recorded, or the
		// investigation's creation if none is.
		EvidenceCurrentAsOf time.Time
		// TranscriptPrunedAt is when retention removed the agent session's transcript, after which the
		// investigation cannot continue.
		TranscriptPrunedAt *time.Time
	}

	InvestigationService interface {
		CreateInvestigation(context.Context, CreateInvestigationParams) (*ent.Investigation, error)
		LookupInvestigation(context.Context, ...predicate.Investigation) (*ent.Investigation, error)
		ReadInvestigationDetail(context.Context, uuid.UUID) (*InvestigationDetail, error)
		UpdateInvestigation(context.Context, uuid.UUID) error

		SubmitInvestigationUserInput(context.Context, SubmitInvestigationUserInputParams) (*ent.InvestigationUserInput, error)
		ListInvestigationUserInputs(context.Context, ListInvestigationUserInputsParams) (*ent.ListResult[ent.InvestigationUserInput], error)

		RecordInvestigationEvidenceRevision(context.Context, RecordInvestigationEvidenceRevisionParams) (*ent.InvestigationEvidenceRevision, error)
		ListInvestigationEvidenceRevisions(context.Context, ListInvestigationEvidenceRevisionsParams) (*ent.ListResult[ent.InvestigationEvidenceRevision], error)
	}
)

type InvestigationReportSelection string

const (
	InvestigationReportSelectionLatest    InvestigationReportSelection = "latest"
	InvestigationReportSelectionCompleted InvestigationReportSelection = "completed"
)

type (
	InvestigationPublicationScope struct {
		InvestigationID uuid.UUID
		AgentTurnID     uuid.UUID
	}

	InvestigationFindingVersionReference struct {
		VersionID uuid.UUID
		Relation  ifvl.Relation
	}

	PublishInvestigationReportParams struct {
		Text        string
		Summary     string
		EvidenceIDs []uuid.UUID
		// CitedItems are items of cited provider reads, by read ID, to merge into each read's highlight.
		CitedItems map[uuid.UUID][]schematypes.ProviderReadItem
		// NextChecks are at most rezai.MaxNextChecks, most useful first.
		NextChecks []schematypes.InvestigationNextCheck
	}

	PublishInvestigationFindingParams struct {
		Key         string
		Title       string
		Body        string
		EvidenceIDs []uuid.UUID
		// CitedItems are items of cited provider reads, by read ID, to merge into each read's highlight.
		CitedItems        map[uuid.UUID][]schematypes.ProviderReadItem
		FindingReferences []InvestigationFindingVersionReference
	}

	PublishInvestigationAnswerParams struct {
		Title       string
		Body        string
		EvidenceIDs []uuid.UUID
		// CitedItems are items of cited provider reads, by read ID, to merge into each read's highlight.
		CitedItems        map[uuid.UUID][]schematypes.ProviderReadItem
		FindingReferences []InvestigationFindingVersionReference
	}

	PublishInvestigationHypothesisParams struct {
		Key           string
		Title         string
		Justification string
		Status        ihv.Status
		EvidenceIDs   []uuid.UUID
		// CitedItems are items of cited provider reads, by read ID, to merge into each read's highlight.
		CitedItems map[uuid.UUID][]schematypes.ProviderReadItem
	}

	GetInvestigationReportParams struct {
		InvestigationID uuid.UUID
		Selection       InvestigationReportSelection
	}

	// InvestigationOutputVersion holds one output version: exactly one field is set.
	InvestigationOutputVersion struct {
		Report     *ent.InvestigationReport
		Finding    *ent.InvestigationFindingVersion
		Hypothesis *ent.InvestigationHypothesisVersion
	}

	ListInvestigationFindingsParams struct {
		ent.ListParams
		InvestigationID uuid.UUID
	}

	ListInvestigationHypothesesParams struct {
		ent.ListParams
		InvestigationID uuid.UUID
	}

	InvestigationOutputService interface {
		PublishInvestigationReport(context.Context, InvestigationPublicationScope, PublishInvestigationReportParams) (*ent.InvestigationReport, error)
		PublishInvestigationFinding(context.Context, InvestigationPublicationScope, PublishInvestigationFindingParams) (*ent.InvestigationFindingVersion, error)
		PublishInvestigationAnswer(context.Context, InvestigationPublicationScope, PublishInvestigationAnswerParams) (*ent.InvestigationFindingVersion, error)
		PublishInvestigationHypothesis(context.Context, InvestigationPublicationScope, PublishInvestigationHypothesisParams) (*ent.InvestigationHypothesisVersion, error)

		GetInvestigationReport(context.Context, GetInvestigationReportParams) (*ent.InvestigationReport, error)

		ListInvestigationFindings(context.Context, ListInvestigationFindingsParams) (*ent.ListResult[ent.InvestigationFindingVersion], error)
		GetInvestigationFindingVersion(ctx context.Context, investigationID uuid.UUID, versionID uuid.UUID) (*ent.InvestigationFindingVersion, error)

		ListInvestigationHypotheses(context.Context, ListInvestigationHypothesesParams) (*ent.ListResult[ent.InvestigationHypothesisVersion], error)
		GetInvestigationHypothesisVersion(ctx context.Context, investigationID uuid.UUID, versionID uuid.UUID) (*ent.InvestigationHypothesisVersion, error)

		// GetInvestigationOutputVersion returns the investigation's report, finding version or hypothesis version with the ID, whichever it is.
		GetInvestigationOutputVersion(ctx context.Context, investigationID uuid.UUID, versionID uuid.UUID) (*InvestigationOutputVersion, error)
	}
)

type (
	SituationObservationRef = schematypes.SituationObservationRef

	// SituationObservation describes what an observation is of, from its stored state: its envelope with the
	// observed evidence.
	SituationObservation struct {
		SituationObservationEnvelope
		LastActivityAt time.Time
		EventIDs       []uuid.UUID
		// Revision increases whenever the observed evidence changes.
		Revision int
		// Alert describes an alert episode.
		Alert *schematypes.SituationAlertFacts
	}

	LoadSituationObservationsOptions struct {
		// History loads the observations' baselines.
		History bool
		// EnvelopeOnly loads only the envelopes, leaving the evidence empty. SituationService sets it for
		// LoadObservationEnvelopes; its LoadObservations always loads the evidence.
		EnvelopeOnly bool
	}

	// SituationObservationEnvelope describes an observation for display, from its stored state, without the
	// observed evidence.
	SituationObservationEnvelope struct {
		Ref SituationObservationRef
		// Title names the observation, also when it has no source.
		Title string
		// Source is the observation source that produced it, nil for a one-off observation.
		Source *SituationObservationEnvelopeSource
		// Attention is the source's attention level, and the default level for a one-off observation.
		// AttentionSetAt is when the source's level last changed, nil until it first changes.
		Attention      observationsource.AttentionLevel
		AttentionSetAt *time.Time
		Severity       schematypes.SignalSeverity
		Active         bool
		StartedAt      time.Time
		FinishedAt     *time.Time
		// EnvironmentID and EnvironmentSegmentID are the observation's place. EnvironmentID is the environment
		// it happened in; a situation observes only its own environment's. EnvironmentSegmentID is nil when
		// none was stated.
		EnvironmentID        uuid.UUID
		EnvironmentSegmentID *uuid.UUID
		// Summary is one line describing the observation's latest state.
		Summary string
		// Link is the page describing the observation's kind-specific detail, nil when its kind has none.
		Link *SituationObservationLink
		// HasMetric is whether its source has a metric, which SituationService.ReadObservationMetric reads.
		HasMetric bool
	}

	SituationObservationEnvelopeSource struct {
		ID uuid.UUID
		// EntityID is the source's knowledge entity, if any.
		EntityID *uuid.UUID
	}

	// ObservationMetric is what reading the metric of an observation's source needs.
	ObservationMetric struct {
		// SourceName names the source, as the system that runs its metric knows it.
		SourceName string
		// Expression is the query the observation's newest evidence stated, with the scheme, host and port of
		// the system that stated it. Both are empty when it stated none.
		Expression       string
		ExpressionOrigin string
		StartedAt        time.Time
		// FinishedAt is nil while the observation is open.
		FinishedAt *time.Time
		// ActiveLabels are the labels of the observation's active parts, such as an alert episode's firing
		// windows.
		ActiveLabels []map[string]string
	}

	// SituationObservationLink names the page describing an observation's kind-specific detail.
	SituationObservationLink struct {
		Kind SituationObservationLinkKind
		ID   uuid.UUID
	}

	// SituationObservationLinkKind is what an observation's detail page describes.
	SituationObservationLinkKind string

	// SituationDetail is a situation as one is shown: each of its observations, oldest attached first, with
	// what it is of.
	SituationDetail struct {
		Situation    *ent.Situation
		Observations []SituationDetailObservation
	}

	SituationDetailObservation struct {
		// Observation is the stored attachment: its group, when it was attached and why.
		Observation *ent.SituationObservation
		Envelope    SituationObservationEnvelope
	}

	// SituationObservationSource describes the observations of one kind, and the observation sources that
	// produce them.
	SituationObservationSource interface {
		SituationObservationKind() schematypes.SituationObservationKind
		// LoadObservations describes the referenced observations, in no particular order; unknown ones are left out.
		LoadObservations(ctx context.Context, refs []SituationObservationRef, opts LoadSituationObservationsOptions) ([]SituationObservation, error)
		// LockSourceObservations locks the producer that owns the observation source, so that it adds no
		// observation until the transaction ends, and returns the source's unclosed observations, including
		// ones no situation observes yet. It is the first lock taken in its transaction.
		LockSourceObservations(ctx context.Context, sourceID uuid.UUID) ([]SituationObservationRef, error)
	}

	// SituationObservationMetricSource is a SituationObservationSource whose observations' sources have a
	// metric to read.
	SituationObservationMetricSource interface {
		SituationObservationSource
		// ReadObservationMetric returns what reading the metric of the observation's source needs.
		ReadObservationMetric(ctx context.Context, ref SituationObservationRef) (*ObservationMetric, error)
	}

	// SituationStage is derived from stored times: closed if closed, raised if raised, otherwise a candidate.
	SituationStage string

	ListSituationsParams struct {
		ent.ListParams
		Stages      []SituationStage
		Muted       *bool
		OpenedAfter *time.Time
		// EnvironmentID limits the list to situations in the environment.
		EnvironmentID *uuid.UUID
	}

	// ListedSituation is a listed situation, without its observations, and how many it has.
	ListedSituation struct {
		Situation        *ent.Situation
		ObservationCount int
	}

	ListSituationJudgmentsParams struct {
		ent.ListParams
		SituationID uuid.UUID
	}

	CreateSituationParams struct {
		Title   string
		Summary string
		// Observations are observed outside any group.
		Observations      []SituationObservationRef
		ObservationGroups []SituationObservationGroupParams
		// Raise raises the new situation; nil leaves it a candidate.
		Raise *RaiseSituationParams
	}

	SituationObservationGroupParams struct {
		Title        string
		Body         *string
		Observations []SituationObservationRef
	}

	RaiseSituationParams struct {
		StartInvestigation bool
		Reason             string
	}

	SituationMute struct {
		Reason situation.MuteReason
	}

	SituationHold struct {
		// Until is when the hold ends; nil holds for the default length.
		Until *time.Time
	}

	CloseSituationParams struct {
		// Note is stored on the closed action. The close reason is decided from the situation's state.
		Note string
	}

	MergeSituationsParams struct {
		SourceID    uuid.UUID
		TargetID    uuid.UUID
		Explanation string
	}

	IncidentSituationLinkChanges struct {
		Added   []uuid.UUID
		Removed []uuid.UUID
	}

	SituationService interface {
		// ListSituations lists situations with their observation counts, not their observations.
		ListSituations(context.Context, ListSituationsParams) (*ent.ListResult[ListedSituation], error)
		GetSituation(context.Context, predicate.Situation) (*ent.Situation, error)
		// DescribeSituation loads the situation as GetSituation does, with each of its observations described
		// for display.
		DescribeSituation(ctx context.Context, id uuid.UUID) (*SituationDetail, error)
		// GetInvestigationSituation returns the newest situation the investigation investigates, with its
		// environment and observations, oldest attached first.
		GetInvestigationSituation(ctx context.Context, investigationID uuid.UUID) (*ent.Situation, error)
		// CreateSituation creates a situation in the environment of its observations, which must all be in one.
		CreateSituation(context.Context, CreateSituationParams) (*ent.Situation, error)

		RaiseSituation(context.Context, uuid.UUID, RaiseSituationParams) (*ent.Situation, error)
		// StartSituationInvestigation starts the investigation of an open, unmuted situation without raising it.
		StartSituationInvestigation(context.Context, uuid.UUID) (*ent.Situation, error)
		ListSituationJudgments(context.Context, ListSituationJudgmentsParams) (*ent.ListResult[ent.SituationJudgment], error)
		// MergeSituations merges the source into the target; both must be in one environment.
		MergeSituations(context.Context, MergeSituationsParams) (*ent.Situation, error)
		CloseSituation(context.Context, uuid.UUID, CloseSituationParams) (*ent.Situation, error)

		// SetSituationMute mutes the situation, or clears its mute when nil.
		SetSituationMute(context.Context, uuid.UUID, *SituationMute) (*ent.Situation, error)

		// SetSituationHold delays the situation's automatic closure, or clears the hold when nil.
		SetSituationHold(context.Context, uuid.UUID, *SituationHold) (*ent.Situation, error)

		// ListSituationEventIDs lists the events of the situation's observations.
		ListSituationEventIDs(context.Context, uuid.UUID) ([]uuid.UUID, error)

		// SyncIncidentLinks applies an incident write's situation link changes inside its transaction.
		SyncIncidentLinks(ctx context.Context, incidentID uuid.UUID, changes IncidentSituationLinkChanges) error

		// LoadObservations describes the referenced observations by reference, through the source of each
		// one's kind. An unknown observation, or a kind without a source, is invalid input.
		LoadObservations(ctx context.Context, refs []SituationObservationRef, opts LoadSituationObservationsOptions) (map[SituationObservationRef]SituationObservation, error)
		// LoadObservationEnvelopes describes the referenced observations for display by reference, through
		// the source of each one's kind. An unknown observation, or a kind without a source, is invalid input.
		LoadObservationEnvelopes(ctx context.Context, refs []SituationObservationRef) (map[SituationObservationRef]SituationObservationEnvelope, error)
		// LoadObservationScopes returns the stored scopes of the referenced observations, with their entities
		// and the entities' knowledge entities, by reference. An observation with no stored scope is absent.
		LoadObservationScopes(ctx context.Context, refs []SituationObservationRef) (map[SituationObservationRef]*ent.ObservationScope, error)
		// ReadObservationMetric returns what reading the metric of the observation's source needs. An
		// observation of a kind without metrics is invalid input.
		ReadObservationMetric(ctx context.Context, ref SituationObservationRef) (*ObservationMetric, error)

		// SetObservationSourceAttention sets how much the source may raise situations, as the current user.
		// Setting the current level changes nothing; a change tells situations that each of the source's
		// unclosed observations changed, including ones no situation observes yet.
		SetObservationSourceAttention(ctx context.Context, id uuid.UUID, level observationsource.AttentionLevel) (*ent.ObservationSource, error)
	}

	SituationObservationService interface {
		// NotifyObservationChanged tells situations that what an observation is of changed.
		NotifyObservationChanged(ctx context.Context, ref SituationObservationRef) error
		// NotifyStructureChanged tells situations that the knowledge structure observations resolve their
		// entities through changed.
		NotifyStructureChanged(ctx context.Context) error
	}
)

// SituationObservationLinkAlertDefinition links an alert episode to its definition's page.
const SituationObservationLinkAlertDefinition SituationObservationLinkKind = "alert_definition"

// SourceID is the ID of the observation source that produced it, nil for a one-off observation.
func (e SituationObservationEnvelope) SourceID() *uuid.UUID {
	if e.Source == nil {
		return nil
	}
	return &e.Source.ID
}

// SituationNoticeService posts a notice of each raised situation to the chat channel of every installation
// that sends them, and edits it as the situation changes.
type SituationNoticeService interface {
	// RetrySituationNotices marks the situation's failed notices sending and schedules a sync, which queues their
	// delivery.
	RetrySituationNotices(ctx context.Context, situationID uuid.UUID) error
}

// EventOnSituationUpdated says that a situation, or what is shown about it, may have changed. It carries
// only the ID: it is published inside the writing transaction and may be delivered before that commits, so
// handlers read nothing from it and schedule work that reads the situation later.
type EventOnSituationUpdated struct {
	SituationID uuid.UUID
}

func (EventOnSituationUpdated) MessageName() string { return "situation.updated.v1" }

const (
	SituationStageCandidate SituationStage = "candidate"
	SituationStageRaised    SituationStage = "raised"
	SituationStageClosed    SituationStage = "closed"
)

type (
	CreateSystemHazardParams struct {
		Title                 string
		Description           string
		PotentialConsequences string
	}

	AddSystemHazardRiskAssessmentParams struct {
		SystemHazardID uuid.UUID
		Likelihood     string
		Consequence    string
		RiskLevel      string
		Rationale      string
		AssessedAt     time.Time
	}

	ListSystemHazardRiskAssessmentsParams struct {
		ent.ListParams
		SystemHazardID uuid.UUID
	}

	SystemHazardService interface {
		CreateSystemHazard(context.Context, CreateSystemHazardParams) (*ent.SystemHazard, error)
		GetSystemHazard(context.Context, uuid.UUID) (*ent.SystemHazard, error)
		RetireSystemHazard(context.Context, uuid.UUID) (*ent.SystemHazard, error)

		AddSystemHazardRiskAssessment(context.Context, AddSystemHazardRiskAssessmentParams) (*ent.SystemHazardRiskAssessment, error)
		ListSystemHazardRiskAssessments(context.Context, ListSystemHazardRiskAssessmentsParams) (*ent.ListResult[ent.SystemHazardRiskAssessment], error)
		GetLatestSystemHazardRiskAssessment(context.Context, uuid.UUID) (*ent.SystemHazardRiskAssessment, error)
	}
)

type (
	ListPlaybooksParams struct {
		ent.ListParams
		AlertID uuid.UUID
	}

	PlaybookService interface {
		ListPlaybooks(context.Context, ListPlaybooksParams) (*ent.ListResult[ent.Playbook], error)
		GetPlaybook(context.Context, uuid.UUID) (*ent.Playbook, error)
		SetPlaybook(context.Context, *ent.Playbook) (*ent.Playbook, error)
	}
)

type (
	IncidentMetadata struct {
		Roles      ent.IncidentRoles
		Types      ent.IncidentTypes
		Fields     ent.IncidentFields
		Severities ent.IncidentSeverities
		Tags       ent.IncidentTags
	}

	ListIncidentsParams struct {
		ent.ListParams
		// Resolved filters by whether the incident has a resolution milestone.
		Resolved     *bool
		SeverityId   uuid.UUID
		UserId       uuid.UUID
		OpenedAfter  time.Time
		OpenedBefore time.Time
	}

	// UpdateIncidentParams leaves a nil value unchanged and replaces a set one.
	UpdateIncidentParams struct {
		Title          *string
		Summary        *string
		SeverityID     *uuid.UUID
		ClearSeverity  bool
		TypeID         *uuid.UUID
		ClearType      bool
		FieldOptionIDs *[]uuid.UUID
		TagIDs         *[]uuid.UUID
	}

	// RecordObservedIncidentParams describe an incident observed from a provider, identified within the tenant
	// by its provider resource reference.
	RecordObservedIncidentParams struct {
		ProviderResourceRef ProviderResourceRef
		Title               string
		Summary             string
		SeverityID          uuid.UUID
		TypeID              uuid.UUID
		OpenedAt            time.Time
	}

	// IncidentDetailsService reads incidents and writes what does not depend on incident management being on.
	IncidentDetailsService interface {
		GetIncident(context.Context, predicate.Incident) (*ent.Incident, error)
		ListIncidents(context.Context, ListIncidentsParams) (*ent.ListResult[ent.Incident], error)

		GetIncidentMetadata(context.Context) (*IncidentMetadata, error)
		ListIncidentTypes(context.Context) (ent.IncidentTypes, error)
		ListIncidentTags(context.Context) (ent.IncidentTags, error)
		ListIncidentSeverities(context.Context) (ent.IncidentSeverities, error)
		ListIncidentRoles(context.Context) (ent.IncidentRoles, error)

		ListMilestones(ctx context.Context, incidentID uuid.UUID) (ent.IncidentMilestones, error)
		GetMilestone(context.Context, uuid.UUID) (*ent.IncidentMilestone, error)
		SetMilestoneMetadata(ctx context.Context, id uuid.UUID, metadata map[string]string) error

		UpdateIncident(context.Context, uuid.UUID, UpdateIncidentParams) (*ent.Incident, error)
		LinkSituation(ctx context.Context, incidentID uuid.UUID, situationID uuid.UUID) error
		UnlinkSituation(ctx context.Context, incidentID uuid.UUID, situationID uuid.UUID) error
		ArchiveIncident(context.Context, uuid.UUID) error
		SetChatChannel(ctx context.Context, id uuid.UUID, channelID string) error
		SetChatDetailsMessage(ctx context.Context, id uuid.UUID, messageID string) error
		RecordObservedIncident(context.Context, RecordObservedIncidentParams) (uuid.UUID, error)
	}

	DeclareIncidentParams struct {
		Title          string
		Summary        string
		SeverityID     *uuid.UUID
		TypeID         *uuid.UUID
		FieldOptionIDs []uuid.UUID
		TagIDs         []uuid.UUID
		SituationIDs   []uuid.UUID
		DeclaredByID   uuid.UUID
	}

	AddIncidentMilestoneParams struct {
		IncidentID uuid.UUID
		Kind       incidentmilestone.Kind
		// Timestamp defaults to now.
		Timestamp   time.Time
		Description string
		// UserID is nil for a milestone recorded by Rezible.
		UserID *uuid.UUID
		// Source is where the milestone was recorded, such as web.
		Source string
	}

	// UpdateIncidentMilestoneParams leaves a nil value unchanged. A milestone's kind never changes.
	UpdateIncidentMilestoneParams struct {
		Timestamp   *time.Time
		Description *string
	}

	// IncidentManagementService runs incident response. Every write needs incident management to be on.
	IncidentManagementService interface {
		Declare(context.Context, DeclareIncidentParams) (*ent.Incident, error)
		AddMilestone(context.Context, AddIncidentMilestoneParams) (*ent.IncidentMilestone, error)
		UpdateMilestone(context.Context, uuid.UUID, UpdateIncidentMilestoneParams) (*ent.IncidentMilestone, error)
		SetRoleAssignment(ctx context.Context, incidentID uuid.UUID, roleID uuid.UUID, userID uuid.UUID) (*ent.IncidentRoleAssignment, error)
		RemoveRoleAssignment(ctx context.Context, assignmentID uuid.UUID) error
	}

	EventOnIncidentUpdated struct {
		Created    bool
		IncidentId uuid.UUID
	}

	EventOnIncidentMilestoneUpdated struct {
		Created     bool
		IncidentId  uuid.UUID
		MilestoneId uuid.UUID
	}

	EventOnIncidentImpactsUpdated struct {
		IncidentId uuid.UUID
	}
)

func (EventOnIncidentUpdated) MessageName() string          { return "incident.updated.v1" }
func (EventOnIncidentMilestoneUpdated) MessageName() string { return "incident.milestone-updated.v1" }

type (
	DebriefService interface {
		CreateDebrief(ctx context.Context, incidentId uuid.UUID, userId uuid.UUID) (*ent.IncidentDebrief, error)
		GetDebrief(ctx context.Context, id uuid.UUID) (*ent.IncidentDebrief, error)
		GetUserDebrief(ctx context.Context, incidentId uuid.UUID, userId uuid.UUID) (*ent.IncidentDebrief, error)
		AddDebriefMessage(ctx context.Context, debriefId uuid.UUID, text string) (*ent.IncidentDebriefMessage, error)

		StartDebrief(ctx context.Context, debriefId uuid.UUID) (*ent.IncidentDebrief, error)
		CompleteDebrief(ctx context.Context, debriefId uuid.UUID) (*ent.IncidentDebrief, error)
	}
)

type (
	ListDiscussionThreadsParams struct {
		ent.ListParams
		AnalysisID      uuid.UUID
		RetrospectiveID uuid.UUID
		// TargetKind, if set, lists threads with that kind of target; TargetID, which needs it, one target.
		TargetKind DiscussionThreadTargetKind
		TargetID   uuid.UUID
		Resolved   *bool
	}

	// DiscussionThreadTargetKind is the kind of thing a discussion thread is about, within its owner.
	DiscussionThreadTargetKind string

	ListDiscussionCommentsParams struct {
		ent.ListParams
		ThreadID uuid.UUID
		ParentID uuid.UUID
	}

	CreateDiscussionThreadParams struct {
		AnalysisID      *uuid.UUID
		RetrospectiveID *uuid.UUID
		TargetKind      *DiscussionThreadTargetKind
		TargetID        *uuid.UUID
		InitialMessage  string
	}

	CreateDiscussionCommentParams struct {
		ThreadID uuid.UUID
		Content  string
	}

	UpdateDiscussionCommentParams struct {
		Content string
	}

	DiscussionService interface {
		ListThreads(context.Context, ListDiscussionThreadsParams) (*ent.ListResult[ent.DiscussionThread], error)
		GetThread(context.Context, uuid.UUID) (*ent.DiscussionThread, error)
		CreateThread(context.Context, CreateDiscussionThreadParams) (*ent.DiscussionThread, error)

		ListComments(context.Context, ListDiscussionCommentsParams) (*ent.ListResult[ent.DiscussionComment], error)
		GetComment(context.Context, uuid.UUID) (*ent.DiscussionComment, error)
		CreateComment(context.Context, CreateDiscussionCommentParams) (*ent.DiscussionComment, error)
		UpdateComment(context.Context, uuid.UUID, UpdateDiscussionCommentParams) (*ent.DiscussionComment, error)
	}
)

const (
	DiscussionThreadTargetFinding               DiscussionThreadTargetKind = "finding"
	DiscussionThreadTargetEntry                 DiscussionThreadTargetKind = "entry"
	DiscussionThreadTargetKnowledgeEntity       DiscussionThreadTargetKind = "knowledge_entity"
	DiscussionThreadTargetKnowledgeRelationship DiscussionThreadTargetKind = "knowledge_relationship"
	DiscussionThreadTargetNormalizedEvent       DiscussionThreadTargetKind = "normalized_event"
)

var DiscussionThreadTargetKinds = []DiscussionThreadTargetKind{
	DiscussionThreadTargetFinding,
	DiscussionThreadTargetEntry,
	DiscussionThreadTargetKnowledgeEntity,
	DiscussionThreadTargetKnowledgeRelationship,
	DiscussionThreadTargetNormalizedEvent,
}

type (
	RetrospectiveReportComposition struct {
		SelectedFindingEntries ent.SystemAnalysisEntries
		Tasks                  ent.Tasks
	}

	RetrospectiveReport struct {
		SelectedFindings []uuid.UUID
	}

	SetRetrospectiveReportParams struct {
		SelectedFindingEntryIDs []uuid.UUID
	}

	SetReviewDecisionParams struct {
		ReviewerID uuid.UUID
		Decision   review.State
		Feedback   string
	}

	RetrospectiveService interface {
		GetRetrospective(context.Context, predicate.Retrospective) (*ent.Retrospective, error)
		SetOwner(ctx context.Context, id, userID uuid.UUID) (*ent.Retrospective, error)
		RequestReview(ctx context.Context, id uuid.UUID, reviewerIDs []uuid.UUID) (*ent.Retrospective, error)
		AddReviewer(ctx context.Context, id, userID uuid.UUID) (*ent.Retrospective, error)
		RemoveReviewer(ctx context.Context, id, userID uuid.UUID) (*ent.Retrospective, error)
		SetReviewDecision(ctx context.Context, id uuid.UUID, params SetReviewDecisionParams) (*ent.Retrospective, error)
		CloseReview(ctx context.Context, id uuid.UUID) (*ent.Retrospective, error)
		SkipReview(ctx context.Context, id uuid.UUID, reason string) (*ent.Retrospective, error)
		CreateForIncident(context.Context, uuid.UUID) (*ent.Retrospective, error)

		GetReportComposition(context.Context, uuid.UUID) (*RetrospectiveReportComposition, error)
		SetReport(context.Context, uuid.UUID, SetRetrospectiveReportParams) (*RetrospectiveReport, error)
	}
)

type (
	ListTasksParams struct {
		ent.ListParams
		IncidentID    uuid.UUID
		OwnerID       uuid.UUID
		SourceEntryID uuid.UUID
		State         task.State
	}

	SetTaskParams struct {
		Title         *string
		Description   *string
		IncidentID    *uuid.UUID
		OwnerID       *uuid.UUID
		DueAt         *time.Time
		SourceEntryID *uuid.UUID
		TicketIDs     []uuid.UUID
	}

	TaskService interface {
		ListTasks(context.Context, ListTasksParams) (*ent.ListResult[ent.Task], error)
		GetTask(context.Context, uuid.UUID) (*ent.Task, error)
		SetTask(context.Context, uuid.UUID, SetTaskParams) (*ent.Task, error)
		ArchiveTask(context.Context, uuid.UUID) error
	}
)

type (
	ListOncallRostersParams = struct {
		ent.ListParams
		TeamID uuid.UUID
		UserID uuid.UUID
	}

	ListOncallSchedulesParams = struct {
		ent.ListParams
		UserID uuid.UUID
	}

	OncallRostersService interface {
		ListRosters(context.Context, ListOncallRostersParams) (*ent.ListResult[ent.OncallRoster], error)
		GetRosterByID(ctx context.Context, id uuid.UUID) (*ent.OncallRoster, error)
		GetRosterBySlug(ctx context.Context, slug string) (*ent.OncallRoster, error)
		GetRosterByScheduleId(ctx context.Context, scheduleId uuid.UUID) (*ent.OncallRoster, error)

		ListSchedules(ctx context.Context, params ListOncallSchedulesParams) (*ent.ListResult[ent.OncallSchedule], error)
	}

	ListOncallShiftsParams struct {
		ent.ListParams
		UserID uuid.UUID
		Anchor time.Time
		Window time.Duration
	}

	OncallShiftHandoverSection struct {
		Header  string            `json:"header"`
		Kind    string            `json:"kind"`
		Content *prosemirror.Node `json:"jsonContent,omitempty"`
	}

	OncallShiftsService interface {
		ListShifts(ctx context.Context, params ListOncallShiftsParams) (*ent.ListResult[ent.OncallShift], error)
		GetShiftByID(ctx context.Context, id uuid.UUID) (*ent.OncallShift, error)
		GetAdjacentShifts(ctx context.Context, id uuid.UUID) (*ent.OncallShift, *ent.OncallShift, error)

		GetShiftHandover(ctx context.Context, id uuid.UUID) (*ent.OncallShiftHandover, error)
		GetHandoverForShift(ctx context.Context, shiftId uuid.UUID) (*ent.OncallShiftHandover, error)
		UpdateShiftHandover(ctx context.Context, handover *ent.OncallShiftHandover) (*ent.OncallShiftHandover, error)
		SendShiftHandover(ctx context.Context, id uuid.UUID) (*ent.OncallShiftHandover, error)
	}

	OncallMetricsService interface {
		GetShiftMetrics(ctx context.Context, id uuid.UUID) (*ent.OncallShiftMetrics, error)
		GetComparisonShiftMetrics(ctx context.Context, from, to time.Time) (*ent.OncallShiftMetrics, error)
	}
)
