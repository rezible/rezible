package rez

import (
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"net/url"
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

	"github.com/rezible/rezible/ent/autowatchdefinition"
	cl "github.com/rezible/rezible/ent/changelink"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/ent/incidentchange"
	"github.com/rezible/rezible/ent/incidentmilestone"
	ifvl "github.com/rezible/rezible/ent/investigationfindingversionlink"
	ihv "github.com/rezible/rezible/ent/investigationhypothesisversion"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ler "github.com/rezible/rezible/ent/learningextractionrun"
	"github.com/rezible/rezible/ent/observationsource"
	ol "github.com/rezible/rezible/ent/operationallearning"
	ov "github.com/rezible/rezible/ent/outcomeverification"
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
		// PublishEphemeral sends only to current live subscribers and cannot run inside a transaction.
		PublishEphemeral(context.Context, any) error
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
		// EntityID names the existing entity the ref identifies when no alias holds its resource ref yet:
		// evidence on the ref creates its alias on that entity, and a relationship endpoint resolves to it without
		// one. Only contributions set it, to edit subjects their sources identify.
		EntityID uuid.UUID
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
		// PreviewMergeEntities reports what MergeEntities would change merging the two entities now, without
		// changing anything. It is nil when the two are one entity.
		PreviewMergeEntities(ctx context.Context, entityIDs [2]uuid.UUID) (*MergeEntitiesPreview, error)
	}

	MergeEntitiesParams struct {
		// ProposalID is the proposal being confirmed. Each moved alias is marked with it.
		ProposalID uuid.UUID
		// EntityIDs are the two entities the caller found holding the proposal's values.
		EntityIDs [2]uuid.UUID
		// Precondition, when set, is checked once the entities are locked, with the preview of the merge about to
		// run, or nil when the names are already on one entity. Its error refuses the merge.
		Precondition func(context.Context, *MergeEntitiesPreview) error
	}

	MergeEntitiesResult struct {
		// SurvivorID is the entity that holds both values.
		SurvivorID uuid.UUID
		// Merged is false when the values were already on one entity, so nothing was merged.
		Merged bool
		// RetiredHealthProfiles counts the merged entity's health profiles retired because the survivor already
		// has one in their environment. The survivor's configuration is kept.
		RetiredHealthProfiles int
	}

	// MergeEntitiesPreview is what merging two entities would move to the survivor.
	MergeEntitiesPreview struct {
		Survivor *ent.KnowledgeEntity
		Merged   *ent.KnowledgeEntity
		// The rows referring to the merged entity that would refer to the survivor.
		LearningSubjects int
		// ChangeInvolvements are the change point involvements naming the merged entity.
		ChangeInvolvements int
		// RetiredHealthProfiles counts the merged entity's health profiles the merge would retire, because the
		// survivor has its own profile in their environment.
		RetiredHealthProfiles int
		// ImpliedProposals are the other proposals confirming would settle, with the status each is shown in, and
		// Fingerprint identifies the preview with them. Both are set by KnowledgeProposalService.PreviewMerge;
		// ConfirmProposal requires the fingerprint and settles only those proposals, in those statuses.
		ImpliedProposals []*ent.KnowledgeProposal
		Fingerprint      string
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
		// ResolveService finds the service the ref names: by ID, or by an exact display name or linking value,
		// ignoring case.
		ResolveService(ctx context.Context, ref string) (*ent.KnowledgeEntity, error)
		// ListNeighbours lists the current relationships of the entities, ordered by relationship ID, each with the
		// neighbour one hop away, at most limit relationships (all when limit <= 0). A merged entity reads the
		// survivor's relationships, and entities naming the same survivor are listed once.
		ListNeighbours(ctx context.Context, entityIDs []uuid.UUID, limit int) ([]KnowledgeNeighbour, error)
	}

	// KnowledgeNeighbour is an entity's current relationship to a neighbour one hop away. A relationship between two
	// of the listed entities is one neighbour for each of them.
	KnowledgeNeighbour struct {
		Relationship *ent.KnowledgeRelationship
		// EntityID is the listed entity's ID after merge redirects.
		EntityID  uuid.UUID
		Neighbour *ent.KnowledgeEntity
		// DependsOn is set when the entity depends on the neighbour and DependedOn when the neighbour depends on
		// it: both for a mutual dependency, neither when the relationship is not a dependency.
		DependsOn, DependedOn bool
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

	ListChangePointsParams struct {
		// Kind is the normalized event kind, for example projections.KindDeployment. Required.
		Kind string
		// EntityID selects change points with involvement on one of the entity's aliases. Required. A merged
		// entity's ID is resolved to the survivor first.
		EntityID uuid.UUID
		// Roles, when set, keeps only involvement with one of these roles, which must be roles of Kind. When
		// empty, every role of Kind counts (projections.InvolvementRoles(Kind)).
		Roles []string
		// From and To bound the change point time. A zero time leaves that side unbounded.
		From, To                   time.Time
		FromInclusive, ToInclusive bool
		// EnvironmentID, when set, keeps only change points in the environment, or with OutsideEnvironment only
		// those in another one.
		EnvironmentID      *uuid.UUID
		OutsideEnvironment bool
		// RankedSegments, when set, keeps only change points matching one of the selections and orders them by
		// the earliest matching selection before OccurredAt descending.
		RankedSegments []SegmentSelection
		// Limit is 1 to 100.
		Limit int
	}

	ChangePoint struct {
		// ChangePoint is the row, with its latest event, environment, archived or not, and a deployment's
		// details loaded.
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

	// ChangePointService owns change points: evidence-backed runtime changes, each a ChangePoint row over its
	// latest normalized event, with its involvement, and the ChangeLink rows attributing proposals to them.
	ChangePointService interface {
		// RecordDeployment records the event's rollout from all its received phases (projections.NewDeploymentRollout),
		// ingesting each phase's evidence first. Until the rollout's change point exists, only a phase received in a
		// watched environment records it, once a phase names the deployed service, pinned to that phase's
		// environment and segment; any other phase records nothing. It reconciles which deployments of the same
		// service, environment, segment and repository revert another, and publishes EventOnDeploymentRecorded. It
		// schedules the attribution of the deployment's proposals (jobs.AttributeDeploymentChanges), and of every
		// deployment whose attribution the recording can change: in the deployment's histories before and after,
		// those following it through the next succeeded one, and those whose reverted deployment changed.
		RecordDeployment(ctx context.Context, params RecordDeploymentParams) error
		// ListEntityDeploymentIDs lists the deployments whose changed subject or repository is the entity.
		ListEntityDeploymentIDs(ctx context.Context, entityID uuid.UUID) ([]uuid.UUID, error)
		// ReconcileMovedDeployments recomputes which deployments revert another after the deployments moved into
		// other histories, as an entity merge moves those of the merged entity into the survivor's, and schedules
		// the attribution of the deployments that can change.
		ReconcileMovedDeployments(ctx context.Context, pointIDs []uuid.UUID) error
		// ListChangePoints lists change points of one kind involving the entity, newest first.
		ListChangePoints(context.Context, ListChangePointsParams) (*ChangePoints, error)
		// ListServiceChanges lists a service's deployments in a window with the merged proposals linked to each.
		ListServiceChanges(ctx context.Context, params ListServiceChangesParams) (*ServiceChanges, error)
		// ListRuntimeChanges lists the tenant's change points, most recent first, each with its environment,
		// segment, deployment details, changed subjects' entities and change links.
		ListRuntimeChanges(ctx context.Context, params ListRuntimeChangesParams) (*ent.ListResult[ent.ChangePoint], error)
		// GetRuntimeChange gets a change point loaded as ListRuntimeChanges lists it, its links with their
		// proposals.
		GetRuntimeChange(ctx context.Context, id uuid.UUID) (*ent.ChangePoint, error)
	}

	ListRuntimeChangesParams struct {
		ent.ListParams
		// Kind, when set, keeps only change points of the kind.
		Kind string
	}

	ListChangeProposalsParams struct {
		ent.ListParams
		// State, when set, keeps only proposals in the state.
		State string
	}

	// ChangeProposalService owns change proposals: proposed changes before rollout, each a ChangeProposal row over
	// its latest normalized code_change event, with an immutable revision per pair of base and head revisions.
	ChangeProposalService interface {
		// RecordProposal makes the event the proposal's latest if it sorts after the current one, by occurred_at
		// then event ID, and records the event's revision with the event's involvement when the proposal has no
		// revision of the pair yet. The event's involvement evidence must already be ingested. When the proposal
		// is merged, it schedules the attribution of the repository's deployments recorded shortly before the
		// merge.
		RecordProposal(ctx context.Context, event *ent.NormalizedEvent) error
		// ListProposals lists the tenant's proposals, most recently changed first, each with its repository and
		// change links.
		ListProposals(ctx context.Context, params ListChangeProposalsParams) (*ent.ListResult[ent.ChangeProposal], error)
		// GetProposal gets a proposal with its repository, its revisions in the order they were recorded, and its
		// change links with their change points' environments and deployment details.
		GetProposal(ctx context.Context, id uuid.UUID) (*ent.ChangeProposal, error)
		// CountMergedProposals counts the repository's proposals merged in [From, To], up to Limit, and whether
		// more were merged.
		CountMergedProposals(ctx context.Context, params CountMergedProposalsParams) (int, bool, error)
		// CurrentRevision is the proposal's revision of its current pair of base and head revisions, among its
		// loaded revisions, or nil when they hold none. A pair the proposal returns to keeps the revision first
		// recorded for it, so the most recently recorded revision is not necessarily the current one.
		CurrentRevision(proposal *ent.ChangeProposal) *ent.ChangeProposalRevision
	}

	CountMergedProposalsParams struct {
		// RepositoryEntityID is resolved to the survivor of a merge first.
		RepositoryEntityID uuid.UUID
		From, To           time.Time
		Limit              int
	}
)

type (
	RecordDeploymentParams struct {
		// Event is one of the rollout's deployment events.
		Event *ent.NormalizedEvent
		// IngestEvidence ingests a phase event's involvement evidence, in the recording's transaction.
		IngestEvidence func(ctx context.Context, event *ent.NormalizedEvent) error
	}

	// EventOnDeploymentRecorded says that a deployment's rollout was recorded from a phase. It is published inside
	// the writing transaction, so handlers read the deployment later.
	EventOnDeploymentRecorded struct {
		ChangePointID uuid.UUID
	}

	// EventOnDeploymentAttributed says that a deployment's attribution was written: its linked proposals and the
	// deployment it reverts. It is published inside the writing transaction.
	EventOnDeploymentAttributed struct {
		ChangePointID uuid.UUID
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
		// PreviewMerge reports what confirming the proposal would change by merging the entities holding its
		// values now, including the other proposals it would also confirm because the merge would put both their
		// values on one entity. It is nil when confirming would merge nothing.
		PreviewMerge(context.Context, *ent.KnowledgeProposal) (*MergeEntitiesPreview, error)
		// ConfirmProposal confirms a pending or rejected proposal as the user in the context, merging the two
		// entities holding its values. Confirming is final. It refuses with ErrConflict when the merge's impact
		// is no longer the one whose fingerprint the person was shown, empty when no merge was shown. It returns
		// the proposal as GetProposalWithValues does.
		ConfirmProposal(ctx context.Context, id uuid.UUID, expectedMergeImpact string) (*KnowledgeProposalWithValues, error)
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

func (EventOnDeploymentRecorded) MessageName() string   { return "deployment.recorded.v1" }
func (EventOnDeploymentAttributed) MessageName() string { return "deployment.attributed.v1" }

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
		AnalysisID uuid.UUID
		Reference  *string
		// AuthorID is set on create only; nil for an entry Rezible wrote.
		AuthorID    *uuid.UUID
		Kind        sae.Kind
		Title       string
		Body        string
		OccurredAt  *time.Time
		SetSubjects []SetSystemAnalysisEntrySubjectParams
		// Action is the intervention details of an action entry, which then needs OccurredAt.
		Action *SystemAnalysisActionDetails
	}

	// SystemAnalysisActionDetails are what an action entry did, who recorded it, and whether recorded facts
	// support it as a remedy. Origin and ChangePointID are set on create only.
	SystemAnalysisActionDetails struct {
		Kind           sae.ActionKind
		Origin         sae.ActionOrigin
		RemedialIntent sae.RemedialIntent
		// ChangePointID is the deployment an observed action is.
		ChangePointID *uuid.UUID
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
		ValidateUserSettings([]byte) error
		// GetInstalledIntegration resolves a saved installation. It decodes the saved configuration
		// deterministically: it allocates no identifier, writes nothing and makes no provider requests.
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
		// DecodeInstallationConfig validates a stored provider-issued option with the rules that apply to saved
		// installations. It generates no identity.
		DecodeInstallationConfig([]byte) (IntegrationInstallationConfig, error)
	}

	CompleteIntegrationOAuth2FlowParams struct {
		Code           string
		State          string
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
		// LookupInstallation returns the one installation the params select, or an Ent not-found error.
		LookupInstallation(context.Context, LookupInstallationParams) (*ent.Integration, error)
		ListInstallations(context.Context) ([]*ent.Integration, error)
	}

	// LookupInstallationParams selects one installation by exactly one of these forms: ID; Name and ID; ID and
	// AuthorizationID; Name and ProviderInstallationRef; Name and WebhookTokenHash. Any other combination is
	// invalid input.
	LookupInstallationParams struct {
		ID                      uuid.UUID
		Name                    string
		AuthorizationID         uuid.UUID
		ProviderInstallationRef string
		WebhookTokenHash        []byte
	}

	// IntegrationInstallationRemover deletes saved installations without resolving integration definitions.
	IntegrationInstallationRemover interface {
		// DeleteInstallation deletes the installation. With an authorization ID, it deletes it only while that is
		// still the installation's authorization, and does nothing otherwise.
		DeleteInstallation(ctx context.Context, id uuid.UUID, authorizationID *uuid.UUID) error
	}

	// InstalledIntegrationGetter resolves saved installations through their integration definitions.
	// Unlike IntegrationInstallationLookup, it depends on the integration registry.
	InstalledIntegrationGetter interface {
		GetInstalledIntegration(context.Context, uuid.UUID) (InstalledIntegration, error)
		// ListAllInstalled resolves every installation, and fails when any one cannot be resolved.
		ListAllInstalled(ctx context.Context) ([]InstalledIntegration, error)
		// ResolveInstalled resolves each installation of a registered integration, oldest first by creation time
		// and ID. An installation that cannot be resolved is kept with its error. It fails only when the
		// installations cannot be loaded.
		ResolveInstalled(ctx context.Context) ([]InstallationResolution, error)
	}

	// InstallationResolution is the result of resolving one saved installation: its definition, and either
	// the installation or why it could not be resolved.
	InstallationResolution struct {
		ID           uuid.UUID
		Definition   IntegrationDefinition
		Installation InstalledIntegration
		Err          error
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
		// InstallFromUserInstallationTargets installs the selected targets of the user's claimed setup and consumes
		// the setup, so a selection installs once.
		InstallFromUserInstallationTargets(ctx context.Context, name string, resourceRefs []string) ([]InstalledIntegration, error)

		// UpdateInstallation replaces the installation's user settings after validating them.
		UpdateInstallation(ctx context.Context, id uuid.UUID, userSettings []byte) (InstalledIntegration, error)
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
		// Kinds limits the list to events of any of these kinds; empty lists every kind.
		Kinds                []string
		From                 time.Time
		To                   time.Time
		SituationID          uuid.UUID
		AnalysisID           uuid.UUID
		AlertID              uuid.UUID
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
		// organization seeder in the same transaction.
		CreateOrganization(context.Context, func(*ent.OrganizationMutation)) (*ent.Organization, error)
		SetPreferences(context.Context, uuid.UUID, func(*ent.OrganizationPreferencesMutation)) (*ent.OrganizationPreferences, error)
		IsIncidentManagementEnabled(context.Context) (bool, error)
		CompleteOrgSetup(context.Context, uuid.UUID, CompleteOrgSetupParams) (*ent.Organization, error)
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

	// AutoWatchDefinitionService manages the definitions that create watches and decides which definitions a
	// deployment matches. A definition starts in shadow mode, and its watches read only once its metric definition
	// is verified against the datasource it reads.
	AutoWatchDefinitionService interface {
		// ListAutoWatchDefinitions lists the matching definitions, active ones first, newest first, each with its
		// scope.
		ListAutoWatchDefinitions(ctx context.Context, params ListAutoWatchDefinitionsParams) ([]*ent.AutoWatchDefinition, error)
		GetAutoWatchDefinition(ctx context.Context, id uuid.UUID) (*ent.AutoWatchDefinition, error)
		// CreateAutoWatchDefinition creates a shadow definition with its scope and observation source, then verifies
		// its metric definition.
		CreateAutoWatchDefinition(ctx context.Context, params CreateAutoWatchDefinitionParams) (*ent.AutoWatchDefinition, error)
		// UpdateAutoWatchDefinition replaces an active definition's title, reasoning, scope and metric definition,
		// which clears its verification, then verifies it again. The watches the definition created keep their
		// scope and check.
		UpdateAutoWatchDefinition(ctx context.Context, id uuid.UUID, params UpdateAutoWatchDefinitionParams) (*ent.AutoWatchDefinition, error)
		// VerifyAutoWatchDefinition checks an active definition's current check against its metrics installation's
		// current datasource, setting verified_at when it passes.
		VerifyAutoWatchDefinition(ctx context.Context, id uuid.UUID) (*ent.AutoWatchDefinition, error)
		// MatchAutoWatchDefinitions finds the active definitions whose scope the deployment matches, and whether
		// each may read now. A scope matches when it names no environment or the
		// deployment's, and no entity or one the deployment changed.
		MatchAutoWatchDefinitions(ctx context.Context, changePointID uuid.UUID) ([]AutoWatchMatch, error)
		// AutoWatchDefinitionReadEligibility is whether each definition may read now, by definition ID, as
		// MatchAutoWatchDefinitions decides it.
		AutoWatchDefinitionReadEligibility(ctx context.Context, definitions []*ent.AutoWatchDefinition) map[uuid.UUID]WatchReadEligibility
		// SetAutoWatchDefinitionMode switches an active definition between shadow and notices_enabled, as an admin.
		// Enabling notices needs a verified definition. Watches keep the mode they were created with.
		SetAutoWatchDefinitionMode(ctx context.Context, id uuid.UUID, mode autowatchdefinition.Mode) (*ent.AutoWatchDefinition, error)
		// SetAutoWatchDefinitionEnabled disables a definition, or enables a disabled one whose scope's environment,
		// if any, is active and watched, as an admin. Its mode and observation source are kept.
		SetAutoWatchDefinitionEnabled(ctx context.Context, id uuid.UUID, enabled bool) (*ent.AutoWatchDefinition, error)
		// ResolveWatchCheck validates a check as a definition's and verifies its read against its installation's
		// current datasource, then returns the check a watch freezes, with thresholds and that datasource. A check
		// that cannot read now is refused.
		ResolveWatchCheck(ctx context.Context, check schematypes.WatchCheckConfig) (schematypes.WatchCheckConfig, error)
	}

	// EntityHealthService manages the health objectives managers declare for a knowledge entity in one
	// environment, and serves the entity's current health and its recorded assessments. Configuration and preview
	// require organization management; any member of the organization reads health and assessments. Reads make no
	// provider or model call and store nothing.
	EntityHealthService interface {
		// GetEntityHealth derives the entity's health in the environment now, from each current check's latest
		// assessment in the profile's current version. An entity without a profile there is unknown, as unconfigured.
		GetEntityHealth(ctx context.Context, scope EntityHealthScopeParams) (*EntityHealth, error)
		// ListEntityHealthAssessments lists the assessments recorded for the entity in the environment, newest
		// evidence first, across every version of its profiles there.
		ListEntityHealthAssessments(ctx context.Context, params ListEntityHealthAssessmentsParams) (*ent.ListResult[ent.EntityHealthAssessment], error)
		// GetEntityHealthAssessment returns a recorded assessment with its check and the queries of its provider read.
		GetEntityHealthAssessment(ctx context.Context, id uuid.UUID) (*EntityHealthAssessmentDetail, error)
		// GetEntityHealthProfile returns the entity's profile in the environment with its current checks, for a
		// manager to edit, with what enabling it needs. An entity without a profile there has none to edit.
		GetEntityHealthProfile(ctx context.Context, scope EntityHealthScopeParams) (*EntityHealthProfileView, error)
		// PreviewEntityHealthBinding verifies a check's read against its installation's current datasource, for a
		// manager to confirm the entity, environment and segment its selectors isolate. It stores nothing.
		PreviewEntityHealthBinding(ctx context.Context, params PreviewEntityHealthBindingParams) (*EntityHealthBindingPreview, error)
		// SaveEntityHealthProfile creates or replaces the entity's profile in the environment and chooses whether it
		// polls, at the expected version. Every effective change increments the version, which revokes the checks'
		// claims and resets their current evidence. A conflict or a rejected check leaves the profile unchanged.
		SaveEntityHealthProfile(ctx context.Context, params SaveEntityHealthProfileParams) (*ent.EntityHealthProfile, error)
	}

	// EntityHealthScopeParams names the entity and environment a profile is about. Both are required.
	EntityHealthScopeParams struct {
		EntityID      uuid.UUID
		EnvironmentID uuid.UUID
	}

	// EntityHealthProfileState is the state of an entity's health profile in one environment.
	EntityHealthProfileState string

	// EntityHealth is an entity's health in one environment at AsOf, derived with the status of each of its
	// profile's current checks at the same time. Nothing about it is stored.
	EntityHealth struct {
		// Scope is the entity, after any merge, and the environment.
		Scope EntityHealthScopeParams
		AsOf  time.Time
		// Profile is the entity's profile in the environment; nil when it has none.
		Profile      *ent.EntityHealthProfile
		ProfileState EntityHealthProfileState
		Verdict      schematypes.EntityHealthVerdict
		Reasons      []schematypes.EntityHealthReason
		// Covered counts the checks with fresh, valid and sufficient evidence, of Total.
		Covered int
		Total   int
		Checks  []EntityHealthCheckStatus
	}

	// EntityHealthCheckStatus is a configured check's state at its entity's health's AsOf.
	EntityHealthCheckStatus struct {
		Check   *ent.EntityHealthCheck
		Verdict schematypes.EntityHealthVerdict
		Reasons []schematypes.EntityHealthReason
		// Covered is a check whose evidence is fresh, valid and sufficient.
		Covered bool
		// Latest is the check's latest assessment in its profile's current version, current or not; nil when it has
		// none. Its verdict is what was recorded, not the check's current verdict.
		Latest *ent.EntityHealthAssessment
	}

	ListEntityHealthAssessmentsParams struct {
		ListParams ent.ListParams
		Scope      EntityHealthScopeParams
		// CheckID keeps the assessments of one check; nil keeps every check's.
		CheckID *uuid.UUID
	}

	// EntityHealthAssessmentDetail is a recorded assessment with its check and the queries its provider read sent.
	EntityHealthAssessmentDetail struct {
		Assessment *ent.EntityHealthAssessment
		// Evidence is the queries of the assessment's provider read; nil when it has none.
		Evidence *WatchReadEvidence
	}

	// EntityHealthProfileView is an entity's profile in one environment as a manager edits it, with what enabling
	// it needs.
	EntityHealthProfileView struct {
		Scope EntityHealthScopeParams
		// Profile is the profile with its current checks; nil when the entity has none in the environment.
		Profile     *ent.EntityHealthProfile
		Environment *ent.Environment
		// InvalidBindings are the current checks whose binding is known to be invalid now, by check, with why. Each
		// needs a preview and confirmation before the profile can be enabled.
		InvalidBindings map[uuid.UUID]schematypes.EntityHealthBindingInvalidation
		// OtherEnabledChecks counts the checks the organization's other profiles poll, against MaxEnabledChecks.
		OtherEnabledChecks int
		MaxEnabledChecks   int
	}

	PreviewEntityHealthBindingParams struct {
		Scope EntityHealthScopeParams
		// SegmentID is the segment of the environment the read is confined to; nil for the whole environment.
		SegmentID     *uuid.UUID
		IntegrationID uuid.UUID
		Read          schematypes.RequestErrorRatioRead
	}

	// EntityHealthBindingPreview is what a read selects in its installation's current datasource, for a manager to
	// confirm. A preview cannot establish that the selectors exclude series it did not see.
	EntityHealthBindingPreview struct {
		// Scope is the subject the manager confirms the read isolates.
		Scope         EntityHealthScopeParams
		SegmentID     *uuid.UUID
		IntegrationID uuid.UUID
		Read          schematypes.RequestErrorRatioRead
		// Verification names the datasource it checked, the request series matched and their recent volume. A read
		// that failed verification cannot be saved.
		Verification schematypes.WatchVerification
		// SeriesSample is up to five matched request series, each with only the labels the read's matchers name.
		SeriesSample []map[string]string
		// ZeroTraffic is a verified read whose matched series had no requests recently. It may be saved, but its
		// buckets lack traffic until requests arrive.
		ZeroTraffic bool
	}

	SaveEntityHealthProfileParams struct {
		Scope EntityHealthScopeParams
		// ExpectedVersion is the version the manager edited; zero creates the profile.
		ExpectedVersion int
		// Enabled chooses whether the profile polls. Enabling needs a watched environment and valid bindings.
		Enabled bool
		// Checks replace the profile's checks. A check left out is removed; its assessments remain.
		Checks []SaveEntityHealthCheckParams
	}

	SaveEntityHealthCheckParams struct {
		// ID keeps an existing check of the profile; nil adds one.
		ID             *uuid.UUID
		Name           string
		Responsibility string
		SegmentID      *uuid.UUID
		// Config is the check's read, as previewed with its datasource, and its rule. A request error ratio check
		// without a minimum request count gets the default.
		Config schematypes.EntityHealthCheckConfig
		// ScopeConfirmed is the manager's confirmation of the subject the previewed read isolates. A new or changed
		// binding, or an invalid one being enabled, needs it.
		ScopeConfirmed bool
	}
)

const (
	EntityHealthProfileUnconfigured EntityHealthProfileState = "unconfigured"
	EntityHealthProfileEnabled      EntityHealthProfileState = "enabled"
	EntityHealthProfileDisabled     EntityHealthProfileState = "disabled"
	EntityHealthProfileRetired      EntityHealthProfileState = "retired"
)

type (
	// WatchScopeParams is what a definition or a watch is about: at most one environment and at most one entity,
	// and at least one of them.
	WatchScopeParams struct {
		EnvironmentID *uuid.UUID
		EntityID      *uuid.UUID
	}

	CreateAutoWatchDefinitionParams struct {
		Title     string
		Reasoning string
		Scope     WatchScopeParams
		// Check is the check the definition's watches run. A definition leaves its datasource and read
		// eligibility unset.
		Check schematypes.WatchCheckConfig
	}

	UpdateAutoWatchDefinitionParams struct {
		Title     string
		Reasoning string
		Scope     WatchScopeParams
		// Check is the check the definition's watches run. A definition leaves its datasource and read
		// eligibility unset.
		Check schematypes.WatchCheckConfig
	}

	ListAutoWatchDefinitionsParams struct {
		// EntityID, when set, keeps the definitions whose scope names the entity.
		EntityID *uuid.UUID
		// EnvironmentID, when set, keeps the definitions whose scope names the environment.
		EnvironmentID *uuid.UUID
	}

	// AutoWatchMatch is an active definition whose scope a deployment matches. Eligibility is whether its watch
	// may read now; a watch that is not eligible reads nothing and records why.
	AutoWatchMatch struct {
		Definition  *ent.AutoWatchDefinition
		Eligibility WatchReadEligibility
		// Datasource is the datasource an eligible watch reads, to pass to ReadWatchBuckets.
		Datasource string
	}

	// WatchService keeps watches: each runs its own copy of a check over the scope it resolved, from its start
	// until its end or a stop, and records what the check shows. A deployment's watches have windows placed from
	// the deployment's phases. Watches are kept whether or not anything could be read.
	WatchService interface {
		// CreateWatches creates the deployment's watch of each enabled, verified definition it matches, once,
		// and extends a provisional evaluation end, with the watch's end, once the finish is known, including for
		// a watch whose definition's scope changed since. Every other window stays as created, and a watch that
		// has ended stays ended.
		CreateWatches(ctx context.Context, changePointID uuid.UUID) error
		// CreateWatch creates a standalone watch, with no definition or change, that runs its check over the scope
		// from its start to its end with notices off.
		CreateWatch(ctx context.Context, params CreateWatchParams) (*ent.Watch, error)
		// StopWatch ends a running watch now and records why. No check starts after it, and a check reading then
		// loses its claim and any retry hold, is charged its outstanding reservation and records nothing more; a
		// watch that has ended is left as it is.
		StopWatch(ctx context.Context, id uuid.UUID, reason string) (*ent.Watch, error)
		// RunWatchChecks records the watch's results that are due and not yet recorded, reassesses the watch from its
		// stored results, then schedules the next. Once the watch has ended, or when only a deadline is due, it
		// reassesses without a read. It reads under a claim issued to owner, and does nothing while another owner's
		// claim or retry hold covers the watch. Each read reserves its queries within the check's read limit first,
		// and is charged the queries it sent whether or not its results are recorded. A provider read that fails,
		// other than for a changed datasource, before the owner's final attempt records the phases read before it,
		// holds the watch for the job's retry and returns its error; the retry hold's cutoff records its buckets
		// still missing as failed. On the final attempt its results are recorded as failed.
		RunWatchChecks(ctx context.Context, watchID uuid.UUID, owner WatchCheckOwner) error
		// ListWatches lists the matching watches, latest evaluation start first.
		ListWatches(ctx context.Context, params ListWatchesParams) (*ent.ListResult[ent.Watch], error)
		// GetWatch gets a watch with its results, the evidence of their provider reads, its finding, its
		// deployment, its overlapping deployments and the alerts of its service that fired during its windows.
		GetWatch(ctx context.Context, id uuid.UUID) (*WatchDetail, error)
		// ListWatchOutcomes lists the matching watches, newest first, each with its environment, finding and outcome
		// verification.
		ListWatchOutcomes(ctx context.Context, params ListWatchOutcomesParams) ([]WatchOutcome, error)
	}

	// WatchCheckOwner is the execution a watch check's read claim is issued to: a River job, by its ID and attempt,
	// or a direct caller outside River, with no job ID, which runs as a single final attempt.
	WatchCheckOwner struct {
		JobID       *int64
		Attempt     int
		MaxAttempts int
	}

	// CreateWatchParams is a standalone watch: a finite lifetime, a scope and a check.
	CreateWatchParams struct {
		StartsAt time.Time
		// EndsAt is required, after now and after the first evaluation bucket from StartsAt is due.
		EndsAt time.Time
		Scope  WatchScopeParams
		Check  schematypes.WatchCheckConfig
	}

	ListWatchOutcomesParams struct {
		// ChangePointIDs, when set, keeps the watches of these deployments.
		ChangePointIDs []uuid.UUID
		// EnvironmentID, when set, keeps the watches whose scope names the environment.
		EnvironmentID *uuid.UUID
		// SituationID, when set, keeps the watches whose findings the situation observes.
		SituationID *uuid.UUID
		// Limit caps the watches listed; all when <= 0.
		Limit int
	}

	// WatchOutcome is a watch with its outcome verification, nil until there is one.
	WatchOutcome struct {
		Watch        *ent.Watch
		Verification *ent.OutcomeVerification
	}

	// OutcomeVerificationService records whether production recovered after a situation, apart from the actions
	// recorded during it. A watched deployment's verdict is taken from its watch's assessment once the regression
	// its observed finding confirmed has recovered or gone unverified. A change to a verdict publishes EventOnOutcomeVerificationChanged.
	OutcomeVerificationService interface {
		// ListSituationOutcomes lists the situation's verifications, those of the watches whose findings it observes
		// then a stated one, with where its recovery verdict comes from.
		ListSituationOutcomes(ctx context.Context, situationID uuid.UUID) (*SituationOutcomes, error)
		// SetSituationOutcome records the verdict a person states for a situation. A situation observing a watch's
		// finding is measured, not stated.
		SetSituationOutcome(ctx context.Context, situationID uuid.UUID, params SetSituationOutcomeParams) (*ent.OutcomeVerification, error)
	}

	SetSituationOutcomeParams struct {
		Verdict ov.RecoveryVerdict
		Summary string
	}

	SituationOutcomes struct {
		Verifications  []*ent.OutcomeVerification
		RecoverySource SituationRecoverySource
	}
)

// SituationRecoverySource is where a situation's recovery verdict comes from. A watched situation's is
// measured, or pending until its watch decides it; an unwatched one's is stated by a person, or unknown by
// default, which is recorded nowhere and announces nothing.
type SituationRecoverySource string

const (
	SituationRecoveryMeasured       SituationRecoverySource = "measured"
	SituationRecoveryWatchPending   SituationRecoverySource = "watch_pending"
	SituationRecoveryStated         SituationRecoverySource = "stated"
	SituationRecoveryDefaultUnknown SituationRecoverySource = "default_unknown"
)

type (
	// EventOnOutcomeVerificationChanged says that a verification was recorded or its verdict changed. EvaluatedAt is the verification's evidence watermark. It is published inside the writing
	// transaction.
	EventOnOutcomeVerificationChanged struct {
		OutcomeVerificationID uuid.UUID
		EvaluatedAt           time.Time
	}
)

func (EventOnOutcomeVerificationChanged) MessageName() string {
	return "outcome-verification.changed.v1"
}

// FinalAttempt is whether the owner has no retry after this attempt: a direct owner, or a job's last attempt.
func (o WatchCheckOwner) FinalAttempt() bool {
	return o.JobID == nil || o.Attempt >= o.MaxAttempts
}

type (
	ListWatchesParams struct {
		ent.ListParams
		// AutoWatchDefinitionID, when set, keeps the watches the definition created.
		AutoWatchDefinitionID *uuid.UUID
		// EntityID, when set, keeps the watches whose scope names the entity.
		EntityID *uuid.UUID
		// EnvironmentID, when set, keeps the watches whose scope names the environment.
		EnvironmentID *uuid.UUID
	}

	// WatchDetail is a watch, with its results and deployment details loaded, and what happened
	// around it.
	WatchDetail struct {
		Watch *ent.Watch
		// Overlapping are the watches of the same definition on the overlapping deployments.
		Overlapping []*ent.Watch
		// Alerts are the firings, during the watch's windows, of the alerts that observe its scope's entity, in its
		// scope's environment when it names one, each with its episode and definition. None when the scope names no
		// entity.
		Alerts []*ent.AlertInstance
		// Evidence is what each provider read of the watch's results sent, by provider read ID.
		Evidence map[uuid.UUID]WatchReadEvidence
	}

	// WatchReadEvidence is the queries one provider read of a watch's error ratio sent; a query is nil when it was
	// not sent.
	WatchReadEvidence struct {
		Requests *WatchReadQuery
		Errors   *WatchReadQuery
	}

	// WatchReadQuery is one query a watch sent, with the link that opens it in the provider, empty when there is
	// none.
	WatchReadQuery struct {
		Query      string
		ExploreURL string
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
	ListUsersParams struct {
		ent.ListParams
		TeamID uuid.UUID
	}

	UserService interface {
		Get(context.Context, predicate.User) (*ent.User, error)
		Set(context.Context, uuid.UUID, func(*ent.UserMutation)) (*ent.User, error)
		List(context.Context, ListUsersParams) (*ent.ListResult[ent.User], error)
		GetPreferences(context.Context, uuid.UUID) (*ent.UserPreferences, error)
		SetPreferences(context.Context, uuid.UUID, func(*ent.UserPreferencesMutation)) (*ent.UserPreferences, error)
	}
)

// InboxItemKind is what an inbox item asks of the member.
type InboxItemKind string

const (
	InboxItemKindIncidentRole     InboxItemKind = "incident_role"
	InboxItemKindReview           InboxItemKind = "review"
	InboxItemKindCatalogueMatch   InboxItemKind = "catalogue_match"
	InboxItemKindLearningConflict InboxItemKind = "learning_conflict"
)

type (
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
		// ReviewItem is a learning conflict, loaded with its flagging user and its learning's contradictions and
		// subject entities.
		ReviewItem *ent.ReviewItem
	}

	// InboxService lists what waits for the member in the context.
	InboxService interface {
		// ListItems lists at most limit items, in order: unresolved incidents where the member holds a role,
		// reviews waiting for the member, pending learning conflicts, and catalogue matches waiting for a
		// decision, each group newest first.
		ListItems(ctx context.Context, limit int) ([]*InboxItem, error)
	}
)

type (
	// HttpRequestAuthenticator authenticates requests to the app's HTTP endpoints.
	HttpRequestAuthenticator interface {
		// AuthenticateRequest returns the request's context as the identity its bearer token, or else its session
		// cookie, authenticates.
		AuthenticateRequest(http.ResponseWriter, *http.Request) (context.Context, error)
	}

	// AppAuthSessionCookie sets, reads and clears the app's auth session cookie.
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
		// CreateForToken authenticates a bearer token secret: it returns the verified token with its active user,
		// errs.ErrAuthSessionInvalid when the token is unknown or revoked or its user is deactivated or removed, and
		// errs.ErrAuthSessionExpired when it has expired.
		CreateForToken(context.Context, string) (*AuthenticatedToken, error)
		Refresh(context.Context, uuid.UUID, AuthSessionRefreshExchange) (*ent.UserAuthSession, error)
		LookupSession(context.Context, uuid.UUID) (*ent.UserAuthSession, error)
		DeleteSession(context.Context, uuid.UUID) error
	}
)

type (
	// TokenKind is how a bearer token was verified, which decides the endpoints that admit it and the record of
	// its use.
	TokenKind string

	// AuthenticatedToken is a verified bearer token.
	AuthenticatedToken struct {
		// ID identifies the credential within its kind.
		ID        uuid.UUID
		Kind      TokenKind
		User      *ent.User
		ExpiresAt time.Time
		// Audience is the resource the token is for.
		Audience string
		// Scopes are what the token grants, which the user's role does not extend.
		Scopes []string
	}
)

// TokenKindAgentAccess is a manual agent access token, which a user creates for a coding agent.
const TokenKindAgentAccess TokenKind = "agent_access"

type (
	CreateAgentAccessTokenParams struct {
		Name      string
		ExpiresAt time.Time
	}

	// CreatedAgentAccessToken is a new token with its secret, which is never available again.
	CreatedAgentAccessToken struct {
		Token  *ent.AgentAccessToken
		Secret string
	}

	// AgentAccessTokenService manages the context's user's agent access tokens.
	AgentAccessTokenService interface {
		CreateAgentAccessToken(context.Context, CreateAgentAccessTokenParams) (*CreatedAgentAccessToken, error)
		// ListAgentAccessTokens lists the user's tokens, newest first.
		ListAgentAccessTokens(context.Context) ([]*ent.AgentAccessToken, error)
		// RevokeAgentAccessToken revokes one of the user's tokens; revoking a revoked token changes nothing.
		RevokeAgentAccessToken(context.Context, uuid.UUID) (*ent.AgentAccessToken, error)
		// TouchAgentAccessToken marks the context's agent access token used. Any other identity is forbidden.
		TouchAgentAccessToken(context.Context) error
	}
)

type (
	SearchOperationalMemoryParams struct {
		Query string
		// Services are service entity IDs or names; their dependencies' learnings are included.
		Services      []string
		EnvironmentID *uuid.UUID
	}

	// SituationSummary is a situation's brief with its investigation's latest outputs.
	SituationSummary struct {
		Situation *ent.Situation
		Brief     *SituationBrief
		// Report is the investigation's latest completed report, if any.
		Report *ent.InvestigationReport
		// Findings are the investigation's current finding versions.
		Findings []*ent.InvestigationFindingVersion
		// Actions are the situation's actions and those of the situations merged into it, by occurrence, as
		// ListSituationActions lists them.
		Actions []*ent.SystemAnalysisEntry
		// Proposals are the merged proposals linked to the brief's deployments, each with its latest revision
		// and its changed files.
		Proposals []*ent.ChangeProposalRevision
		// Learnings are those whose evidence is the situation.
		Learnings []*ent.OperationalLearning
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
	// AiInput is an AI agent session's or AI workflow's input, validated before it is used.
	AiInput interface {
		Validate() error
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

	AiAgentCatalogue interface {
		GetConfigs() []AiAgentConfig
		ValidateSessionInput(string, []byte) (AiInput, error)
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
		Input            AiInput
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
		// CheckAgentTokenBudget returns errs.ErrAgentTokenBudgetUsed once the organization's budget is used, and
		// errs.ErrAgentClassTokenBudgetUsed once a non-reactive agent used its own share of it. Creating a session
		// and requesting or retrying a turn check it for the session's agent; callers check it first only to
		// refuse earlier.
		CheckAgentTokenBudget(ctx context.Context, agentName string) error
		ListAgentSessions(context.Context, ListAiAgentSessionsParams) (*ent.ListResult[ent.AgentSession], error)
		CreateAgentSession(context.Context, CreateAiAgentSessionParams) (*ent.AgentSession, error)
		// GetAgentSession returns the session; a deleted session is errs.ErrAgentSessionDeleted, and listing
		// leaves deleted sessions out.
		GetAgentSession(context.Context, uuid.UUID) (*ent.AgentSession, error)
		// DeleteAgentSession aborts the session's active turns and removes its transcript. A deleted session
		// takes no further turns, and its stale jobs are cancelled. Deleting it again does nothing.
		DeleteAgentSession(context.Context, uuid.UUID) error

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

	StartProviderReadParams struct {
		AgentTurnID uuid.UUID
		// AgentTurnAttemptID is the attempt making the read; it must hold the turn's claim.
		AgentTurnAttemptID uuid.UUID
		ToolName           string
		// SubjectEntityID is the entity the read is about, a service or an alert; nil when it is about no known
		// entity.
		SubjectEntityID *uuid.UUID
		// IntegrationID is the installation that runs the read.
		IntegrationID uuid.UUID
		// Input is the tool's input as the agent sent it.
		Input json.RawMessage
	}

	FinishProviderReadParams struct {
		ID uuid.UUID
		// Read describes the read that ran, when the provider got as far as building it.
		Read json.RawMessage
		// Error is why the read failed; empty when it succeeded.
		Error string
	}

	// ProviderReadService records the provider reads agents make and holds each turn to its budget.
	ProviderReadService interface {
		// StartProviderRead records a provider read as running for the attempt holding the turn's claim, unless the
		// turn's reads from all its attempts already use its budget, which is refused. It returns the read and how
		// many the turn has used, including this one.
		StartProviderRead(context.Context, StartProviderReadParams) (*ent.ProviderRead, int, error)
		// FinishProviderRead records the outcome of a started read while its attempt holds the turn's claim. A read
		// whose attempt ended stays as that ending left it, and errs.ErrAgentTurnAttemptEnded is returned.
		FinishProviderRead(context.Context, FinishProviderReadParams) error
		// CountTurnProviderReads counts the turn's provider reads from all its attempts, including any left
		// running.
		CountTurnProviderReads(ctx context.Context, turnID uuid.UUID) (int, error)
	}
)

type (
	ListAlertsParams struct {
		ent.ListParams
		// AttentionLevel lists definitions whose observation source is at that attention level. Empty lists
		// every level.
		AttentionLevel observationsource.AttentionLevel
	}

	GetAlertMetricsParams struct {
		AlertId uuid.UUID
		From    time.Time
		To      time.Time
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
		// Since is when the summarized window starts.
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

		// SummarizeAlertServiceMatches reports which of the alerts an installation delivered recently named a
		// service.
		SummarizeAlertServiceMatches(ctx context.Context, integrationID uuid.UUID) (*AlertServiceMatchSummary, error)

		RecordAlertInstance(context.Context, RecordAlertInstanceParams) (*ent.AlertDefinition, error)
		// SettleAlertWindow applies a resolution that may not open records, such as one from an environment
		// that is not watched, to its open window in the window's episode. Without an existing definition
		// and open window it records nothing.
		SettleAlertWindow(context.Context, SettleAlertWindowParams) error
		SetAlertIdentityGroupLabels(ctx context.Context, id uuid.UUID, labels []string) (*ent.AlertDefinition, error)
	}
)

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

// WatchReadEligibility is whether a watch may read its metrics now.
type WatchReadEligibility string

const (
	WatchReadEligible WatchReadEligibility = "eligible"
	// WatchReadNotVerified is a watch whose current definition has not passed verification.
	WatchReadNotVerified WatchReadEligibility = "not_verified"
	// WatchReadInstallationUnavailable is a watch whose installation cannot read watch metrics.
	WatchReadInstallationUnavailable WatchReadEligibility = "installation_unavailable"
	// WatchReadIntegrationRemoved is a watch whose installation was removed.
	WatchReadIntegrationRemoved WatchReadEligibility = "integration_removed"
	// WatchReadStaleDatasource is a watch verified against a datasource its installation no longer reads.
	WatchReadStaleDatasource WatchReadEligibility = "stale_datasource"
)

type (
	ListServiceChangesParams struct {
		// ServiceEntityID is a container/service entity.
		ServiceEntityID uuid.UUID
		Start, End      time.Time
		// EnvironmentScope, when set, ranks the deployments in its environment by their relation to it and lists
		// those in other environments apart. Nil lists every deployment, most recent first, with no relation.
		EnvironmentScope *EnvironmentScope
		// OnlyEnvironment, with an environment scope, skips the deployments in other environments: the result
		// has no OtherEnvironments and no limit about them.
		OnlyEnvironment bool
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
		// LinkageCoverage is how completely the deployment's merged changes were attributed; nil until they
		// were, or when it names no repository.
		LinkageCoverage *dcd.LinkageCoverage
		// MergedChanges are the merged proposals linked to the deployment, most recently merged first.
		MergedChanges []LinkedMergedChange
		// MergedChangesCut is set when the merged change limit cut MergedChanges.
		MergedChangesCut bool
		// AfterOpened is set, in a situation's brief, when the deployment started after the situation opened.
		AfterOpened bool
		// MergedChangesUnlinked says, in a situation's brief, why merged changes cannot be linked; empty when they
		// can.
		MergedChangesUnlinked SituationBriefUnlinkedReason
		// Service is the deployed service when the deployment is listed apart from its service, as a situation's
		// latest deployment is; nil otherwise.
		Service *ent.KnowledgeEntity
	}

	// LinkedMergedChange is a merged proposal linked to a deployment.
	LinkedMergedChange struct {
		Proposal *ent.ChangeProposal
		// RepositoryEvidenceID is the repository evidence of the proposal's current revision: what to cite.
		RepositoryEvidenceID uuid.UUID
		Link                 cl.MatchMethod
	}
)

type (
	// SituationBrief is what code states about a situation: its services, their changes and what Rezible
	// cannot see.
	SituationBrief struct {
		// Services are the situation's services, matching ones first, then by name, up to the brief's limit.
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
		// Start is the brief's lead-in before the situation opened, and End when it closed, or now.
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
		Deployments []ServiceDeployment
		// OtherEnvironments are the deployments in other environments, after the situation opened, then
		// before, each newest first.
		OtherEnvironments []ServiceDeployment
		// Limits describes, in plain words, each limit that cut the lookups.
		Limits []string
	}

	SituationBriefUnlinkedReason string

	SituationBriefUnseen struct {
		Kind SituationBriefUnseenKind
		// Text is written for people.
		Text string
	}

	SituationBriefUnseenKind string

	SituationBriefService interface {
		GetSituationBrief(ctx context.Context, situationID uuid.UUID) (*SituationBrief, error)
		// ListBriefServices returns the services the situation's brief lists, in its order, without their changes.
		ListBriefServices(ctx context.Context, situationID uuid.UUID) ([]*ent.KnowledgeEntity, error)
		// ListBriefSegments returns the segments the brief shows.
		ListBriefSegments(ctx context.Context, situationID uuid.UUID) ([]EnvironmentScopeSegment, error)
		// GetSituationSummary is the situation's brief with its investigation's outputs, its actions, its
		// deployments' merged proposals and its learnings.
		GetSituationSummary(ctx context.Context, situationID uuid.UUID) (*SituationSummary, error)
		// ResolveSituation returns the situation the ref names: its ID or reference, or a service whose newest
		// unclosed situation, or else newest situation, it is.
		ResolveSituation(ctx context.Context, ref string) (uuid.UUID, error)
		// LatestDeploymentBefore returns a deployment of the brief's services in the situation's environment
		// from the brief's lead-in before the situation opened until it opened, of any status, or nil. For a
		// service whose observations stated no segment, its candidate is its newest deployment in the
		// environment. For a service whose observations state at least one segment, its candidate is its newest
		// EnvironmentScopeSame deployment, or else its newest EnvironmentScopeMayOverlap one; deployments to
		// other segments are left out. Of the services' candidates, an EnvironmentScopeSame one comes before an
		// EnvironmentScopeMayOverlap one, then the newer, then the lower change point ID.
		LatestDeploymentBefore(ctx context.Context, situationID uuid.UUID) (*ServiceDeployment, error)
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
		// AgentTurnAttemptID is the attempt publishing; it must hold the turn's claim.
		AgentTurnAttemptID uuid.UUID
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
		// WatchFinding describes a watch finding.
		WatchFinding *schematypes.SituationWatchFindingFacts
		// EntityIDs are the runtime entities the observation names directly, besides those its events observed,
		// such as a watch finding's service.
		EntityIDs []uuid.UUID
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
)

// SituationObservationLinkKind is what an observation's detail page describes.
type SituationObservationLinkKind string

const (
	// SituationObservationLinkAlertDefinition links an alert episode to its definition's page.
	SituationObservationLinkAlertDefinition SituationObservationLinkKind = "alert_definition"
	// SituationObservationLinkService links a watch finding to its service's page, which shows its watches.
	SituationObservationLinkService SituationObservationLinkKind = "service"
)

type (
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
)

// SituationStage is derived from stored times: closed if closed, raised if raised, otherwise a candidate.
type SituationStage string

const (
	SituationStageCandidate SituationStage = "candidate"
	SituationStageRaised    SituationStage = "raised"
	SituationStageClosed    SituationStage = "closed"
)

type (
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
		// DeclaredIncidentID is the incident it is created for, when declaring that incident without a situation.
		DeclaredIncidentID *uuid.UUID
	}

	SituationObservationGroupParams struct {
		Title        string
		Body         *string
		Observations []SituationObservationRef
	}

	// ReportSituationParams are a person's report that something may be wrong.
	ReportSituationParams struct {
		Title       string
		Description string
		// EnvironmentID is where it happens, any active environment; nil picks the organization's only production
		// environment, and is invalid input when it has none or several.
		EnvironmentID *uuid.UUID
		// ServiceEntityID is the service it is about, if the reporter picked one.
		ServiceEntityID *uuid.UUID
		// Reference identifies the request that reported it, such as a chat message, so a retry reports it once.
		Reference *string
		// DeclaredIncidentID is the incident declared with this report, which the situation is created for.
		DeclaredIncidentID *uuid.UUID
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

	RecordSituationActionParams struct {
		// Reference identifies the request that recorded it, such as a chat message, so a retry records it once.
		Reference  *string
		Kind       sae.ActionKind
		Title      string
		Body       string
		OccurredAt time.Time
		// Remedial is set when the responder records it as a fix.
		Remedial bool
		// SubjectEntityIDs are the entities it affected.
		SubjectEntityIDs []uuid.UUID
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
		// ReportSituation records the current user's report and opens a situation observing it, raised by them with
		// its investigation started. A retry with the same reference returns the situation of the first report.
		ReportSituation(context.Context, ReportSituationParams) (*ent.Situation, error)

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
		// ObservesEntities matches the observations whose scope holds one of the entities.
		ObservesEntities(entityIDs ...uuid.UUID) predicate.SituationObservation

		// CaptureDeploymentAction records the deployment as an observed action of the earliest open situation it
		// touches: its changed service is in the situation's scope, in its environment, in a segment the same as
		// or possibly overlapping the service's observed ones, and it started after the situation opened. The
		// deployment has one entry, keyed by it. A rollback, a deployment reverting another, is a revert. The
		// watched deployment of a situation's finding is never one of its actions.
		CaptureDeploymentAction(ctx context.Context, changePointID uuid.UUID) error
		// RecordSituationAction records an action a responder took, as the current user, in the situation's
		// analysis. A retry with the same reference returns the entry recorded first.
		RecordSituationAction(ctx context.Context, situationID uuid.UUID, params RecordSituationActionParams) (*ent.SystemAnalysisEntry, error)
		// MarkSituationActionRemedial records, in place, that a responder states the situation's action was a
		// fix. A revert stays a revert.
		MarkSituationActionRemedial(ctx context.Context, situationID, entryID uuid.UUID) (*ent.SystemAnalysisEntry, error)
		// ListSituationActions lists the action entries of the situation's analysis and of the situations merged
		// into it, by occurrence.
		ListSituationActions(ctx context.Context, situationID uuid.UUID) ([]*ent.SystemAnalysisEntry, error)

		// SyncIncidentLinks applies an incident write's situation link changes inside its transaction.
		SyncIncidentLinks(ctx context.Context, incidentID uuid.UUID, changes IncidentSituationLinkChanges) error
		// CloseDeclaredSituation closes, as a person's close, the open situation created for the incident when the
		// report its declaration wrote is still its only observation.
		CloseDeclaredSituation(ctx context.Context, incidentID uuid.UUID) error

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
	// OperationalLearningSubjectRef names a knowledge entity or relationship a learning is about: exactly one is
	// set.
	OperationalLearningSubjectRef struct {
		EntityID       *uuid.UUID
		RelationshipID *uuid.UUID
	}

	// OperationalLearningEvidenceRef is one observation supporting a learning: exactly one reference is set.
	// ObservationKey identifies the underlying observation, computed by the writer from what was observed, so the
	// same observation reached through another record has the same key.
	OperationalLearningEvidenceRef struct {
		ObservationKey      string
		ProviderReadID      *uuid.UUID
		KnowledgeEvidenceID *uuid.UUID
		SituationID         *uuid.UUID
		IncidentID          *uuid.UUID
		ChangePointID       *uuid.UUID
		WatchID             *uuid.UUID
		NormalizedEventID   *uuid.UUID
		// CitedProviderReadIDs and CitedChangePointIDs are the reads and changes cited for the observation,
		// beside the one record it references.
		CitedProviderReadIDs []uuid.UUID
		CitedChangePointIDs  []uuid.UUID
	}

	// OperationalLearningContent is what a learning says and where it applies, which never changes once written.
	OperationalLearningContent struct {
		Kind ol.Kind
		Body string
		// EnvironmentID limits the learning to one environment; nil applies it in every environment.
		EnvironmentID           *uuid.UUID
		ApplicabilityConditions string
		PlaybookID              *uuid.UUID
		Subjects                []OperationalLearningSubjectRef
	}

	// CreateOperationalLearningParams create a learning. A human learning is written by the context's user, who
	// confirms it; an observed or inferred one needs evidence.
	CreateOperationalLearningParams struct {
		OperationalLearningContent
		Origin   ol.Origin
		Evidence []OperationalLearningEvidenceRef
	}

	// SupersedeOperationalLearningParams replace an active learning with new content written and confirmed by
	// the context's user.
	SupersedeOperationalLearningParams struct {
		ID      uuid.UUID
		Content OperationalLearningContent
	}

	RetireOperationalLearningParams struct {
		ID     uuid.UUID
		Reason string
	}

	// AcceptProposedOperationalLearningParams accept the replacement a learning's conflict proposes, as the
	// person saw it: ExpectedBody is the proposed text they were shown.
	AcceptProposedOperationalLearningParams struct {
		ID           uuid.UUID
		ExpectedBody string
	}

	// FlagOperationalLearningParams flag an active learning a finding cited as wrong or stale, as the context's
	// user, optionally with the text it should say instead.
	FlagOperationalLearningParams struct {
		ID           uuid.UUID
		Rationale    string
		ProposedBody string
	}

	ListOperationalLearningsParams struct {
		ent.ListParams
		// EntityID lists the learnings about the entity; RelationshipID those about the relationship.
		EntityID       *uuid.UUID
		RelationshipID *uuid.UUID
		// SituationID lists the learnings whose evidence is the situation or the watch of one of its outcomes.
		SituationID *uuid.UUID
		// Statuses lists only learnings in one of them; empty lists every status.
		Statuses []ol.Status
	}

	// RecallOperationalMemoryParams name the scope to recall learnings for. A learning matches when it is about
	// one of the entities (or, with IncludeDependencies, an entity one of them depends on) or relationships.
	// Query searches the learnings' text: alone it is the
	// scope, otherwise it narrows the scope's matches.
	RecallOperationalMemoryParams struct {
		EntityIDs           []uuid.UUID
		IncludeDependencies bool
		RelationshipIDs     []uuid.UUID
		// EnvironmentID keeps the learnings that apply in the environment: its own and those of every
		// environment.
		EnvironmentID *uuid.UUID
		Query         string
		Kinds         []ol.Kind
		// IncludeInactive also recalls superseded and retired learnings.
		IncludeInactive bool
		// Limit is how many learnings to return; zero uses the default.
		Limit int
	}

	// OperationalLearningMatch is how a recalled learning matched the scope.
	OperationalLearningMatch struct {
		// Dependency is set when the learning matched only through an entity a scope entity depends on.
		Dependency bool
		// TextOnly is set when only the query matched it.
		TextOnly        bool
		EntityIDs       []uuid.UUID
		RelationshipIDs []uuid.UUID
	}

	// RecalledOperationalLearning is a recalled learning with its subjects, evidence and playbook,
	// how it matched, and the tracked hazards among its subjects.
	RecalledOperationalLearning struct {
		Learning *ent.OperationalLearning
		Match    OperationalLearningMatch
		Hazards  []*ent.SystemHazard
	}

	// OperationalMemoryRecall is the recalled learnings, best first. Cut is set when more matched than the
	// limit.
	OperationalMemoryRecall struct {
		Learnings []RecalledOperationalLearning
		Cut       bool
	}

	// OperationalLearningService writes and recalls operational learnings. A learning's body and scope never
	// change; confirm, supersede and retire apply only to an active learning.
	OperationalLearningService interface {
		CreateOperationalLearning(context.Context, CreateOperationalLearningParams) (*ent.OperationalLearning, error)
		// SearchOperationalMemory recalls active learnings by text, and about services and their dependencies, for
		// coding agents.
		SearchOperationalMemory(context.Context, SearchOperationalMemoryParams) (*OperationalMemoryRecall, error)
		GetOperationalLearning(context.Context, uuid.UUID) (*ent.OperationalLearning, error)
		ListOperationalLearnings(context.Context, ListOperationalLearningsParams) (*ent.ListResult[ent.OperationalLearning], error)
		// ConfirmOperationalLearning records the context's user as confirming the learning still holds, which
		// ends a dispute.
		ConfirmOperationalLearning(context.Context, uuid.UUID) (*ent.OperationalLearning, error)
		// SupersedeOperationalLearning returns the new learning.
		SupersedeOperationalLearning(context.Context, SupersedeOperationalLearningParams) (*ent.OperationalLearning, error)
		RetireOperationalLearning(context.Context, RetireOperationalLearningParams) (*ent.OperationalLearning, error)
		// AcceptProposedOperationalLearning supersedes the learning with the replacement its conflict proposes,
		// written and confirmed by the context's user, and returns the new learning. It refuses with ErrConflict
		// when the proposal is no longer the text the person was shown.
		AcceptProposedOperationalLearning(context.Context, AcceptProposedOperationalLearningParams) (*ent.OperationalLearning, error)
		// FlagOperationalLearning disputes the learning and opens its pending review, or adds the flag to one
		// that has none. A learning already flagged keeps its first flag.
		FlagOperationalLearning(context.Context, FlagOperationalLearningParams) (*ent.OperationalLearning, error)
		// ReviewContradictedLearning opens a pending review of a learning just contradicted, in the caller's
		// transaction, or leaves the one already pending.
		ReviewContradictedLearning(context.Context, uuid.UUID) error

		RecallOperationalMemory(context.Context, RecallOperationalMemoryParams) (*OperationalMemoryRecall, error)
	}
)

type (
	// LearningExtractionSource is the record whose outcome evidence an extraction reads.
	LearningExtractionSource struct {
		Kind ler.SourceKind
		ID   uuid.UUID
	}

	// LearningExtractionService extracts operational learnings from outcome evidence as it arrives: a finished
	// or changed outcome verification, or a closed situation with something to learn from. Each source's evidence
	// at a watermark gets one run, whose extractor decides to create, reinforce or contradict learnings; Go
	// validates every decision and applies them together.
	LearningExtractionService interface {
		// RequestLearningExtraction starts a run for the source's current evidence, unless one already covers it
		// or the source has nothing to learn from.
		RequestLearningExtraction(ctx context.Context, source LearningExtractionSource) error
		// GetLearningExtractionContext loads the run's evidence and the existing learnings about its scope.
		GetLearningExtractionContext(ctx context.Context, runID uuid.UUID) (*LearningExtractionContext, error)
		// RecordLearningExtractionDecisions validates the decisions of the run's current turn and applies them
		// together, completing the run. An invalid decision rejects them all.
		RecordLearningExtractionDecisions(ctx context.Context, params RecordLearningExtractionDecisionsParams) ([]schematypes.LearningExtractionDecision, error)
	}

	// LearningExtractionContext is what a run's extractor decides from.
	LearningExtractionContext struct {
		Run *ent.LearningExtractionRun
		// Current is set when the evidence loaded is the version the run was created for.
		Current         bool
		EnvironmentID   uuid.UUID
		Situations      []LearningExtractionSituation
		Verifications   []*ent.OutcomeVerification
		Actions         []*ent.SystemAnalysisEntry
		Changes         []LearningExtractionChange
		WatchedServices []*ent.KnowledgeEntity
		// Learnings are the existing learnings about the run's scope; CountedLearningIDs are those that already
		// hold one of the run's observations.
		Learnings          []RecalledOperationalLearning
		CountedLearningIDs []uuid.UUID
	}

	LearningExtractionSituation struct {
		Situation *ent.Situation
		Entities  []*ent.KnowledgeEntity
		// ReportSummary is the summary of its investigation's latest report.
		ReportSummary string
		// ExpectedMutes counts the situations muted as expected on its pattern, itself included; zero when it
		// was not muted as expected.
		ExpectedMutes int
		// ClosureNote is the note a person wrote closing it, if any.
		ClosureNote *LearningClosureNote
		// ActionCount is how many actions are recorded on it, its own and those linked from situations merged
		// into it.
		ActionCount int
	}

	// LearningClosureNote is what a person wrote when closing a situation.
	LearningClosureNote struct {
		Author string
		Note   string
		At     time.Time
	}

	// LearningExtractionChange is a change in a run's evidence, with the entities it involved.
	LearningExtractionChange struct {
		ChangePoint *ent.ChangePoint
		EntityIDs   []uuid.UUID
	}

	RecordLearningExtractionDecisionsParams struct {
		RunID  uuid.UUID
		TurnID uuid.UUID
		// AttemptID is the turn attempt recording the decisions; it must hold the turn's claim.
		AttemptID uuid.UUID
		Decisions []LearningExtractionDecisionParams
	}

	// LearningExtractionDecisionParams is one decision as the extractor stated it.
	LearningExtractionDecisionParams struct {
		Action                  schematypes.LearningExtractionAction
		TargetLearningID        *uuid.UUID
		Kind                    ol.Kind
		Origin                  ol.Origin
		Body                    string
		ApplicabilityConditions string
		Subjects                []OperationalLearningSubjectRef
		EvidenceIDs             []uuid.UUID
		Rationale               string
		ProposedBody            string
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
		// ResolvedAt is the provider's resolution time, nil while the incident is unresolved.
		ResolvedAt *time.Time
		// ObservedAt is the provider's time for the observation, which orders observations of the incident.
		ObservedAt time.Time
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
		// UnlinkSituation unlinks the situation. An incident managed in Rezible, without a provider reference,
		// keeps at least one situation, so unlinking its last one is a conflict.
		UnlinkSituation(ctx context.Context, incidentID uuid.UUID, situationID uuid.UUID) error
		ArchiveIncident(context.Context, uuid.UUID) error
		SetChatChannel(ctx context.Context, id uuid.UUID, channelID string) error
		SetChatDetailsMessage(ctx context.Context, id uuid.UUID, messageID string) error
		// IsObservationFresh reports whether the observation would change its incident. It serializes the
		// incident's observations until the caller's transaction ends.
		IsObservationFresh(context.Context, RecordObservedIncidentParams) (bool, error)
		// RecordObservedIncident creates or updates the incident observed through a provider, and returns its ID.
		// An observation that is not fresh changes nothing.
		RecordObservedIncident(context.Context, RecordObservedIncidentParams) (uuid.UUID, error)

		// ListIncidentActions lists the actions of the incident's analysis and of its linked situations' analyses,
		// with those of the situations merged into them, by occurrence.
		ListIncidentActions(ctx context.Context, incidentID uuid.UUID) ([]*ent.SystemAnalysisEntry, error)
		// ListIncidentChanges lists the incident's change links, oldest first, with their runtime change's
		// environment and deployment details or their proposal.
		ListIncidentChanges(ctx context.Context, incidentID uuid.UUID) ([]*ent.IncidentChange, error)
		// SetIncidentChange links the change to the incident in the role, or changes the role and note of its
		// link.
		SetIncidentChange(ctx context.Context, incidentID uuid.UUID, params SetIncidentChangeParams) (*ent.IncidentChange, error)
		// RemoveIncidentChange removes the link.
		RemoveIncidentChange(ctx context.Context, incidentID, linkID uuid.UUID) error
	}

	// SetIncidentChangeParams name exactly one change: a runtime change or a proposal.
	SetIncidentChangeParams struct {
		ChangePointID    *uuid.UUID
		ChangeProposalID *uuid.UUID
		Role             incidentchange.Role
		Note             string
	}

	DeclareIncidentParams struct {
		Title          string
		Summary        string
		SeverityID     *uuid.UUID
		TypeID         *uuid.UUID
		FieldOptionIDs []uuid.UUID
		TagIDs         []uuid.UUID
		// SituationIDs are linked. Without any, a situation is created for the incident from a report of it in
		// EnvironmentID, about ServiceEntityID, as ReportSituation reports one.
		SituationIDs    []uuid.UUID
		EnvironmentID   *uuid.UUID
		ServiceEntityID *uuid.UUID
		DeclaredByID    uuid.UUID
	}

	// RecordIncidentActionParams describe an action a responder took, recorded on the incident itself.
	RecordIncidentActionParams = RecordSituationActionParams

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
		// RecordIncidentAction records an action a responder took, as the current user, in the incident's
		// analysis. A retry with the same reference returns the entry recorded first.
		RecordIncidentAction(ctx context.Context, incidentID uuid.UUID, params RecordIncidentActionParams) (*ent.SystemAnalysisEntry, error)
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
)

// DiscussionThreadTargetKind is the kind of thing a discussion thread is about, within its owner.
type DiscussionThreadTargetKind string

const (
	DiscussionThreadTargetFinding               DiscussionThreadTargetKind = "finding"
	DiscussionThreadTargetEntry                 DiscussionThreadTargetKind = "entry"
	DiscussionThreadTargetKnowledgeEntity       DiscussionThreadTargetKind = "knowledge_entity"
	DiscussionThreadTargetKnowledgeRelationship DiscussionThreadTargetKind = "knowledge_relationship"
	DiscussionThreadTargetNormalizedEvent       DiscussionThreadTargetKind = "normalized_event"
)

type (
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

	// RetrospectiveDraftService composes each retrospective's draft from its incident's brief when it is read.
	RetrospectiveDraftService interface {
		// GetRetrospectiveDraft composes the retrospective's draft from its incident's brief as it stands, open or
		// closed, with the takeaways people confirmed. It never writes the retrospective's document and calls no
		// model.
		GetRetrospectiveDraft(ctx context.Context, retrospectiveID uuid.UUID) (*RetrospectiveDraft, error)
		// ConfirmRetrospectiveTakeaway confirms, as the context's user, the learning a takeaway of the open
		// retrospective's draft states, pinned to the takeaway's text, and returns the learning.
		ConfirmRetrospectiveTakeaway(ctx context.Context, retrospectiveID uuid.UUID, params ConfirmRetrospectiveTakeawayParams) (*ent.OperationalLearning, error)
	}

	// RetrospectiveDraft is a retrospective's draft as composed when read: its blocks from the incident's brief,
	// when they were composed, and the learnings its takeaways state that a person confirmed.
	RetrospectiveDraft struct {
		Retrospective      *ent.Retrospective
		Blocks             []RetrospectiveDraftBlock
		BuiltAt            time.Time
		ConfirmedTakeaways []*ent.OperationalLearning
	}

	// ConfirmRetrospectiveTakeawayParams name a takeaway of a retrospective's draft: the learning it states and its
	// text as the person saw it.
	ConfirmRetrospectiveTakeawayParams struct {
		LearningID uuid.UUID
		Body       string
	}
)

// RetrospectiveDraftBlockKind is what a retrospective draft block summarizes.
type RetrospectiveDraftBlockKind string

const (
	// RetrospectiveDraftTimeline lists the incident's milestones.
	RetrospectiveDraftTimeline RetrospectiveDraftBlockKind = "timeline"
	// RetrospectiveDraftSituation states a linked situation's investigation findings.
	RetrospectiveDraftSituation RetrospectiveDraftBlockKind = "situation"
	// RetrospectiveDraftChanges lists the changes linked to the incident and the diffs of shipped pull requests.
	RetrospectiveDraftChanges RetrospectiveDraftBlockKind = "changes"
	// RetrospectiveDraftActions lists the actions responders took.
	RetrospectiveDraftActions RetrospectiveDraftBlockKind = "actions"
	// RetrospectiveDraftOutcomes lists measured or stated recovery.
	RetrospectiveDraftOutcomes RetrospectiveDraftBlockKind = "outcomes"
	// RetrospectiveDraftTakeaway is one learning extracted from the incident's evidence, for a person to confirm.
	RetrospectiveDraftTakeaway RetrospectiveDraftBlockKind = "takeaway"
)

// RetrospectiveDraftCitationKind is the kind of record a draft block cites.
type RetrospectiveDraftCitationKind string

const (
	RetrospectiveDraftCitesMilestone           RetrospectiveDraftCitationKind = "incident_milestone"
	RetrospectiveDraftCitesSituation           RetrospectiveDraftCitationKind = "situation"
	RetrospectiveDraftCitesFindingVersion      RetrospectiveDraftCitationKind = "investigation_finding_version"
	RetrospectiveDraftCitesChangePoint         RetrospectiveDraftCitationKind = "change_point"
	RetrospectiveDraftCitesChangeProposal      RetrospectiveDraftCitationKind = "change_proposal"
	RetrospectiveDraftCitesProposalRevision    RetrospectiveDraftCitationKind = "change_proposal_revision"
	RetrospectiveDraftCitesAnalysisEntry       RetrospectiveDraftCitationKind = "analysis_entry"
	RetrospectiveDraftCitesOutcomeVerification RetrospectiveDraftCitationKind = "outcome_verification"
	RetrospectiveDraftCitesOperationalLearning RetrospectiveDraftCitationKind = "operational_learning"
)

// RetrospectiveDraftBlock is one block of a retrospective draft: a title and lines a person can insert into the
// report section it suggests, and the records it was written from.
type RetrospectiveDraftBlock struct {
	Kind RetrospectiveDraftBlockKind `json:"kind"`
	// Section is the field of the report section the block suggests.
	Section   string                       `json:"section"`
	Title     string                       `json:"title"`
	Lines     []string                     `json:"lines"`
	Citations []RetrospectiveDraftCitation `json:"citations"`
	// LearningID is the learning a takeaway states, whose body is its only line.
	LearningID *uuid.UUID `json:"learning_id,omitempty"`
}

// RetrospectiveDraftCitation is a record a draft block was written from.
type RetrospectiveDraftCitation struct {
	Kind RetrospectiveDraftCitationKind `json:"kind"`
	ID   uuid.UUID                      `json:"id"`
}

type (
	ListTasksParams struct {
		ent.ListParams
		IncidentID    uuid.UUID
		OwnerID       uuid.UUID
		SourceEntryID uuid.UUID
		State         task.State
	}

	// SetTaskParams leave a nil value unchanged. Creating a task needs a title and a kind; it is created by the
	// context's user, with an external ticket when TicketURL is set.
	SetTaskParams struct {
		Title         *string
		Description   *string
		Kind          *task.Kind
		State         *task.State
		IncidentID    *uuid.UUID
		OwnerID       *uuid.UUID
		DueAt         *time.Time
		SourceEntryID *uuid.UUID
		TicketURL     *string
	}

	TaskService interface {
		ListTasks(context.Context, ListTasksParams) (*ent.ListResult[ent.Task], error)
		GetTask(context.Context, uuid.UUID) (*ent.Task, error)
		SetTask(context.Context, uuid.UUID, SetTaskParams) (*ent.Task, error)
		ArchiveTask(context.Context, uuid.UUID) error
	}
)

type (
	ListOncallRostersParams struct {
		ent.ListParams
		TeamID uuid.UUID
		UserID uuid.UUID
	}

	ListOncallSchedulesParams struct {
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
