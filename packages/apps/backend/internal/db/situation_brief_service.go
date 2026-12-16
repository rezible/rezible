package db

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cprev "github.com/rezible/rezible/ent/changeproposalrevision"
	ol "github.com/rezible/rezible/ent/operationallearning"
	sit "github.com/rezible/rezible/ent/situation"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/environments"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

// briefChangesAfterOpenedStart is how long after a situation opened the lookup of later deployments starts.
// The changes lookup's start is inclusive, so a deployment at the opening is listed once, before it opened.
const briefChangesAfterOpenedStart = time.Millisecond

const (
	// maxBriefServices is how many of a situation's services its brief shows.
	maxBriefServices = 10
	// briefChangesLeadIn is how long before a situation opened its brief lists deployments.
	briefChangesLeadIn = 24 * time.Hour
)

type SituationBriefService struct {
	db           rez.Database
	clock        rez.Clock
	changePoints rez.ChangePointService
	proposals    rez.KnowledgeProposalService
	integrations rez.InstalledIntegrationGetter
	situations   rez.SituationService
	// investigations and learnings are read by GetSituationSummary.
	investigations rez.InvestigationOutputService
	learnings      rez.OperationalLearningService
	// knowledge resolves the service a situation ref names.
	knowledge rez.KnowledgeGraphQueryService
}

func NewSituationBriefService(
	db rez.Database,
	clock rez.Clock,
	changePoints rez.ChangePointService,
	proposals rez.KnowledgeProposalService,
	integrations rez.InstalledIntegrationGetter,
	situations rez.SituationService,
	investigations rez.InvestigationOutputService,
	learnings rez.OperationalLearningService,
	knowledge rez.KnowledgeGraphQueryService,
) (*SituationBriefService, error) {
	s := &SituationBriefService{
		db:             db,
		clock:          clock,
		changePoints:   changePoints,
		proposals:      proposals,
		integrations:   integrations,
		situations:     situations,
		investigations: investigations,
		learnings:      learnings,
		knowledge:      knowledge,
	}
	return s, nil
}

// briefSituation is a situation with its services, as the brief shows them.
type briefSituation struct {
	situation *ent.Situation
	refs      []rez.SituationObservationRef
	scopes    map[rez.SituationObservationRef]*ent.ObservationScope
	// envelopes, observedSegments and tree are set by loadEnvironmentScopes.
	envelopes map[rez.SituationObservationRef]rez.SituationObservationEnvelope
	// services are at most maxBriefServices; total counts all of them.
	services []*ent.KnowledgeEntity
	total    int
	// observedSegments are, by service, the segments of the observations whose scope holds it.
	observedSegments map[uuid.UUID][]uuid.UUID
	// tree is the situation's environment's segments.
	tree *environments.SegmentTree
}

// envScope is where the service was observed: the situation's environment and the service's observed segments.
func (b *briefSituation) envScope(serviceID uuid.UUID) rez.EnvironmentScope {
	return rez.EnvironmentScope{EnvironmentID: b.situation.EnvironmentID, SegmentIDs: b.observedSegments[serviceID]}
}

func (s *SituationBriefService) loadSituation(ctx context.Context, situationID uuid.UUID) (*briefSituation, error) {
	querySituation := s.db.Client(ctx).Situation.Query().
		Where(sit.ID(situationID)).
		WithEnvironment().
		WithObservations()
	situation, queryErr := querySituation.Only(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query situation: %w", queryErr)
	}
	refs := make([]rez.SituationObservationRef, len(situation.Edges.Observations))
	for i, observation := range situation.Edges.Observations {
		refs[i] = observation.Ref()
	}
	scopes, scopesErr := s.situations.LoadObservationScopes(ctx, refs)
	if scopesErr != nil {
		return nil, fmt.Errorf("load observation scopes: %w", scopesErr)
	}

	var members []situations.RuntimeEntity
	for _, member := range situations.RuntimeEntities(scopes) {
		entity := member.Entity
		if entity != nil && knowledgegraph.IsService(entity.Category, entity.Kind) {
			members = append(members, member)
		}
	}
	slices.SortFunc(members, func(a, b situations.RuntimeEntity) int {
		if a.Matching != b.Matching {
			if a.Matching {
				return -1
			}
			return 1
		}
		nameA, nameB := a.Entity.State.DisplayName, b.Entity.State.DisplayName
		return cmp.Or(strings.Compare(nameA, nameB), strings.Compare(a.Entity.ID.String(), b.Entity.ID.String()))
	})

	loaded := &briefSituation{situation: situation, refs: refs, scopes: scopes, total: len(members)}
	for _, member := range members[:min(len(members), maxBriefServices)] {
		loaded.services = append(loaded.services, member.Entity)
	}
	return loaded, nil
}

// loadEnvironmentScopes loads the situation's observation envelopes, the segments each service was observed in
// and the environment's segment tree.
func (s *SituationBriefService) loadEnvironmentScopes(ctx context.Context, loaded *briefSituation) error {
	envelopes, envelopesErr := s.situations.LoadObservationEnvelopes(ctx, loaded.refs)
	if envelopesErr != nil {
		return fmt.Errorf("load observation envelopes: %w", envelopesErr)
	}
	loaded.envelopes = envelopes
	loaded.observedSegments = situations.ObservedSegments(loaded.scopes, envelopes)
	tree, treeErr := newSegmentTrees(s.db).get(ctx, loaded.situation.EnvironmentID)
	if treeErr != nil {
		return treeErr
	}
	loaded.tree = tree
	return nil
}

func (s *SituationBriefService) ListBriefServices(ctx context.Context, situationID uuid.UUID) ([]*ent.KnowledgeEntity, error) {
	loaded, loadErr := s.loadSituation(ctx, situationID)
	if loadErr != nil {
		return nil, loadErr
	}
	return loaded.services, nil
}

func (s *SituationBriefService) ListBriefSegments(ctx context.Context, situationID uuid.UUID) ([]rez.EnvironmentScopeSegment, error) {
	return situationSegments{db: s.db, situations: s.situations}.list(ctx, situationID)
}

// situationSegments lists the segments a situation's observations stated, as its brief shows them.
type situationSegments struct {
	db         rez.Database
	situations rez.SituationService
}

func (l situationSegments) list(ctx context.Context, situationID uuid.UUID) ([]rez.EnvironmentScopeSegment, error) {
	querySituation := l.db.Client(ctx).Situation.Query().
		Where(sit.ID(situationID)).
		WithObservations()
	situation, queryErr := querySituation.Only(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query situation: %w", queryErr)
	}
	refs := make([]rez.SituationObservationRef, len(situation.Edges.Observations))
	for i, observation := range situation.Edges.Observations {
		refs[i] = observation.Ref()
	}
	envelopes, envelopesErr := l.situations.LoadObservationEnvelopes(ctx, refs)
	if envelopesErr != nil {
		return nil, fmt.Errorf("load observation envelopes: %w", envelopesErr)
	}
	tree, treeErr := newSegmentTrees(l.db).get(ctx, situation.EnvironmentID)
	if treeErr != nil {
		return nil, treeErr
	}
	return l.fromEnvelopes(tree, envelopes), nil
}

// fromEnvelopes are the distinct segments the observations stated, sorted by path.
func (l situationSegments) fromEnvelopes(tree *environments.SegmentTree, envelopes map[rez.SituationObservationRef]rez.SituationObservationEnvelope) []rez.EnvironmentScopeSegment {
	ids := mapset.NewThreadUnsafeSet[uuid.UUID]()
	for _, envelope := range envelopes {
		if envelope.EnvironmentSegmentID != nil {
			ids.Add(*envelope.EnvironmentSegmentID)
		}
	}
	segments := make([]rez.EnvironmentScopeSegment, 0, ids.Cardinality())
	for id := range ids.Iter() {
		segments = append(segments, *tree.Segment(&id))
	}
	slices.SortFunc(segments, func(a, b rez.EnvironmentScopeSegment) int {
		return cmp.Or(strings.Compare(environments.PathLabel(a.Path), environments.PathLabel(b.Path)), strings.Compare(a.ID.String(), b.ID.String()))
	})
	return segments
}

func (s *SituationBriefService) GetSituationBrief(ctx context.Context, situationID uuid.UUID) (*rez.SituationBrief, error) {
	loaded, loadErr := s.loadSituation(ctx, situationID)
	if loadErr != nil {
		return nil, loadErr
	}
	if scopeErr := s.loadEnvironmentScopes(ctx, loaded); scopeErr != nil {
		return nil, scopeErr
	}
	sources := integrations.LoadSources(ctx, s.integrations)

	serviceIDs := make([]uuid.UUID, len(loaded.services))
	for index, service := range loaded.services {
		serviceIDs[index] = service.ID
	}
	matches, matchesErr := s.proposals.ListUnconfirmedMatches(ctx, serviceIDs)
	if matchesErr != nil {
		return nil, fmt.Errorf("list unconfirmed matches: %w", matchesErr)
	}

	var metricSources []rez.SituationObservationEnvelope
	for _, newest := range situations.NewestBySource(loaded.envelopes) {
		if newest.HasMetric {
			metricSources = append(metricSources, newest)
		}
	}
	withoutExpression, expressionErr := s.listSourcesWithoutExpression(ctx, metricSources)
	if expressionErr != nil {
		return nil, expressionErr
	}

	brief := &rez.SituationBrief{
		Services:    make([]rez.BriefService, len(loaded.services)),
		Environment: loaded.situation.Edges.Environment,
		Segments:    situationSegments{}.fromEnvelopes(loaded.tree, loaded.envelopes),
		Unseen:      s.unseen(sources, loaded, len(metricSources) > 0, withoutExpression),
	}
	for index, service := range loaded.services {
		brief.Services[index] = rez.BriefService{Entity: service, UnconfirmedMatches: matches[service.ID]}
	}

	brief.Changes = *s.listChanges(ctx, loaded, sources.Changes)
	return brief, nil
}

// changesWindow is the brief's two changes lookups: before the situation opened, and after it.
type changesWindow struct {
	start, openedAt, afterStart, end time.Time
	// afterStartMoved is set when the later lookup's start was moved to stay within the changes lookup's limit.
	afterStartMoved bool
}

func (s *SituationBriefService) changesWindow(situation *ent.Situation) changesWindow {
	window := changesWindow{
		start:      situation.OpenedAt.Add(-briefChangesLeadIn),
		openedAt:   situation.OpenedAt,
		afterStart: situation.OpenedAt.Add(briefChangesAfterOpenedStart),
		end:        s.clock.Now(),
	}
	if situation.ClosedAt != nil {
		window.end = *situation.ClosedAt
	}
	if earliest := window.end.Add(-rez.MaxServiceChangesWindow); window.afterStart.Before(earliest) {
		window.afterStart = earliest
		window.afterStartMoved = true
	}
	return window
}

// hasAfter is whether the lookup after opening has a window at all.
func (w changesWindow) hasAfter() bool {
	return w.end.After(w.afterStart)
}

// listChanges looks up each service's changes. A service whose lookup fails says so, and the others are kept.
func (s *SituationBriefService) listChanges(ctx context.Context, loaded *briefSituation, deployments rezai.SourceAvailability) *rez.SituationBriefChanges {
	window := s.changesWindow(loaded.situation)
	changes := &rez.SituationBriefChanges{
		Available:         deployments.Available,
		UnavailableReason: deployments.Reason,
		Start:             window.start,
		OpenedAt:          window.openedAt,
		End:               window.end,
		Services:          make([]rez.SituationBriefServiceChanges, 0, len(loaded.services)),
	}
	if !deployments.Available {
		return changes
	}
	for _, service := range loaded.services {
		serviceChanges, listErr := s.listServiceChanges(ctx, service, loaded.envScope(service.ID), window)
		if listErr != nil {
			slog.ErrorContext(ctx, "list service changes for situation brief", "service_entity_id", service.ID, "error", listErr)
			serviceChanges = &rez.SituationBriefServiceChanges{
				ServiceEntityID:   service.ID,
				UnavailableReason: "This service's deployments could not be loaded.",
			}
		}
		changes.Services = append(changes.Services, *serviceChanges)
	}
	return changes
}

// listServiceChanges looks up the service's deployments before and after the situation opened separately, so
// later deployments cannot push out the ones before it. Each lookup ranks by the relation to the service's
// environment scope before it limits.
func (s *SituationBriefService) listServiceChanges(ctx context.Context, service *ent.KnowledgeEntity, envScope rez.EnvironmentScope, window changesWindow) (*rez.SituationBriefServiceChanges, error) {
	before := rez.ListServiceChangesParams{
		ServiceEntityID:  service.ID,
		Start:            window.start,
		End:              window.openedAt,
		EnvironmentScope: &envScope,
	}
	listedBefore, beforeErr := s.changePoints.ListServiceChanges(ctx, before)
	if beforeErr != nil {
		return nil, fmt.Errorf("list changes before opening: %w", beforeErr)
	}

	listedAfter := &rez.ServiceChanges{}
	if window.hasAfter() {
		after := rez.ListServiceChangesParams{
			ServiceEntityID:  service.ID,
			Start:            window.afterStart,
			End:              window.end,
			EnvironmentScope: &envScope,
		}
		var afterErr error
		listedAfter, afterErr = s.changePoints.ListServiceChanges(ctx, after)
		if afterErr != nil {
			return nil, fmt.Errorf("list changes after opening: %w", afterErr)
		}
	}

	serviceChanges := &rez.SituationBriefServiceChanges{
		ServiceEntityID:   service.ID,
		Deployments:       slices.Concat(s.briefDeployments(listedAfter.Deployments, true), s.briefDeployments(listedBefore.Deployments, false)),
		OtherEnvironments: slices.Concat(s.briefDeployments(listedAfter.OtherEnvironments, true), s.briefDeployments(listedBefore.OtherEnvironments, false)),
	}
	// Both lookups state their limits alike, so each names its window.
	for _, limit := range listedAfter.Limits {
		serviceChanges.Limits = append(serviceChanges.Limits, "after the situation opened: "+limit)
	}
	for _, limit := range listedBefore.Limits {
		serviceChanges.Limits = append(serviceChanges.Limits, "before the situation opened: "+limit)
	}
	// Each lookup is ranked, after opening first; the stable sort keeps that order within each relation.
	slices.SortStableFunc(serviceChanges.Deployments, func(a, b rez.ServiceDeployment) int {
		return cmp.Compare(environments.EnvironmentScopeRelationRank(a.Relation), environments.EnvironmentScopeRelationRank(b.Relation))
	})
	if window.afterStartMoved && window.hasAfter() {
		limit := fmt.Sprintf("deployments after the situation opened are listed from %s, 7 days before its end", window.afterStart.UTC().Format(time.RFC3339))
		serviceChanges.Limits = append(serviceChanges.Limits, limit)
	}
	return serviceChanges, nil
}

func (s *SituationBriefService) briefDeployments(deployments []rez.ServiceDeployment, afterOpened bool) []rez.ServiceDeployment {
	briefed := make([]rez.ServiceDeployment, len(deployments))
	for index, deployment := range deployments {
		briefed[index] = s.briefDeployment(deployment, afterOpened)
	}
	return briefed
}

func (s *SituationBriefService) briefDeployment(deployment rez.ServiceDeployment, afterOpened bool) rez.ServiceDeployment {
	deployment.AfterOpened = afterOpened
	if deployment.RepositoryEntityID == nil {
		deployment.MergedChangesUnlinked = rez.SituationBriefUnlinkedNoRepository
	} else if !deployment.RepositorySeenByCodeForge {
		deployment.MergedChangesUnlinked = rez.SituationBriefUnlinkedRepositoryNotForge
	}
	return deployment
}

// listSourcesWithoutExpression returns the titles of the sources whose metric, read from each one's newest
// observation as read_signal_metric reads it, states no expression, by title.
func (s *SituationBriefService) listSourcesWithoutExpression(ctx context.Context, newest []rez.SituationObservationEnvelope) ([]string, error) {
	var titles []string
	for _, observation := range newest {
		metric, metricErr := s.situations.ReadObservationMetric(ctx, observation.Ref)
		if metricErr != nil {
			return nil, fmt.Errorf("read observation metric: %w", metricErr)
		}
		if metric.Expression == "" {
			titles = append(titles, observation.Title)
		}
	}
	slices.Sort(titles)
	return titles, nil
}

func (s *SituationBriefService) unseen(sources integrations.Sources, loaded *briefSituation, readsMetrics bool, withoutExpression []string) []rez.SituationBriefUnseen {
	var unseen []rez.SituationBriefUnseen
	if !sources.Logs.Available {
		unseen = append(unseen, rez.SituationBriefUnseen{
			Kind: rez.SituationBriefUnseenSourceUnavailable,
			Text: fmt.Sprintf("Logs cannot be read: %s.", sources.Logs.Reason),
		})
	}
	if !sources.Metrics.Available {
		unseen = append(unseen, rez.SituationBriefUnseen{
			Kind: rez.SituationBriefUnseenSourceUnavailable,
			Text: fmt.Sprintf("Metrics cannot be read: %s.", sources.Metrics.Reason),
		})
	}
	if !sources.Changes.Available {
		unseen = append(unseen, rez.SituationBriefUnseen{
			Kind: rez.SituationBriefUnseenSourceUnavailable,
			Text: fmt.Sprintf("Deployments cannot be read: %s.", sources.Changes.Reason),
		})
	}
	switch sources.CodeChanges.State {
	case rezai.SourceUnavailable:
		unseen = append(unseen, rez.SituationBriefUnseen{
			Kind: rez.SituationBriefUnseenSourceUnavailable,
			Text: "No code forge is connected, so merged changes are not linked.",
		})
	case rezai.SourceUnknown:
		unseen = append(unseen, rez.SituationBriefUnseen{
			Kind: rez.SituationBriefUnseenSourceUnavailable,
			Text: fmt.Sprintf("Merged changes may not be linked: %s.", sources.CodeChanges.Reason),
		})
	}
	if loaded.total > len(loaded.services) {
		unseen = append(unseen, rez.SituationBriefUnseen{
			Kind: rez.SituationBriefUnseenServicesCut,
			Text: fmt.Sprintf("This situation involves %d services; the brief covers the first %d.", loaded.total, len(loaded.services)),
		})
	}
	// Without a metrics source no query is run, which the unavailable source already says.
	if sources.Metrics.Available && len(withoutExpression) > 0 {
		unseen = append(unseen, rez.SituationBriefUnseen{
			Kind: rez.SituationBriefUnseenNotRead,
			Text: "These alerts' notifications include no query Rezible can run: " + strings.Join(withoutExpression, ", ") + ".",
		})
	}
	notRead := "Rezible does not read traces."
	if sources.Metrics.Available && readsMetrics {
		notRead = "Rezible reads only each alert's own metric, not other metrics or traces."
	} else if sources.Metrics.Available {
		notRead = "Rezible does not read metrics or traces."
	}
	unseen = append(unseen, rez.SituationBriefUnseen{
		Kind: rez.SituationBriefUnseenNotRead,
		Text: notRead,
	})
	return unseen
}

func (s *SituationBriefService) LatestDeploymentBefore(ctx context.Context, situationID uuid.UUID) (*rez.ServiceDeployment, error) {
	loaded, loadErr := s.loadSituation(ctx, situationID)
	if loadErr != nil {
		return nil, loadErr
	}
	if scopeErr := s.loadEnvironmentScopes(ctx, loaded); scopeErr != nil {
		return nil, scopeErr
	}
	window := s.changesWindow(loaded.situation)

	var latest *noticeDeployment
	for _, service := range loaded.services {
		candidate, candidateErr := s.latestServiceDeploymentBefore(ctx, loaded.tree, service, loaded.envScope(service.ID), window)
		if candidateErr != nil {
			return nil, fmt.Errorf("deployment of service %s: %w", service.ID, candidateErr)
		}
		if candidate != nil && (latest == nil || candidate.before(latest)) {
			latest = candidate
		}
	}
	if latest == nil {
		return nil, nil
	}
	return latest.deployment, nil
}

// noticeDeployment is a deployment the notice may show, with its change point to order ties by.
type noticeDeployment struct {
	deployment    *rez.ServiceDeployment
	changePointID uuid.UUID
}

// before is whether the notice prefers d to other: the closer relation, then the newer, then the lower change
// point ID, as ListChangePoints orders them.
func (d *noticeDeployment) before(other *noticeDeployment) bool {
	return cmp.Or(
		cmp.Compare(environments.EnvironmentScopeRelationRank(d.deployment.Relation), environments.EnvironmentScopeRelationRank(other.deployment.Relation)),
		other.deployment.DeployedAt.Compare(d.deployment.DeployedAt),
		strings.Compare(d.changePointID.String(), other.changePointID.String()),
	) < 0
}

// latestServiceDeploymentBefore returns the service's newest deployment before the situation opened in the
// situation's environment, or nil. When no observation of the service stated a segment, that is the newest in the
// environment. Otherwise it is the newest EnvironmentScopeSame one, or else the newest that may overlap; a
// deployment to another segment is never the notice's.
func (s *SituationBriefService) latestServiceDeploymentBefore(ctx context.Context, tree *environments.SegmentTree, service *ent.KnowledgeEntity, envScope rez.EnvironmentScope, window changesWindow) (*noticeDeployment, error) {
	params := rez.ListChangePointsParams{
		EntityID:      service.ID,
		Roles:         []string{projections.RoleChangedSubject},
		Kind:          projections.KindDeployment,
		From:          window.start,
		FromInclusive: true,
		To:            window.openedAt,
		ToInclusive:   true,
		EnvironmentID: &envScope.EnvironmentID,
		Limit:         1,
	}
	if !slices.Equal(envScope.SegmentIDs, []uuid.UUID{uuid.Nil}) && len(envScope.SegmentIDs) > 0 {
		for _, filter := range tree.Filters(envScope) {
			if filter.Relation == rez.EnvironmentScopeSame || filter.Relation == rez.EnvironmentScopeMayOverlap {
				params.RankedSegments = append(params.RankedSegments, filter.Segments)
			}
		}
		if len(params.RankedSegments) == 0 {
			return nil, nil
		}
	}
	deployments, listErr := s.changePoints.ListChangePoints(ctx, params)
	if listErr != nil {
		return nil, fmt.Errorf("list deployments: %w", listErr)
	}
	if len(deployments.ChangePoints) == 0 {
		return nil, nil
	}
	listed := deployments.ChangePoints[0]
	deployment := listed.ChangePoint
	details := deployment.Edges.DeploymentDetails
	if details == nil {
		return nil, fmt.Errorf("deployment %s has no details", deployment.ID)
	}
	latest := &rez.ServiceDeployment{
		Deployment: listed,
		Service:    service,
		DeployedAt: deployment.OccurredAt,
		Segment:    tree.Segment(deployment.EnvironmentSegmentID),
		Relation:   tree.Relate(envScope, envScope.EnvironmentID, deployment.EnvironmentSegmentID),
		Status:     string(details.RolloutStatus),
	}
	if details.VersionLabel != nil {
		latest.Version = *details.VersionLabel
	}
	if details.RevisionSha != nil {
		latest.Sha = *details.RevisionSha
	}
	return &noticeDeployment{deployment: latest, changePointID: deployment.ID}, nil
}

// GetSituationSummary is the situation's brief with its investigation's latest outputs, the actions recorded on
// it, the merged proposals of its brief's deployments and the learnings drawn from it.
func (s *SituationBriefService) GetSituationSummary(ctx context.Context, situationID uuid.UUID) (*rez.SituationSummary, error) {
	situation, situationErr := s.db.Client(ctx).Situation.Query().
		Where(sit.ID(situationID)).
		WithEnvironment().
		Only(ctx)
	if situationErr != nil {
		return nil, fmt.Errorf("get situation: %w", situationErr)
	}
	summary := &rez.SituationSummary{Situation: situation}
	brief, briefErr := s.GetSituationBrief(ctx, situation.ID)
	if briefErr != nil {
		return nil, fmt.Errorf("get situation brief: %w", briefErr)
	}
	summary.Brief = brief

	if situation.InvestigationID != nil {
		reportParams := rez.GetInvestigationReportParams{
			InvestigationID: *situation.InvestigationID,
			Selection:       rez.InvestigationReportSelectionCompleted,
		}
		report, reportErr := s.investigations.GetInvestigationReport(ctx, reportParams)
		if reportErr != nil {
			return nil, fmt.Errorf("get investigation report: %w", reportErr)
		}
		summary.Report = report
		findingsParams := rez.ListInvestigationFindingsParams{
			ListParams:      ent.ListParams{PageSize: 20},
			InvestigationID: *situation.InvestigationID,
		}
		findings, findingsErr := s.investigations.ListInvestigationFindings(ctx, findingsParams)
		if findingsErr != nil {
			return nil, fmt.Errorf("list investigation findings: %w", findingsErr)
		}
		summary.Findings = findings.Data
	}

	actions, actionsErr := s.situations.ListSituationActions(ctx, situation.ID)
	if actionsErr != nil {
		return nil, fmt.Errorf("list situation actions: %w", actionsErr)
	}
	summary.Actions = actions

	revisions, revisionsErr := s.listBriefProposalRevisions(ctx, brief)
	if revisionsErr != nil {
		return nil, revisionsErr
	}
	summary.Proposals = revisions

	learningsParams := rez.ListOperationalLearningsParams{
		ListParams:  ent.ListParams{PageSize: rezai.MaxRecalledLearnings},
		SituationID: &situation.ID,
		Statuses:    []ol.Status{ol.StatusActive},
	}
	learnings, learningsErr := s.learnings.ListOperationalLearnings(ctx, learningsParams)
	if learningsErr != nil {
		return nil, fmt.Errorf("list situation learnings: %w", learningsErr)
	}
	summary.Learnings = learnings.Data
	return summary, nil
}

// listBriefProposalRevisions lists the latest revision of each merged proposal linked to the brief's
// deployments, with its proposal, in the brief's order.
func (s *SituationBriefService) listBriefProposalRevisions(ctx context.Context, brief *rez.SituationBrief) ([]*ent.ChangeProposalRevision, error) {
	var proposalIDs []uuid.UUID
	seen := mapset.NewThreadUnsafeSet[uuid.UUID]()
	for _, service := range brief.Changes.Services {
		for _, deployments := range [][]rez.ServiceDeployment{service.Deployments, service.OtherEnvironments} {
			for _, deployment := range deployments {
				for _, merged := range deployment.MergedChanges {
					if seen.Add(merged.Proposal.ID) {
						proposalIDs = append(proposalIDs, merged.Proposal.ID)
					}
				}
			}
		}
	}
	if len(proposalIDs) == 0 {
		return nil, nil
	}
	queryRevisions := s.db.Client(ctx).ChangeProposalRevision.Query().
		Where(cprev.ChangeProposalIDIn(proposalIDs...)).
		WithChangeProposal().
		Order(ent.Asc(cprev.FieldRecordedAt), ent.Asc(cprev.FieldID))
	revisions, queryErr := queryRevisions.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("list proposal revisions: %w", queryErr)
	}
	latest := make(map[uuid.UUID]*ent.ChangeProposalRevision, len(proposalIDs))
	for _, revision := range revisions {
		latest[revision.ChangeProposalID] = revision
	}
	listed := make([]*ent.ChangeProposalRevision, 0, len(latest))
	for _, id := range proposalIDs {
		if revision, found := latest[id]; found {
			listed = append(listed, revision)
		}
	}
	return listed, nil
}

func (s *SituationBriefService) ResolveSituation(ctx context.Context, ref string) (uuid.UUID, error) {
	situation, resolveErr := s.resolveSituation(ctx, strings.TrimSpace(ref))
	if resolveErr != nil {
		return uuid.Nil, resolveErr
	}
	return situation.ID, nil
}

// resolveSituation finds the situation the ref names: its ID or reference, or else a service whose newest
// unclosed unmerged situation, or newest unmerged situation, it is.
func (s *SituationBriefService) resolveSituation(ctx context.Context, ref string) (*ent.Situation, error) {
	client := s.db.Client(ctx)
	if number, isReference := ent.ParseSituationReference(ref); isReference {
		return s.getSituation(ctx, client.Situation.Query().Where(sit.Number(number)), ref)
	}
	if id, parseErr := uuid.Parse(ref); parseErr == nil {
		exists, existsErr := client.Situation.Query().Where(sit.ID(id)).Exist(ctx)
		if existsErr != nil {
			return nil, fmt.Errorf("look up situation: %w", existsErr)
		}
		if exists {
			return s.getSituation(ctx, client.Situation.Query().Where(sit.ID(id)), ref)
		}
	}
	service, serviceErr := s.knowledge.ResolveService(ctx, ref)
	if serviceErr != nil {
		return nil, serviceErr
	}
	newest := client.Situation.Query().
		Where(
			sit.MergedIntoIDIsNil(),
			sit.HasObservationsWith(s.situations.ObservesEntities(service.ID)),
		).
		Order(sit.ByClosedAt(sql.OrderNullsFirst(), sql.OrderDesc()), ent.Desc(sit.FieldOpenedAt), ent.Desc(sit.FieldID)).
		Limit(1)
	return s.getSituation(ctx, newest, ref)
}

func (s *SituationBriefService) getSituation(ctx context.Context, query *ent.SituationQuery, ref string) (*ent.Situation, error) {
	situation, queryErr := query.WithEnvironment().First(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, errs.New(errs.CodeNotFound, "no situation matches "+ref)
		}
		return nil, fmt.Errorf("get situation: %w", queryErr)
	}
	return situation, nil
}
