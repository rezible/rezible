package db

import (
	"context"
	"fmt"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	"github.com/rezible/rezible/ent/incidentrole"
	ira "github.com/rezible/rezible/ent/incidentroleassignment"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	lc "github.com/rezible/rezible/ent/learningcontradiction"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/retrospective"
	"github.com/rezible/rezible/ent/review"
	ri "github.com/rezible/rezible/ent/reviewitem"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

type InboxService struct {
	db rez.Database
}

func NewInboxService(db rez.Database) (*InboxService, error) {
	return &InboxService{db: db}, nil
}

func (s *InboxService) ListItems(ctx context.Context, limit int) ([]*rez.InboxItem, error) {
	userID, isUser := execution.GetContext(ctx).UserID()
	if !isUser {
		return nil, errs.ErrForbidden
	}

	items := make([]*rez.InboxItem, 0)
	listGroups := []func(context.Context, uuid.UUID, int) ([]*rez.InboxItem, error){
		s.listIncidentRoles,
		s.listWaitingReviews,
		// Conflicts come before matches, which a catalogue import can propose by the hundred.
		s.listLearningConflicts,
		s.listCatalogueMatches,
	}
	for _, listGroup := range listGroups {
		remaining := limit - len(items)
		if remaining <= 0 {
			break
		}
		groupItems, listErr := listGroup(ctx, userID, remaining)
		if listErr != nil {
			return nil, listErr
		}
		items = append(items, groupItems...)
	}
	return items, nil
}

func (s *InboxService) listIncidentRoles(ctx context.Context, userID uuid.UUID, limit int) ([]*rez.InboxItem, error) {
	holdsRole := []predicate.IncidentRoleAssignment{
		ira.UserID(userID),
		ira.HasRoleWith(incidentrole.ArchiveTimeIsNil()),
	}
	listIncidents := s.db.Client(ctx).Incident.Query().
		Where(
			incident.ResponseStateNEQ(incident.ResponseStateResolved),
			incident.HasRoleAssignmentsWith(holdsRole...),
		).
		WithRoleAssignments(func(q *ent.IncidentRoleAssignmentQuery) {
			q.Where(holdsRole...).
				WithRole().
				Order(ira.ByRoleField(incidentrole.FieldName), ira.ByID())
		}).
		Order(incident.ByOpenedAt(sql.OrderDesc()), incident.ByID()).
		Limit(limit)
	incidents, listErr := listIncidents.All(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list incidents with a role: %w", listErr)
	}
	items := make([]*rez.InboxItem, len(incidents))
	for i, inc := range incidents {
		items[i] = &rez.InboxItem{Kind: rez.InboxItemKindIncidentRole, OccurredAt: inc.OpenedAt, Incident: inc}
	}
	return items, nil
}

func (s *InboxService) listWaitingReviews(ctx context.Context, userID uuid.UUID, limit int) ([]*rez.InboxItem, error) {
	listReviews := s.db.Client(ctx).Review.Query().
		Where(
			review.ReviewerID(userID),
			review.StateEQ(review.StateWaiting),
			review.HasRetrospectiveWith(
				retrospective.StateEQ(retrospective.StateInReview),
				retrospective.HasIncidentWith(incident.ArchiveTimeIsNil()),
			),
		).
		WithRequester().
		WithRetrospective(func(q *ent.RetrospectiveQuery) {
			q.WithIncident()
		}).
		Order(review.ByCreatedAt(sql.OrderDesc()), review.ByID()).
		Limit(limit)
	reviews, listErr := listReviews.All(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list waiting reviews: %w", listErr)
	}
	items := make([]*rez.InboxItem, len(reviews))
	for i, r := range reviews {
		items[i] = &rez.InboxItem{Kind: rez.InboxItemKindReview, OccurredAt: r.CreatedAt, Review: r}
	}
	return items, nil
}

// listCatalogueMatches lists matches for every member; who may confirm them is decided where they are confirmed.
func (s *InboxService) listCatalogueMatches(ctx context.Context, _ uuid.UUID, limit int) ([]*rez.InboxItem, error) {
	listProposals := s.db.Client(ctx).KnowledgeProposal.Query().
		Where(kp.StatusEQ(kp.StatusPending)).
		Order(kp.ByCreatedAt(sql.OrderDesc()), kp.ByID()).
		Limit(limit)
	proposals, listErr := listProposals.All(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list pending catalogue matches: %w", listErr)
	}
	items := make([]*rez.InboxItem, len(proposals))
	for i, proposal := range proposals {
		items[i] = &rez.InboxItem{Kind: rez.InboxItemKindCatalogueMatch, OccurredAt: proposal.CreatedAt, Proposal: proposal}
	}
	return items, nil
}

// listLearningConflicts lists pending learning conflicts for every member.
func (s *InboxService) listLearningConflicts(ctx context.Context, _ uuid.UUID, limit int) ([]*rez.InboxItem, error) {
	listItems := s.db.Client(ctx).ReviewItem.Query().
		Where(ri.StatusEQ(ri.StatusPending)).
		WithFlaggedBy().
		WithLearning(func(q *ent.OperationalLearningQuery) {
			q.WithContradictions(func(q *ent.LearningContradictionQuery) {
				q.Order(lc.ByCreatedAt(sql.OrderDesc()), lc.ByID())
			}).
				WithSubjects(func(q *ent.OperationalLearningSubjectQuery) {
					q.WithKnowledgeEntity()
				})
		}).
		Order(ri.ByCreatedAt(sql.OrderDesc()), ri.ByID()).
		Limit(limit)
	items, listErr := listItems.All(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list pending learning conflicts: %w", listErr)
	}
	inboxItems := make([]*rez.InboxItem, len(items))
	for i, item := range items {
		inboxItems[i] = &rez.InboxItem{Kind: rez.InboxItemKindLearningConflict, OccurredAt: item.CreatedAt, ReviewItem: item}
	}
	return inboxItems, nil
}
