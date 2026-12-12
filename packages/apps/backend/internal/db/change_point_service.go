package db

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	cpi "github.com/rezible/rezible/ent/changepointinvolvement"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/projections"
)

type ChangePointService struct {
	db        rez.Database
	msgs      rez.MessageQueue
	jobs      rez.JobService
	proposals rez.ChangeProposalService
}

var _ rez.ChangePointService = (*ChangePointService)(nil)

func NewChangePointService(db rez.Database, msgs rez.MessageQueue, js rez.JobService, proposals rez.ChangeProposalService) (*ChangePointService, error) {
	return &ChangePointService{db: db, msgs: msgs, jobs: js, proposals: proposals}, nil
}

func (s *ChangePointService) ListChangePoints(ctx context.Context, params rez.ListChangePointsParams) (*rez.ChangePoints, error) {
	if params.Kind == "" || params.EntityID == uuid.Nil {
		return nil, fmt.Errorf("%w: change point kind and entity are required", errs.ErrInvalidInput)
	}
	if params.Limit < 1 || params.Limit > 100 {
		return nil, fmt.Errorf("%w: limit must be 1 to 100", errs.ErrInvalidInput)
	}
	kindRoles := projections.InvolvementRoles(params.Kind)
	if len(kindRoles) == 0 {
		return nil, fmt.Errorf("%w: %q records no change points", errs.ErrInvalidInput, params.Kind)
	}
	for _, role := range params.Roles {
		if !slices.Contains(kindRoles, role) {
			return nil, fmt.Errorf("%w: %q is not an involvement role of %q", errs.ErrInvalidInput, role, params.Kind)
		}
	}
	roles := params.Roles
	if len(roles) == 0 {
		roles = kindRoles
	}
	client := s.db.Client(ctx)
	entityID, canonicalErr := ent.CanonicalKnowledgeEntityID(ctx, client, params.EntityID)
	if canonicalErr != nil {
		return nil, fmt.Errorf("resolve entity redirect: %w", canonicalErr)
	}

	query := client.ChangePoint.Query().
		Where(
			cp.Kind(params.Kind),
			cp.HasInvolvementWith(
				cpi.RoleIn(roles...),
				cpi.HasSubjectAliasWith(ksa.EntityID(entityID)),
			),
		).
		WithLatestEvent().
		WithEnvironment().
		WithDeploymentDetails().
		WithInvolvement(func(q *ent.ChangePointInvolvementQuery) {
			q.Order(cpi.ByEvidenceID()).
				WithSubjectAlias()
		}).
		Limit(params.Limit + 1)
	if params.EnvironmentID != nil {
		if params.OutsideEnvironment {
			query.Where(cp.EnvironmentIDNEQ(*params.EnvironmentID))
		} else {
			query.Where(cp.EnvironmentID(*params.EnvironmentID))
		}
	}
	if len(params.RankedSegments) > 0 {
		buckets := make([]predicate.ChangePoint, len(params.RankedSegments))
		for i, selection := range params.RankedSegments {
			buckets[i] = s.segmentPredicate(selection)
		}
		query.Where(cp.Or(buckets...))
		if len(params.RankedSegments) > 1 {
			query.Order(s.segmentRankOrder(buckets))
		}
	}
	query.Order(cp.ByOccurredAt(sql.OrderDesc()), cp.ByID())
	if !params.From.IsZero() {
		if params.FromInclusive {
			query.Where(cp.OccurredAtGTE(params.From))
		} else {
			query.Where(cp.OccurredAtGT(params.From))
		}
	}
	if !params.To.IsZero() {
		if params.ToInclusive {
			query.Where(cp.OccurredAtLTE(params.To))
		} else {
			query.Where(cp.OccurredAtLT(params.To))
		}
	}
	points, queryErr := query.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query change points: %w", queryErr)
	}

	result := &rez.ChangePoints{}
	if len(points) > params.Limit {
		result.Cut = true
		points = points[:params.Limit]
	}
	for _, point := range points {
		item := rez.ChangePoint{
			ChangePoint: point,
			Involved:    point.Edges.Involvement,
		}
		for _, involvement := range item.Involved {
			if involvedID := involvement.Edges.SubjectAlias.EntityID; involvedID != nil && *involvedID == entityID && slices.Contains(roles, involvement.Role) {
				item.Involvement = involvement
				break
			}
		}
		result.ChangePoints = append(result.ChangePoints, item)
	}
	return result, nil
}

// segmentPredicate selects change points in one of the selected segments, or stating none when selected.
func (s *ChangePointService) segmentPredicate(selection rez.SegmentSelection) predicate.ChangePoint {
	inSegments := cp.EnvironmentSegmentIDIn(selection.IDs...)
	if selection.NoSegment {
		return cp.Or(inSegments, cp.EnvironmentSegmentIDIsNil())
	}
	return inSegments
}

// segmentRankOrder orders change points by the earliest bucket they match, so ranking applies before LIMIT.
// Ent generates no CASE ordering over predicates, so this renders the buckets' predicates into a CASE
// expression. OrderExprFunc drops arguments, so the expression is added through OrderExpr(sql.ExprFunc(...)),
// which numbers its placeholders after the WHERE arguments.
func (s *ChangePointService) segmentRankOrder(buckets []predicate.ChangePoint) cp.OrderOption {
	return func(sel *sql.Selector) {
		sel.CollectPredicates()
		for _, bucket := range buckets {
			bucket(sel)
		}
		collected := sel.CollectedPredicates()
		sel.UncollectedPredicates()
		sel.OrderExpr(sql.ExprFunc(func(b *sql.Builder) {
			b.WriteString("CASE")
			for rank, matches := range collected {
				b.WriteString(" WHEN ").
					Join(matches).
					WriteString(" THEN ").
					WriteString(strconv.Itoa(rank))
			}
			b.WriteString(" ELSE ").
				WriteString(strconv.Itoa(len(collected))).
				WriteString(" END")
		}))
	}
}

// withRuntimeChange loads what ListRuntimeChanges lists of each change point.
func withRuntimeChange(query *ent.ChangePointQuery) *ent.ChangePointQuery {
	return query.
		WithEnvironment().
		WithEnvironmentSegment().
		WithDeploymentDetails().
		WithInvolvement(func(q *ent.ChangePointInvolvementQuery) {
			q.Order(cpi.ByEvidenceID()).
				WithSubjectAlias(func(q *ent.KnowledgeSubjectAliasQuery) {
					q.WithEntity()
				})
		})
}

func (s *ChangePointService) ListRuntimeChanges(ctx context.Context, params rez.ListRuntimeChangesParams) (*ent.ListResult[ent.ChangePoint], error) {
	query := withRuntimeChange(s.db.Client(ctx).ChangePoint.Query()).
		WithChangeLinks().
		Order(cp.ByOccurredAt(params.GetOrder()), cp.ByID(params.GetOrder()))
	if params.Kind != "" {
		query.Where(cp.Kind(params.Kind))
	}
	return ent.DoListQuery[ent.ChangePoint, *ent.ChangePointQuery](ctx, query, params.ListParams)
}

func (s *ChangePointService) GetRuntimeChange(ctx context.Context, id uuid.UUID) (*ent.ChangePoint, error) {
	query := withRuntimeChange(s.db.Client(ctx).ChangePoint.Query().Where(cp.ID(id))).
		WithChangeLinks(func(q *ent.ChangeLinkQuery) {
			q.WithChangeProposal()
		})
	point, queryErr := query.Only(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("get change point: %w", queryErr)
	}
	return point, nil
}
