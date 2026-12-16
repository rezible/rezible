package db

import (
	"context"
	"fmt"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kela "github.com/rezible/rezible/ent/knowledgeentitylinkingattribute"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	kpd "github.com/rezible/rezible/ent/knowledgeproposaldecision"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/knowledgegraph"
)

type KnowledgeProposalService struct {
	db        rez.Database
	ingestion rez.KnowledgeGraphIngestionService
	aliases   rez.KnowledgeEntityAliasService
	names     integrationNames
}

func NewKnowledgeProposalService(db rez.Database, ingestion rez.KnowledgeGraphIngestionService, aliases rez.KnowledgeEntityAliasService, registry *integrations.Registry) (*KnowledgeProposalService, error) {
	return &KnowledgeProposalService{db: db, ingestion: ingestion, aliases: aliases, names: integrationNames{registry: registry}}, nil
}

// withProposalDetails loads a proposal's cited evidence with its alias, and its decisions with their users.
func (s *KnowledgeProposalService) withProposalDetails(query *ent.KnowledgeProposalQuery) *ent.KnowledgeProposalQuery {
	return query.
		WithEvidence(func(eq *ent.KnowledgeEvidenceQuery) {
			eq.WithSubjectAlias()
		}).
		WithDecisions(func(dq *ent.KnowledgeProposalDecisionQuery) {
			dq.WithUser().
				Order(kpd.ByCreatedAt(), kpd.ByID())
		})
}

func (s *KnowledgeProposalService) ListProposals(ctx context.Context, params rez.ListProposalsParams) (*ent.ListResult[ent.KnowledgeProposal], error) {
	query := s.withProposalDetails(s.db.Client(ctx).KnowledgeProposal.Query()).
		Order(kp.ByCreatedAt(params.GetOrder()), kp.ByID(params.GetOrder()))

	if len(params.Statuses) > 0 {
		query.Where(kp.StatusIn(params.Statuses...))
	}
	if len(params.EntityIDs) > 0 {
		namedPred, namedErr := s.namingEntities(ctx, params)
		if namedErr != nil {
			return nil, namedErr
		}
		query.Where(namedPred)
	}

	return ent.DoListQuery[ent.KnowledgeProposal, *ent.KnowledgeProposalQuery](ctx, query, params.ListParams)
}

func (s *KnowledgeProposalService) ListProposalsWithValues(ctx context.Context, params rez.ListProposalsParams) (*ent.ListResult[rez.KnowledgeProposalWithValues], error) {
	proposals, listErr := s.ListProposals(ctx, params)
	if listErr != nil {
		return nil, listErr
	}
	withValues, valuesErr := s.withValues(ctx, proposals.Data)
	if valuesErr != nil {
		return nil, valuesErr
	}
	return &ent.ListResult[rez.KnowledgeProposalWithValues]{
		Data:     withValues,
		Page:     proposals.Page,
		PageSize: proposals.PageSize,
		Total:    proposals.Total,
	}, nil
}

func (s *KnowledgeProposalService) getProposal(ctx context.Context, id uuid.UUID) (*ent.KnowledgeProposal, error) {
	return s.withProposalDetails(s.db.Client(ctx).KnowledgeProposal.Query()).
		Where(kp.ID(id)).
		Only(ctx)
}

func (s *KnowledgeProposalService) GetProposalWithValues(ctx context.Context, id uuid.UUID) (*rez.KnowledgeProposalWithValues, error) {
	proposal, getErr := s.getProposal(ctx, id)
	if getErr != nil {
		return nil, getErr
	}
	withValues, valuesErr := s.withValues(ctx, []*ent.KnowledgeProposal{proposal})
	if valuesErr != nil {
		return nil, valuesErr
	}
	return withValues[0], nil
}

// withValues reads the entities holding the proposals' values now, with their aliases, in one query for the
// holders and one for the aliases.
func (s *KnowledgeProposalService) withValues(ctx context.Context, proposals []*ent.KnowledgeProposal) ([]*rez.KnowledgeProposalWithValues, error) {
	holders, holdersErr := s.resolveProposalValues(ctx, proposals)
	if holdersErr != nil {
		return nil, fmt.Errorf("resolve proposal values: %w", holdersErr)
	}
	entityIDs := mapset.NewSet[uuid.UUID]()
	for _, holder := range holders {
		entityIDs.Add(holder.ID)
	}
	aliases, aliasesErr := s.aliases.ListEntityAliases(ctx, entityIDs.ToSlice())
	if aliasesErr != nil {
		return nil, fmt.Errorf("list entity aliases: %w", aliasesErr)
	}

	valueOf := func(value string, holder *ent.KnowledgeEntity) rez.KnowledgeProposalValue {
		if holder == nil {
			return rez.KnowledgeProposalValue{Value: value}
		}
		withAliases := &rez.KnowledgeEntityWithAliases{Entity: holder, Aliases: aliases[holder.ID]}
		return rez.KnowledgeProposalValue{Value: value, Holder: withAliases}
	}
	withValues := make([]*rez.KnowledgeProposalWithValues, len(proposals))
	for i, proposal := range proposals {
		holderA, holderB := holders.of(proposal)
		withValues[i] = &rez.KnowledgeProposalWithValues{
			Proposal: proposal,
			ValueA:   valueOf(proposal.ValueA, holderA),
			ValueB:   valueOf(proposal.ValueB, holderB),
		}
		if evidence := proposal.Edges.Evidence; evidence != nil && evidence.Edges.SubjectAlias != nil {
			withValues[i].EvidenceIntegrationDisplayName = s.names.displayName(evidence.Edges.SubjectAlias.Provider)
		}
	}
	return withValues, nil
}

// knowledgeValueHolders are the entities holding linking values now. A value no entity holds is absent.
type knowledgeValueHolders map[rez.KnowledgeLinkingValue]*ent.KnowledgeEntity

// of returns the entities holding the proposal's two values, nil for a value no entity holds.
func (h knowledgeValueHolders) of(p *ent.KnowledgeProposal) (a, b *ent.KnowledgeEntity) {
	a = h[rez.KnowledgeLinkingValue{Attribute: p.Attribute, Value: p.ValueA}]
	b = h[rez.KnowledgeLinkingValue{Attribute: p.Attribute, Value: p.ValueB}]
	return a, b
}

// resolveProposalValues finds the entity holding each of the proposals' values now.
func (s *KnowledgeProposalService) resolveProposalValues(ctx context.Context, proposals []*ent.KnowledgeProposal) (knowledgeValueHolders, error) {
	holders := make(knowledgeValueHolders, 2*len(proposals))
	if len(proposals) == 0 {
		return holders, nil
	}
	valuePreds := make([]predicate.KnowledgeEntityLinkingAttribute, 0, len(proposals))
	for _, proposal := range proposals {
		valuePreds = append(valuePreds, kela.And(
			kela.Attribute(proposal.Attribute),
			kela.ValueIn(proposal.ValueA, proposal.ValueB),
		))
	}
	queryHolders := s.db.Client(ctx).KnowledgeEntityLinkingAttribute.Query().
		Where(kela.Or(valuePreds...)).
		WithEntity()
	values, holdersErr := queryHolders.All(ctx)
	if holdersErr != nil {
		return nil, fmt.Errorf("query proposal value holders: %w", holdersErr)
	}
	for _, value := range values {
		holders[rez.KnowledgeLinkingValue{Attribute: value.Attribute, Value: value.Value}] = value.Edges.Entity
	}
	return holders, nil
}

// unconfirmedMatchesTotalCapPerEntity sets the total cap on pending proposals read across all the entities
// asked about: ten times their number, shared, so one entity may have more than ten listed and another fewer.
const unconfirmedMatchesTotalCapPerEntity = 10

func (s *KnowledgeProposalService) ListUnconfirmedMatches(ctx context.Context, entityIDs []uuid.UUID) (map[uuid.UUID][]rez.UnconfirmedMatch, error) {
	matches := make(map[uuid.UUID][]rez.UnconfirmedMatch)
	if len(entityIDs) == 0 {
		return matches, nil
	}
	listParams := rez.ListProposalsParams{
		ListParams: ent.ListParams{PageSize: unconfirmedMatchesTotalCapPerEntity * len(entityIDs), OrderAsc: true},
		Statuses:   []kp.Status{kp.StatusPending},
		EntityIDs:  entityIDs,
	}
	proposals, listErr := s.ListProposals(ctx, listParams)
	if listErr != nil {
		return nil, fmt.Errorf("list pending proposals: %w", listErr)
	}
	if len(proposals.Data) == 0 {
		return matches, nil
	}

	holders, holdersErr := s.resolveProposalValues(ctx, proposals.Data)
	if holdersErr != nil {
		return nil, holdersErr
	}

	requested := mapset.NewSet(entityIDs...)
	for _, proposal := range proposals.Data {
		entityA, entityB := holders.of(proposal)
		if entityA == nil || entityB == nil || entityA.ID == entityB.ID {
			continue
		}
		if requested.Contains(entityA.ID) {
			matches[entityA.ID] = append(matches[entityA.ID], rez.UnconfirmedMatch{
				ProposalID: proposal.ID,
				Rationale:  proposal.Rationale,
				Value:      proposal.ValueB,
				Entity:     entityB,
			})
		}
		if requested.Contains(entityB.ID) {
			matches[entityB.ID] = append(matches[entityB.ID], rez.UnconfirmedMatch{
				ProposalID: proposal.ID,
				Rationale:  proposal.Rationale,
				Value:      proposal.ValueA,
				Entity:     entityA,
			})
		}
	}
	return matches, nil
}

// namingEntities matches proposals naming a linking value the entities hold now. Proposals name values, not
// entities, so a proposal follows its values when they move to another entity.
func (s *KnowledgeProposalService) namingEntities(ctx context.Context, params rez.ListProposalsParams) (predicate.KnowledgeProposal, error) {
	valuesQuery := s.db.Client(ctx).KnowledgeEntityLinkingAttribute.Query().
		Where(kela.EntityIDIn(params.EntityIDs...))
	values, queryErr := valuesQuery.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query entity linking attributes: %w", queryErr)
	}

	valuesByAttribute := make(map[string][]string)
	for _, value := range values {
		valuesByAttribute[value.Attribute] = append(valuesByAttribute[value.Attribute], value.Value)
	}
	preds := make([]predicate.KnowledgeProposal, 0, len(valuesByAttribute))
	for attribute, attributeValues := range valuesByAttribute {
		preds = append(preds, kp.And(
			kp.Attribute(attribute),
			kp.Or(kp.ValueAIn(attributeValues...), kp.ValueBIn(attributeValues...)),
		))
	}
	if len(preds) == 0 {
		// The entities hold no linking values, so no proposal names them.
		return kp.IDIn(), nil
	}
	return kp.Or(preds...), nil
}

func (s *KnowledgeProposalService) ConfirmProposal(ctx context.Context, id uuid.UUID, expectedMergeImpact string) (*rez.KnowledgeProposalWithValues, error) {
	userID, userErr := s.decidingUser(ctx)
	if userErr != nil {
		return nil, userErr
	}

	confirmErr := s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		proposal, lockErr := s.lockProposal(ctx, id)
		if lockErr != nil {
			return lockErr
		}
		if proposal.Status == kp.StatusConfirmed {
			return errs.Wrap(errs.ErrConflict, errs.CodeConflict, "This proposal is already confirmed.")
		}

		entityA, entityB, valuesErr := s.resolveValues(ctx, proposal)
		if valuesErr != nil {
			return valuesErr
		}
		var merged *rez.MergeEntitiesResult
		// The proposals the member was shown being settled, in the statuses they were shown.
		var implied []*ent.KnowledgeProposal
		if entityA.ID == entityB.ID && expectedMergeImpact != "" {
			return errMergeImpactChanged
		}
		if entityA.ID != entityB.ID {
			// The impact is checked under the merge's entity locks, so what it merges is what was shown.
			expectShown := func(ctx context.Context, preview *rez.MergeEntitiesPreview) error {
				if impliedErr := s.describeImpact(ctx, proposal, preview); impliedErr != nil {
					return impliedErr
				}
				if preview == nil {
					// The names came to be on one entity, so the merge changes nothing.
					if expectedMergeImpact != "" {
						return errMergeImpactChanged
					}
					return nil
				}
				if preview.Fingerprint != expectedMergeImpact {
					return errMergeImpactChanged
				}
				implied = preview.ImpliedProposals
				return nil
			}
			mergeParams := rez.MergeEntitiesParams{
				ProposalID:   proposal.ID,
				EntityIDs:    [2]uuid.UUID{entityA.ID, entityB.ID},
				Precondition: expectShown,
			}
			result, mergeErr := s.ingestion.MergeEntities(ctx, mergeParams)
			if mergeErr != nil {
				return fmt.Errorf("merge entities: %w", mergeErr)
			}
			merged = result
		}

		if decideErr := s.decide(ctx, proposal.ID, kp.StatusConfirmed, userID); decideErr != nil {
			return decideErr
		}
		if merged == nil || !merged.Merged {
			return nil
		}
		return s.confirmImplied(ctx, proposal, implied, userID)
	})
	if confirmErr != nil {
		// A merge can deadlock with a projection or another merge naming the same entities; Postgres aborts
		// one side, and nothing was changed.
		if s.db.IsTransientError(confirmErr) {
			return nil, errs.Wrap(fmt.Errorf("%w: %w", errs.ErrConflict, confirmErr), errs.CodeConflict,
				"Something else changed these services at the same time. Try again.")
		}
		return nil, confirmErr
	}
	return s.GetProposalWithValues(ctx, id)
}

func (s *KnowledgeProposalService) RejectProposal(ctx context.Context, id uuid.UUID) (*rez.KnowledgeProposalWithValues, error) {
	userID, userErr := s.decidingUser(ctx)
	if userErr != nil {
		return nil, userErr
	}

	rejectErr := s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		proposal, lockErr := s.lockProposal(ctx, id)
		if lockErr != nil {
			return lockErr
		}
		if proposal.Status != kp.StatusPending {
			return errs.Wrap(errs.ErrConflict, errs.CodeConflict,
				fmt.Sprintf("Only a pending proposal can be rejected; this one is %s.", proposal.Status))
		}
		return s.decide(ctx, proposal.ID, kp.StatusRejected, userID)
	})
	if rejectErr != nil {
		return nil, rejectErr
	}
	return s.GetProposalWithValues(ctx, id)
}

func (s *KnowledgeProposalService) PreviewMerge(ctx context.Context, proposal *ent.KnowledgeProposal) (*rez.MergeEntitiesPreview, error) {
	if proposal.Status == kp.StatusConfirmed {
		return nil, nil
	}
	holders, holdersErr := s.resolveProposalValues(ctx, []*ent.KnowledgeProposal{proposal})
	if holdersErr != nil {
		return nil, holdersErr
	}
	entityA, entityB := holders.of(proposal)
	if entityA == nil || entityB == nil || entityA.ID == entityB.ID {
		return nil, nil
	}
	preview, previewErr := s.ingestion.PreviewMergeEntities(ctx, [2]uuid.UUID{entityA.ID, entityB.ID})
	if previewErr != nil || preview == nil {
		return preview, previewErr
	}
	if describeErr := s.describeImpact(ctx, proposal, preview); describeErr != nil {
		return nil, describeErr
	}
	return preview, nil
}

// errMergeImpactChanged refuses a confirmation whose merge would change something other than what was shown.
var errMergeImpactChanged = errs.Wrap(errs.ErrConflict, errs.CodeConflict,
	"What confirming this match changes has changed since it was shown. Review it again.")

// describeImpact sets the other proposals the merge preview would settle, and the fingerprint identifying the
// preview with them in their statuses. A nil preview, of names already on one entity, has neither, and the
// fingerprint it is shown with is empty.
func (s *KnowledgeProposalService) describeImpact(ctx context.Context, proposal *ent.KnowledgeProposal, preview *rez.MergeEntitiesPreview) error {
	if preview == nil {
		return nil
	}
	implied, impliedErr := s.queryImplied(ctx, proposal, preview.Survivor.ID, preview.Merged.ID)
	if impliedErr != nil {
		return impliedErr
	}
	impact := knowledgegraph.MergeImpact{
		SurvivorID:       preview.Survivor.ID,
		MergedID:         preview.Merged.ID,
		Counts:           []int{preview.LearningSubjects, preview.ChangeInvolvements, preview.RetiredHealthProfiles},
		ImpliedProposals: make([]knowledgegraph.ImpliedProposal, len(implied)),
	}
	for i, implied := range implied {
		impact.ImpliedProposals[i] = knowledgegraph.ImpliedProposal{ID: implied.ID, Status: string(implied.Status)}
	}
	preview.ImpliedProposals = implied
	preview.Fingerprint = impact.Fingerprint()
	return nil
}

// decidingUser returns the person deciding on a proposal. Only people decide: system and agent identities are
// refused.
func (s *KnowledgeProposalService) decidingUser(ctx context.Context) (uuid.UUID, error) {
	exec := execution.GetContext(ctx)
	userID, hasUser := exec.UserID()
	if !exec.IsUser() || !hasUser || userID == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: only a person can decide on a proposal", errs.ErrForbidden)
	}
	return userID, nil
}

// lockProposal locks the proposal's row, so two decisions on it are made one after the other and each sees the
// status the other left.
func (s *KnowledgeProposalService) lockProposal(ctx context.Context, id uuid.UUID) (*ent.KnowledgeProposal, error) {
	lockProposal := s.db.Client(ctx).KnowledgeProposal.Query().
		Where(kp.ID(id)).
		ForUpdate()
	proposal, lockErr := lockProposal.Only(ctx)
	if lockErr != nil {
		return nil, fmt.Errorf("lock proposal: %w", lockErr)
	}
	return proposal, nil
}

// resolveValues returns the entities holding the proposal's two values, which may be one entity.
func (s *KnowledgeProposalService) resolveValues(ctx context.Context, proposal *ent.KnowledgeProposal) (*ent.KnowledgeEntity, *ent.KnowledgeEntity, error) {
	holders, holdersErr := s.resolveProposalValues(ctx, []*ent.KnowledgeProposal{proposal})
	if holdersErr != nil {
		return nil, nil, holdersErr
	}
	entityA, entityB := holders.of(proposal)
	if entityA == nil || entityB == nil {
		return nil, nil, errs.Wrap(errs.ErrConflict, errs.CodeConflict, fmt.Sprintf(
			"This proposal is %s, but one of its names no longer belongs to anything Rezible knows.", proposal.Status))
	}
	return entityA, entityB, nil
}

// decide records a person's decision and sets the proposal's status to it.
func (s *KnowledgeProposalService) decide(ctx context.Context, proposalID uuid.UUID, status kp.Status, userID uuid.UUID) error {
	client := s.db.Client(ctx)
	recordDecision := client.KnowledgeProposalDecision.Create().
		SetProposalID(proposalID).
		SetStatus(kpd.Status(status)).
		SetUserID(userID)
	if recordErr := recordDecision.Exec(ctx); recordErr != nil {
		return fmt.Errorf("record decision: %w", recordErr)
	}
	setStatus := client.KnowledgeProposal.UpdateOneID(proposalID).
		SetStatus(status)
	if statusErr := setStatus.Exec(ctx); statusErr != nil {
		return fmt.Errorf("set proposal status: %w", statusErr)
	}
	return nil
}

// confirmImplied confirms the proposals the person was shown the merge settling, each as a decision by them,
// implied by the merged proposal. Each is confirmed with an update conditioned on the status it was shown in, so a
// decision on it committed since aborts the confirmation rather than being overridden.
func (s *KnowledgeProposalService) confirmImplied(ctx context.Context, merged *ent.KnowledgeProposal, implied []*ent.KnowledgeProposal, userID uuid.UUID) error {
	client := s.db.Client(ctx)
	for _, proposal := range implied {
		confirm := client.KnowledgeProposal.UpdateOneID(proposal.ID).
			Where(kp.StatusEQ(proposal.Status)).
			SetStatus(kp.StatusConfirmed)
		if confirmErr := confirm.Exec(ctx); confirmErr != nil {
			if ent.IsNotFound(confirmErr) {
				return errMergeImpactChanged
			}
			return fmt.Errorf("confirm implied proposal: %w", confirmErr)
		}
		recordDecision := client.KnowledgeProposalDecision.Create().
			SetProposalID(proposal.ID).
			SetStatus(kpd.StatusConfirmed).
			SetUserID(userID).
			SetImpliedByProposalID(merged.ID)
		if recordErr := recordDecision.Exec(ctx); recordErr != nil {
			return fmt.Errorf("record implied decision: %w", recordErr)
		}
	}
	return nil
}

// queryImplied lists the proposals with the proposal's attribute, other than it and not confirmed, whose two
// values are both linking values of the entities, with their decisions.
func (s *KnowledgeProposalService) queryImplied(ctx context.Context, proposal *ent.KnowledgeProposal, entityIDs ...uuid.UUID) ([]*ent.KnowledgeProposal, error) {
	client := s.db.Client(ctx)
	queryValues := client.KnowledgeEntityLinkingAttribute.Query().
		Where(kela.EntityIDIn(entityIDs...), kela.Attribute(proposal.Attribute)).
		Select(kela.FieldValue)
	values, valuesErr := queryValues.Strings(ctx)
	if valuesErr != nil {
		return nil, fmt.Errorf("query entity values: %w", valuesErr)
	}
	queryImplied := s.withProposalDetails(client.KnowledgeProposal.Query()).
		Where(
			kp.Attribute(proposal.Attribute),
			kp.IDNEQ(proposal.ID),
			kp.StatusNEQ(kp.StatusConfirmed),
			kp.ValueAIn(values...),
			kp.ValueBIn(values...),
		).
		Order(kp.ByCreatedAt(), kp.ByID())
	implied, impliedErr := queryImplied.All(ctx)
	if impliedErr != nil {
		return nil, fmt.Errorf("query implied proposals: %w", impliedErr)
	}
	return implied, nil
}
