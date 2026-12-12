package db

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	cprop "github.com/rezible/rezible/ent/changeproposal"
	cprev "github.com/rezible/rezible/ent/changeproposalrevision"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
)

// proposalAttributionLookback is how long before a proposal is merged a deployment of its repository is
// attributed again, for a deployment recorded before the proposal finished reconciling.
const proposalAttributionLookback = 15 * time.Minute

type ChangeProposalService struct {
	db    rez.Database
	clock rez.Clock
	jobs  rez.JobService
}

var _ rez.ChangeProposalService = (*ChangeProposalService)(nil)

func NewChangeProposalService(db rez.Database, clock rez.Clock, js rez.JobService) *ChangeProposalService {
	return &ChangeProposalService{db: db, clock: clock, jobs: js}
}

func (s *ChangeProposalService) RecordProposal(ctx context.Context, event *ent.NormalizedEvent) error {
	decoded, decodeErr := projections.DecodeCodeChangeEvent(event)
	if decodeErr != nil {
		return fmt.Errorf("decode code change: %w", decodeErr)
	}
	state := decoded.Attributes.Proposal
	if state == nil {
		return fmt.Errorf("%w: the code change states no proposal", errs.ErrInvalidInput)
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		queryEvidence := tx.KnowledgeEvidence.Query().
			Where(ke.EventID(event.ID), ke.Assertion(projections.AssertionChangeRepository)).
			WithSubjectAlias().
			Order(ke.ByID())
		evidence, evidenceErr := queryEvidence.All(ctx)
		if evidenceErr != nil {
			return fmt.Errorf("query proposal repository evidence: %w", evidenceErr)
		}
		var repositoryEvidence *ent.KnowledgeEvidence
		for _, item := range evidence {
			if item.Edges.SubjectAlias.EntityID != nil {
				repositoryEvidence = item
				break
			}
		}
		if repositoryEvidence == nil {
			return fmt.Errorf("%w: the code change has no repository evidence", errs.ErrInvalidInput)
		}
		repositoryID := repositoryEvidence.Edges.SubjectAlias.EntityID

		proposal, lockErr := s.lockProposal(ctx, event)
		if lockErr != nil {
			return lockErr
		}
		mergedBefore := proposal != nil && proposal.State == cprop.StateMerged
		if proposal == nil {
			// The first event creates the proposal; a concurrent first event of the same proposal only updates it.
			createProposal := tx.ChangeProposal.Create().
				SetKind(cprop.Kind(state.Kind)).
				SetProvider(event.Provider).
				SetProviderNamespace(event.ProviderNamespace).
				SetProviderResourceRef(event.ProviderResourceRef)
			s.setState(createProposal.Mutation(), event, state, *repositoryID)
			createProposal.OnConflict(sql.ConflictColumns(
				cprop.FieldTenantID,
				cprop.FieldKind,
				cprop.FieldProvider,
				cprop.FieldProviderNamespace,
				cprop.FieldProviderResourceRef,
			)).Ignore()
			if createErr := createProposal.Exec(ctx); createErr != nil {
				return fmt.Errorf("create change proposal: %w", createErr)
			}
			created, reloadErr := s.lockProposal(ctx, event)
			if reloadErr != nil {
				return reloadErr
			}
			proposal = created
		}
		mergedNow := proposal.State == cprop.StateMerged
		if proposal.LatestEventID != event.ID && s.eventAfter(event, proposal) {
			updateProposal := tx.ChangeProposal.UpdateOneID(proposal.ID)
			s.setState(updateProposal.Mutation(), event, state, *repositoryID)
			if updateErr := updateProposal.Exec(ctx); updateErr != nil {
				return fmt.Errorf("update change proposal: %w", updateErr)
			}
			mergedNow = state.State == projections.ProposalStateMerged
		}

		if revisionErr := s.recordRevision(ctx, proposal.ID, event, state, repositoryEvidence.ID); revisionErr != nil {
			return revisionErr
		}
		if mergedNow && !mergedBefore {
			return s.scheduleRecentAttribution(ctx, *repositoryID)
		}
		return nil
	})
}

// lockProposal loads the event's proposal FOR UPDATE, or nil when there is none. Two events of one proposal
// projected concurrently would each compare against the stored state and could leave the earlier one stored, or
// each record the same revision; locking the row serializes them. It is taken after the identity locks evidence
// ingestion took earlier in the transaction.
func (s *ChangeProposalService) lockProposal(ctx context.Context, event *ent.NormalizedEvent) (*ent.ChangeProposal, error) {
	queryProposal := s.db.Client(ctx).ChangeProposal.Query().
		Where(
			cprop.Provider(event.Provider),
			cprop.ProviderNamespace(event.ProviderNamespace),
			cprop.ProviderResourceRef(event.ProviderResourceRef),
		).
		ForUpdate()
	proposal, queryErr := queryProposal.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("load change proposal: %w", queryErr)
	}
	return proposal, nil
}

// eventAfter reports whether the event sorts after the proposal's latest: by occurred_at, then by event ID.
// Event IDs are UUIDv7, so a greater ID was recorded later.
func (s *ChangeProposalService) eventAfter(event *ent.NormalizedEvent, proposal *ent.ChangeProposal) bool {
	if !event.OccurredAt.Equal(proposal.OccurredAt) {
		return event.OccurredAt.After(proposal.OccurredAt)
	}
	return bytes.Compare(event.ID[:], proposal.LatestEventID[:]) > 0
}

// setState sets the proposal's state to the event's.
func (s *ChangeProposalService) setState(m *ent.ChangeProposalMutation, event *ent.NormalizedEvent, state *projections.CodeChangeProposal, repositoryID uuid.UUID) {
	m.SetLatestEventID(event.ID)
	m.SetOccurredAt(event.OccurredAt)
	m.SetState(cprop.State(state.State))
	m.SetIsDraft(state.IsDraft)
	m.SetNumber(state.Number)
	m.SetTitle(state.Title)
	m.SetAuthor(state.Author)
	m.SetRepoEntityID(repositoryID)
	m.SetBaseRef(state.BaseRef)
	m.SetBaseSha(state.BaseSha)
	m.SetHeadRef(state.HeadRef)
	m.SetHeadSha(state.HeadSha)
	m.SetIntoDefaultBranch(state.IntoDefaultBranch)
	if state.State == projections.ProposalStateMerged {
		m.SetMergeCommitSha(state.MergeCommitSha)
		m.SetMergedAt(*state.MergedAt)
	} else {
		m.ClearMergeCommitSha()
		m.ClearMergedAt()
	}
	if state.URL != "" {
		m.SetExternalURL(state.URL)
	} else {
		m.ClearExternalURL()
	}
}

// recordRevision records the event's pair of base and head revisions, with the event's repository evidence, unless
// the proposal already has a revision of the pair: a revision never changes once recorded.
func (s *ChangeProposalService) recordRevision(ctx context.Context, proposalID uuid.UUID, event *ent.NormalizedEvent, state *projections.CodeChangeProposal, repositoryEvidenceID uuid.UUID) error {
	client := s.db.Client(ctx)
	queryRevision := client.ChangeProposalRevision.Query().
		Where(
			cprev.ChangeProposalID(proposalID),
			cprev.BaseSha(state.BaseSha),
			cprev.HeadSha(state.HeadSha),
		)
	exists, existsErr := queryRevision.Exist(ctx)
	if existsErr != nil {
		return fmt.Errorf("query proposal revision: %w", existsErr)
	}
	if exists {
		return nil
	}
	createRevision := client.ChangeProposalRevision.Create().
		SetChangeProposalID(proposalID).
		SetBaseSha(state.BaseSha).
		SetHeadSha(state.HeadSha).
		SetChangedFilesSummary(state.ChangedFiles).
		SetRecordedAt(event.OccurredAt).
		SetRepositoryEvidenceID(repositoryEvidenceID)
	if createErr := createRevision.Exec(ctx); createErr != nil {
		return fmt.Errorf("create proposal revision: %w", createErr)
	}
	return nil
}

func (s *ChangeProposalService) CurrentRevision(proposal *ent.ChangeProposal) *ent.ChangeProposalRevision {
	for _, revision := range proposal.Edges.Revisions {
		if revision.BaseSha == proposal.BaseSha && revision.HeadSha == proposal.HeadSha {
			return revision
		}
	}
	return nil
}

// scheduleRecentAttribution attributes again the repository's deployments recorded in the
// proposalAttributionLookback before now, which a fast deployment can record before its proposals finish
// reconciling.
func (s *ChangeProposalService) scheduleRecentAttribution(ctx context.Context, repositoryID uuid.UUID) error {
	queryDeployments := s.db.Client(ctx).ChangePoint.Query().
		Where(
			cp.Kind(projections.KindDeployment),
			cp.CreatedAtGTE(s.clock.Now().Add(-proposalAttributionLookback)),
			cp.HasDeploymentDetailsWith(dcd.RepoEntityID(repositoryID)),
		)
	pointIDs, queryErr := queryDeployments.IDs(ctx)
	if queryErr != nil {
		return fmt.Errorf("query recent deployments: %w", queryErr)
	}
	if len(pointIDs) == 0 {
		return nil
	}
	params := make([]river.InsertManyParams, len(pointIDs))
	for index, pointID := range pointIDs {
		params[index] = river.InsertManyParams{Args: jobs.AttributeDeploymentChanges{ChangePointID: pointID}}
	}
	if _, insertErr := s.jobs.InsertMany(ctx, params); insertErr != nil {
		return fmt.Errorf("schedule deployment attribution: %w", insertErr)
	}
	return nil
}

func (s *ChangeProposalService) CountMergedProposals(ctx context.Context, params rez.CountMergedProposalsParams) (int, bool, error) {
	if params.Limit < 1 || params.Limit > 100 {
		return 0, false, fmt.Errorf("%w: limit must be 1 to 100", errs.ErrInvalidInput)
	}
	client := s.db.Client(ctx)
	repositoryID, canonicalErr := ent.CanonicalKnowledgeEntityID(ctx, client, params.RepositoryEntityID)
	if canonicalErr != nil {
		return 0, false, fmt.Errorf("resolve repository redirect: %w", canonicalErr)
	}
	queryMerged := client.ChangeProposal.Query().
		Where(
			cprop.RepoEntityID(repositoryID),
			cprop.StateEQ(cprop.StateMerged),
			cprop.MergedAtGTE(params.From),
			cprop.MergedAtLTE(params.To),
		).
		Limit(params.Limit + 1)
	mergedIDs, queryErr := queryMerged.IDs(ctx)
	if queryErr != nil {
		return 0, false, fmt.Errorf("query merged proposals: %w", queryErr)
	}
	if len(mergedIDs) > params.Limit {
		return params.Limit, true, nil
	}
	return len(mergedIDs), false, nil
}

func (s *ChangeProposalService) ListProposals(ctx context.Context, params rez.ListChangeProposalsParams) (*ent.ListResult[ent.ChangeProposal], error) {
	query := s.db.Client(ctx).ChangeProposal.Query().
		WithRepoEntity().
		WithChangeLinks().
		Order(cprop.ByOccurredAt(params.GetOrder()), cprop.ByID(params.GetOrder()))
	if params.State != "" {
		state := cprop.State(params.State)
		if validateErr := cprop.StateValidator(state); validateErr != nil {
			return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, validateErr)
		}
		query.Where(cprop.StateEQ(state))
	}
	return ent.DoListQuery[ent.ChangeProposal, *ent.ChangeProposalQuery](ctx, query, params.ListParams)
}

func (s *ChangeProposalService) GetProposal(ctx context.Context, id uuid.UUID) (*ent.ChangeProposal, error) {
	query := s.db.Client(ctx).ChangeProposal.Query().
		Where(cprop.ID(id)).
		WithRepoEntity().
		WithRevisions(func(q *ent.ChangeProposalRevisionQuery) {
			q.Order(cprev.ByRecordedAt(), cprev.ByID())
		}).
		WithChangeLinks(func(q *ent.ChangeLinkQuery) {
			q.WithChangePoint(func(q *ent.ChangePointQuery) {
				q.WithEnvironment().
					WithEnvironmentSegment().
					WithDeploymentDetails()
			})
		})
	proposal, queryErr := query.Only(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("get change proposal: %w", queryErr)
	}
	return proposal, nil
}
