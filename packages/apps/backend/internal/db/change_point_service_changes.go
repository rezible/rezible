package db

import (
	"context"
	"fmt"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cl "github.com/rezible/rezible/ent/changelink"
	cp "github.com/rezible/rezible/ent/changepoint"
	cprop "github.com/rezible/rezible/ent/changeproposal"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	ne "github.com/rezible/rezible/ent/normalizedevent"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
)

const (
	changesMaxDeployments   = 20
	changesMaxMergedChanges = 20
)

func (s *ChangePointService) ListServiceChanges(ctx context.Context, params rez.ListServiceChangesParams) (*rez.ServiceChanges, error) {
	if !params.End.After(params.Start) {
		return nil, fmt.Errorf("%w: end must be after start", errs.ErrInvalidInput)
	}
	if params.End.Sub(params.Start) > rez.MaxServiceChangesWindow {
		return nil, fmt.Errorf("%w: the window is longer than the 7 day limit", errs.ErrInvalidInput)
	}

	client := s.db.Client(ctx)
	serviceID, canonicalErr := ent.CanonicalKnowledgeEntityID(ctx, client, params.ServiceEntityID)
	if canonicalErr != nil {
		return nil, fmt.Errorf("resolve service redirect: %w", canonicalErr)
	}
	queryService := client.KnowledgeEntity.Query().
		Where(kne.ID(serviceID), currentKnowledgeEntity())
	serviceEntity, serviceErr := queryService.Only(ctx)
	if serviceErr != nil {
		if !ent.IsNotFound(serviceErr) {
			return nil, fmt.Errorf("query service entity: %w", serviceErr)
		}
	}
	if serviceEntity == nil || !knowledgegraph.IsService(serviceEntity.Category, serviceEntity.Kind) {
		return nil, fmt.Errorf("%w: %s is not a known service", errs.ErrInvalidInput, params.ServiceEntityID)
	}

	listDeployments := rez.ListChangePointsParams{
		EntityID:      serviceID,
		Roles:         []string{projections.RoleChangedSubject},
		Kind:          projections.KindDeployment,
		From:          params.Start,
		FromInclusive: true,
		To:            params.End,
		ToInclusive:   true,
		Limit:         changesMaxDeployments,
	}
	result := &rez.ServiceChanges{}
	trees := newSegmentTrees(s.db)
	if params.EnvironmentScope == nil {
		deployments, listErr := s.listServiceDeployments(ctx, trees, listDeployments, nil)
		if listErr != nil {
			return nil, listErr
		}
		if deployments.Cut {
			result.Limits = append(result.Limits, fmt.Sprintf("more than %d deployments in the window; listing the %d most recent", changesMaxDeployments, changesMaxDeployments))
		}
		result.Deployments = deployments.Deployments
		return result, nil
	}

	envScope := *params.EnvironmentScope
	// An archived environment still holds its deployments.
	queryEnvironment := client.Environment.Query().Where(environment.ID(envScope.EnvironmentID))
	environmentExists, environmentErr := queryEnvironment.Exist(ctx)
	if environmentErr != nil {
		return nil, fmt.Errorf("query environment: %w", environmentErr)
	}
	if !environmentExists {
		return nil, fmt.Errorf("%w: %s is not a known environment", errs.ErrInvalidInput, envScope.EnvironmentID)
	}

	tree, treeErr := trees.get(ctx, envScope.EnvironmentID)
	if treeErr != nil {
		return nil, treeErr
	}
	for _, segmentID := range envScope.SegmentIDs {
		if segmentID != uuid.Nil && !tree.Contains(segmentID) {
			return nil, fmt.Errorf("%w: %s is not a segment of environment %s", errs.ErrInvalidInput, segmentID, envScope.EnvironmentID)
		}
	}

	filters := tree.Filters(envScope)
	ranked := make([]rez.SegmentSelection, len(filters))
	for i, filter := range filters {
		ranked[i] = filter.Segments
	}
	inEnvironment := listDeployments
	inEnvironment.EnvironmentID = &envScope.EnvironmentID
	inEnvironment.RankedSegments = ranked
	inEnvDeployments, listErr := s.listServiceDeployments(ctx, trees, inEnvironment, &envScope)
	if listErr != nil {
		return nil, listErr
	}
	if inEnvDeployments.Cut {
		result.Limits = append(result.Limits, fmt.Sprintf("more than %d deployments in the environment in the window; listing the %d closest to its segments, then most recent", changesMaxDeployments, changesMaxDeployments))
	}
	result.Deployments = inEnvDeployments.Deployments
	if params.OnlyEnvironment {
		return result, nil
	}

	otherEnvironments := listDeployments
	otherEnvironments.EnvironmentID = &envScope.EnvironmentID
	otherEnvironments.OutsideEnvironment = true
	others, othersErr := s.listServiceDeployments(ctx, trees, otherEnvironments, &envScope)
	if othersErr != nil {
		return nil, othersErr
	}
	if others.Cut {
		result.Limits = append(result.Limits, fmt.Sprintf("more than %d deployments in other environments in the window; listing the %d most recent", changesMaxDeployments, changesMaxDeployments))
	}
	result.OtherEnvironments = others.Deployments
	return result, nil
}

// serviceDeployments are listed deployments of a service, and whether the limit cut them.
type serviceDeployments struct {
	Deployments []rez.ServiceDeployment
	Cut         bool
}

// listServiceDeployments lists the service's deployments the params select, each with its merged changes, its
// segment and, given an environment scope, its relation to it.
func (s *ChangePointService) listServiceDeployments(ctx context.Context, trees *segmentTrees, params rez.ListChangePointsParams, envScope *rez.EnvironmentScope) (*serviceDeployments, error) {
	deployments, deploymentsErr := s.ListChangePoints(ctx, params)
	if deploymentsErr != nil {
		return nil, fmt.Errorf("list deployments: %w", deploymentsErr)
	}
	listed := &serviceDeployments{Cut: deployments.Cut}
	for _, d := range deployments.ChangePoints {
		deployment, listErr := s.listDeploymentChanges(ctx, params.EntityID, d)
		if listErr != nil {
			return nil, fmt.Errorf("deployment %s: %w", d.ChangePoint.ID, listErr)
		}
		tree, treeErr := trees.get(ctx, d.ChangePoint.EnvironmentID)
		if treeErr != nil {
			return nil, treeErr
		}
		deployment.Segment = tree.Segment(d.ChangePoint.EnvironmentSegmentID)
		if envScope != nil {
			deployment.Relation = tree.Relate(*envScope, d.ChangePoint.EnvironmentID, d.ChangePoint.EnvironmentSegmentID)
		}
		listed.Deployments = append(listed.Deployments, *deployment)
	}
	return listed, nil
}

func (s *ChangePointService) listDeploymentChanges(ctx context.Context, serviceEntityID uuid.UUID, d rez.ChangePoint) (*rez.ServiceDeployment, error) {
	point, details := d.ChangePoint, d.ChangePoint.Edges.DeploymentDetails
	if details == nil {
		return nil, fmt.Errorf("deployment %s has no details", point.ID)
	}
	listed := &rez.ServiceDeployment{
		Deployment:      d,
		DeployedAt:      point.OccurredAt,
		Status:          string(details.RolloutStatus),
		LinkageCoverage: details.LinkageCoverage,
	}
	if details.RevisionSha != nil {
		listed.Sha = *details.RevisionSha
	}
	if details.VersionLabel != nil {
		listed.Version = *details.VersionLabel
	}
	if point.ExternalURL != nil {
		listed.URL = *point.ExternalURL
	}
	// The previous deployment is the last succeeded one of the same service and repository, or none, to the
	// same place, which the change point pinned when it was created.
	history := deploymentHistory{
		environmentID: point.EnvironmentID,
		segmentID:     point.EnvironmentSegmentID,
		serviceID:     serviceEntityID,
		repositoryID:  details.RepoEntityID,
	}
	position := deploymentPosition{occurredAt: point.OccurredAt, id: point.ID}
	queryPrevious := s.precedingDeploymentQuery(ctx, history, position, true).
		Select(cp.FieldOccurredAt)
	previous, previousErr := queryPrevious.First(ctx)
	if previousErr != nil {
		if !ent.IsNotFound(previousErr) {
			return nil, fmt.Errorf("previous deployment: %w", previousErr)
		}
	} else {
		listed.PreviousDeployedAt = &previous.OccurredAt
	}
	if details.RepoEntityID == nil {
		return listed, nil
	}
	repository, repositoryErr := s.queryDeploymentRepository(ctx, *details.RepoEntityID)
	if repositoryErr != nil {
		return nil, fmt.Errorf("query repository: %w", repositoryErr)
	}
	listed.RepositoryEntityID = &repository.ID
	listed.RepositoryName = repository.State.DisplayName
	listed.RepositorySeenByCodeForge = len(repository.Edges.Aliases) > 0

	changes, cut, changesErr := s.listLinkedProposals(ctx, point.ID)
	if changesErr != nil {
		return nil, fmt.Errorf("list linked proposals: %w", changesErr)
	}
	listed.MergedChanges = changes
	listed.MergedChangesCut = cut
	return listed, nil
}

// queryDeploymentRepository loads the involved repository with aliases observed by a code forge.
func (s *ChangePointService) queryDeploymentRepository(ctx context.Context, repositoryID uuid.UUID) (*ent.KnowledgeEntity, error) {
	return s.db.Client(ctx).KnowledgeEntity.Query().
		Where(kne.ID(repositoryID)).
		WithAliases(func(q *ent.KnowledgeSubjectAliasQuery) {
			q.Where(ksa.HasEvidenceWith(ke.HasEventWith(ne.KindIn(projections.KindCodeForge, projections.KindCodeChange))))
		}).
		Only(ctx)
}

// listLinkedProposals lists the proposals linked to the deployment, most recently merged first, each with the
// repository evidence of its current revision, and whether the limit cut them.
func (s *ChangePointService) listLinkedProposals(ctx context.Context, pointID uuid.UUID) ([]rez.LinkedMergedChange, bool, error) {
	queryLinks := s.db.Client(ctx).ChangeLink.Query().
		Where(cl.ChangePointID(pointID)).
		WithChangeProposal(func(q *ent.ChangeProposalQuery) {
			q.WithRevisions()
		}).
		Order(cl.ByChangeProposalField(cprop.FieldMergedAt, sql.OrderDesc()), cl.ByChangeProposalID()).
		Limit(changesMaxMergedChanges + 1)
	links, queryErr := queryLinks.All(ctx)
	if queryErr != nil {
		return nil, false, fmt.Errorf("query change links: %w", queryErr)
	}
	cut := len(links) > changesMaxMergedChanges
	if cut {
		links = links[:changesMaxMergedChanges]
	}
	linked := make([]rez.LinkedMergedChange, 0, len(links))
	for _, link := range links {
		proposal := link.Edges.ChangeProposal
		revision := s.proposals.CurrentRevision(proposal)
		if revision == nil {
			return nil, false, fmt.Errorf("proposal %s has no current revision", proposal.ID)
		}
		linked = append(linked, rez.LinkedMergedChange{
			Proposal:             proposal,
			RepositoryEvidenceID: revision.RepositoryEvidenceID,
			Link:                 link.MatchMethod,
		})
	}
	return linked, cut, nil
}
