package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cl "github.com/rezible/rezible/ent/changelink"
	cp "github.com/rezible/rezible/ent/changepoint"
	cprop "github.com/rezible/rezible/ent/changeproposal"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
)

// DeploymentAttributionService attributes merged proposals to the deployments that include them, as ChangeLink
// rows. It runs the attribution jobs the change point and change proposal services schedule.
type DeploymentAttributionService struct {
	db           rez.Database
	msgs         rez.MessageQueue
	integrations rez.InstalledIntegrationGetter
	// points reads deployment histories as recording them does.
	points *ChangePointService
}

func NewDeploymentAttributionService(db rez.Database, msgs rez.MessageQueue, installed rez.InstalledIntegrationGetter, points *ChangePointService) *DeploymentAttributionService {
	return &DeploymentAttributionService{db: db, msgs: msgs, integrations: installed, points: points}
}

func (s *DeploymentAttributionService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorkerFunc(func(ctx context.Context, args jobs.AttributeDeploymentChanges) error {
			return s.AttributeDeploymentChanges(ctx, args.ChangePointID)
		}),
	}
}

// proposalLink is a merged proposal a deployment includes, and how it was matched.
type proposalLink struct {
	proposalID uuid.UUID
	method     cl.MatchMethod
}

// deploymentAttribution is a deployment's linked proposals, how completely they were attributed, and the
// deployment it reverts.
type deploymentAttribution struct {
	links    []proposalLink
	coverage *dcd.LinkageCoverage
	reverts  *uuid.UUID
	// rollbackKey is the comparedRange of a rollback a comparison showed, to keep it without comparing again.
	rollbackKey *string
}

// attributionInputs is what of the database a deployment's attribution is computed from, besides the merged
// proposals: the deployment, the reverted deployment its history shows, and its previous succeeded deployment.
type attributionInputs struct {
	state         deploymentState
	historyRevert *uuid.UUID
	previousID    *uuid.UUID
	previousAt    time.Time
	previousSha   string
	// comparedRollbackKey is the range a comparison last showed reversed, as recorded on the deployment.
	comparedRollbackKey string
}

func (a *attributionInputs) equal(b *attributionInputs) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return a.state.pointID == b.state.pointID &&
		a.state.history.environmentID == b.state.history.environmentID &&
		reflect.DeepEqual(a.state.history.segmentID, b.state.history.segmentID) &&
		a.state.history.serviceID == b.state.history.serviceID &&
		reflect.DeepEqual(a.state.history.repositoryID, b.state.history.repositoryID) &&
		a.state.position.id == b.state.position.id &&
		a.state.position.occurredAt.Equal(b.state.position.occurredAt) &&
		a.state.sha == b.state.sha &&
		reflect.DeepEqual(a.historyRevert, b.historyRevert) &&
		reflect.DeepEqual(a.previousID, b.previousID) &&
		a.previousAt.Equal(b.previousAt) &&
		a.previousSha == b.previousSha &&
		a.comparedRollbackKey == b.comparedRollbackKey
}

// comparedRange identifies what a comparison of the deployment's range compares: its repository, its previous
// succeeded deployment, and both revisions.
func (a *attributionInputs) comparedRange() string {
	return fmt.Sprintf("%s/%s/%s..%s", *a.state.history.repositoryID, *a.previousID, a.previousSha, a.state.sha)
}

// knownRollback reports whether a comparison already showed the deployment's current range reversed. A reversed
// range stays reversed, so it is not compared again: losing access to the comparison later cannot turn the
// rollback into forward links. Another predecessor, repository or revision is another range.
func (a *attributionInputs) knownRollback() bool {
	return a.comparesRange() && a.comparedRollbackKey == a.comparedRange()
}

// comparesRange reports whether the attribution compares the previous succeeded deployment's revision with the
// deployment's.
func (a *attributionInputs) comparesRange() bool {
	return a.state.history.repositoryID != nil && a.historyRevert == nil && a.previousID != nil &&
		a.state.sha != "" && a.previousSha != "" && a.state.sha != a.previousSha
}

// errAttributionInputsChanged is a deployment whose inputs changed between its comparison and writing its
// attribution.
var errAttributionInputsChanged = errors.New("deployment attribution inputs changed")

// attributionAttempts is how many times one job reads, compares and writes before leaving a deployment whose
// inputs keep changing to its retry.
const attributionAttempts = 3

// AttributeDeploymentChanges replaces the deployment's ChangeLink rows with the merged proposals its rollout
// includes, matched by comparing its revision with the previous succeeded deployment's, and records the linkage
// coverage and, for a reversed range, the reverted deployment in its details. Proposals of a rollback are never
// linked.
//
// The comparison calls the provider, so it runs before the transaction that writes its result. That transaction
// holds the deployment's history lock, which recording a deployment of the history also takes, reads the inputs
// again, and starts over when they changed since the comparison. The merged proposals are matched under the lock,
// so an attribution writes the proposals current when it commits, whichever order attributions of one deployment
// run in.
func (s *DeploymentAttributionService) AttributeDeploymentChanges(ctx context.Context, changePointID uuid.UUID) error {
	for range attributionAttempts {
		attributeErr := s.attributeOnce(ctx, changePointID)
		if !errors.Is(attributeErr, errAttributionInputsChanged) {
			return attributeErr
		}
	}
	return fmt.Errorf("attribute deployment %s: %w", changePointID, errAttributionInputsChanged)
}

func (s *DeploymentAttributionService) attributeOnce(ctx context.Context, changePointID uuid.UUID) error {
	compared, inputsErr := s.readInputs(ctx, changePointID)
	if inputsErr != nil || compared == nil {
		return inputsErr
	}
	var comparison *integrations.RevisionComparison
	if compared.comparesRange() && !compared.knownRollback() {
		result, compareErr := s.compareRevisions(ctx, *compared.state.history.repositoryID, compared.previousSha, compared.state.sha)
		if compareErr != nil {
			return compareErr
		}
		comparison = result
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// The history lock orders this write with recording a deployment of the history (see
		// AttributeDeploymentChanges). No row represents the history, so it is an advisory lock; it is the only
		// lock taken here.
		if lockErr := s.db.AcquireTxLocks(ctx, deploymentHistoryLockNamespace, compared.state.history.lockKey()); lockErr != nil {
			return fmt.Errorf("lock deployment history: %w", lockErr)
		}
		current, currentErr := s.readInputs(ctx, changePointID)
		if currentErr != nil {
			return currentErr
		}
		if current == nil {
			return nil
		}
		if !current.equal(compared) {
			return errAttributionInputsChanged
		}
		attribution, attributeErr := s.attribution(ctx, current, comparison)
		if attributeErr != nil {
			return attributeErr
		}
		return s.writeAttribution(ctx, changePointID, attribution)
	})
}

// readInputs reads the deployment's attribution inputs, nil when it is not a recorded deployment.
func (s *DeploymentAttributionService) readInputs(ctx context.Context, changePointID uuid.UUID) (*attributionInputs, error) {
	queryPoint := s.db.Client(ctx).ChangePoint.Query().
		Where(cp.ID(changePointID), cp.Kind(projections.KindDeployment)).
		WithDeploymentDetails().
		WithInvolvement(func(q *ent.ChangePointInvolvementQuery) {
			q.WithSubjectAlias()
		})
	point, queryErr := queryPoint.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("load deployment: %w", queryErr)
	}
	state := s.points.recordedDeploymentState(point)
	if state == nil {
		return nil, nil
	}
	inputs := &attributionInputs{state: *state}
	historyRevert, revertErr := s.points.historyRevert(ctx, point, state.history)
	if revertErr != nil {
		return nil, revertErr
	}
	inputs.historyRevert = historyRevert
	if key := point.Edges.DeploymentDetails.ComparedRollbackKey; key != nil {
		inputs.comparedRollbackKey = *key
	}
	previous, previousErr := s.points.precedingDeployment(ctx, state.history, state.position, true)
	if previousErr != nil {
		return nil, fmt.Errorf("previous deployment: %w", previousErr)
	}
	if previous != nil {
		inputs.previousID, inputs.previousAt = &previous.ID, previous.OccurredAt
		if previous.Edges.DeploymentDetails.RevisionSha != nil {
			inputs.previousSha = *previous.Edges.DeploymentDetails.RevisionSha
		}
	}
	return inputs, nil
}

// writeAttribution replaces the deployment's links with the attribution's, and sets its coverage and reverted
// deployment.
func (s *DeploymentAttributionService) writeAttribution(ctx context.Context, changePointID uuid.UUID, attribution *deploymentAttribution) error {
	client := s.db.Client(ctx)
	deleteLinks := client.ChangeLink.Delete().Where(cl.ChangePointID(changePointID))
	if _, deleteErr := deleteLinks.Exec(ctx); deleteErr != nil {
		return fmt.Errorf("delete change links: %w", deleteErr)
	}
	if len(attribution.links) > 0 {
		createLinks := client.ChangeLink.MapCreateBulk(attribution.links, func(create *ent.ChangeLinkCreate, index int) {
			create.SetChangePointID(changePointID).
				SetChangeProposalID(attribution.links[index].proposalID).
				SetMatchMethod(attribution.links[index].method)
		})
		if createErr := createLinks.Exec(ctx); createErr != nil {
			return fmt.Errorf("create change links: %w", createErr)
		}
	}
	updateDetails := client.DeploymentChangeDetails.Update().
		Where(dcd.ChangePointID(changePointID))
	if attribution.coverage != nil {
		updateDetails.SetLinkageCoverage(*attribution.coverage)
	} else {
		updateDetails.ClearLinkageCoverage()
	}
	if attribution.rollbackKey != nil {
		updateDetails.SetComparedRollbackKey(*attribution.rollbackKey)
	} else {
		updateDetails.ClearComparedRollbackKey()
	}
	if attribution.reverts != nil {
		updateDetails.SetRevertsChangePointID(*attribution.reverts)
	} else {
		updateDetails.ClearRevertsChangePointID()
	}
	if updateErr := updateDetails.Exec(ctx); updateErr != nil {
		return fmt.Errorf("update deployment attribution: %w", updateErr)
	}
	if publishErr := s.msgs.Publish(ctx, rez.EventOnDeploymentAttributed{ChangePointID: changePointID}); publishErr != nil {
		return fmt.Errorf("publish deployment attributed: %w", publishErr)
	}
	return nil
}

// attribution matches the merged proposals of the deployment's repository its rollout includes: every merged
// proposal whose merge commit is between the previous succeeded deployment's revision and its own when the
// repository's installation compares them. Otherwise it links the exact match and the merges into the default
// branch since the previous deployment. A deployment its history shows reverting another, or whose range is
// reversed, is a rollback: it links none, and reverts its history's reverted deployment or, for a reversed range,
// the previous succeeded one. The comparison is nil when the range was not, or could not be, compared.
func (s *DeploymentAttributionService) attribution(ctx context.Context, inputs *attributionInputs, comparison *integrations.RevisionComparison) (*deploymentAttribution, error) {
	result := &deploymentAttribution{reverts: inputs.historyRevert}
	repository := inputs.state.history.repositoryID
	if repository == nil {
		return result, nil
	}
	repositoryID, sha := *repository, inputs.state.sha
	covered := func(coverage dcd.LinkageCoverage, links []proposalLink) (*deploymentAttribution, error) {
		result.links, result.coverage = links, &coverage
		return result, nil
	}
	if inputs.historyRevert != nil {
		return covered(dcd.LinkageCoverageRollback, nil)
	}
	if inputs.previousID == nil {
		exact, exactErr := s.exactProposalLinks(ctx, repositoryID, sha)
		if exactErr != nil {
			return nil, exactErr
		}
		return covered(dcd.LinkageCoveragePartialNoPreviousDeploy, exact)
	}
	window := mergeWindow{repositoryID: repositoryID, after: inputs.previousAt, until: inputs.state.position.occurredAt}
	fallback := func(coverage dcd.LinkageCoverage) (*deploymentAttribution, error) {
		links, fallbackErr := s.fallbackProposalLinks(ctx, window, sha)
		if fallbackErr != nil {
			return nil, fallbackErr
		}
		return covered(coverage, links)
	}
	if sha == "" || inputs.previousSha == "" {
		return fallback(dcd.LinkageCoveragePartialNoRevision)
	}
	if sha == inputs.previousSha {
		return covered(dcd.LinkageCoverageComplete, nil)
	}
	// A reversed range links nothing, and reverts the previous succeeded deployment.
	reversed := func() (*deploymentAttribution, error) {
		key := inputs.comparedRange()
		result.reverts, result.rollbackKey = inputs.previousID, &key
		return covered(dcd.LinkageCoverageRollback, nil)
	}
	if inputs.knownRollback() {
		return reversed()
	}
	if comparison == nil {
		return fallback(dcd.LinkageCoveragePartialUninstalled)
	}
	if comparison.Truncated {
		return fallback(dcd.LinkageCoveragePartialTruncated)
	}
	switch comparison.Status {
	case integrations.RevisionsBehind:
		return reversed()
	case integrations.RevisionsIdentical:
		return covered(dcd.LinkageCoverageComplete, nil)
	}
	if len(comparison.CommitShas) == 0 {
		return covered(dcd.LinkageCoverageComplete, nil)
	}
	queryInRange := s.db.Client(ctx).ChangeProposal.Query().
		Where(
			cprop.RepoEntityID(repositoryID),
			cprop.StateEQ(cprop.StateMerged),
			cprop.MergeCommitShaIn(comparison.CommitShas...),
		)
	inRange, rangeErr := queryInRange.IDs(ctx)
	if rangeErr != nil {
		return nil, fmt.Errorf("query proposals in range: %w", rangeErr)
	}
	links := make([]proposalLink, len(inRange))
	for index, proposalID := range inRange {
		links[index] = proposalLink{proposalID: proposalID, method: cl.MatchMethodCompareRange}
	}
	return covered(dcd.LinkageCoverageComplete, links)
}

// compareRevisions compares the repository's revisions through the oldest installation that reads one of its
// aliases, or returns nil when none does or the provider cannot compare them.
func (s *DeploymentAttributionService) compareRevisions(ctx context.Context, repositoryID uuid.UUID, base, head string) (*integrations.RevisionComparison, error) {
	queryAliases := s.db.Client(ctx).KnowledgeSubjectAlias.Query().
		Where(ksa.EntityID(repositoryID)).
		Order(ksa.ByID())
	aliases, aliasesErr := queryAliases.All(ctx)
	if aliasesErr != nil {
		return nil, fmt.Errorf("query repository aliases: %w", aliasesErr)
	}
	refs := make([]rez.ProviderResourceRef, len(aliases))
	for index, alias := range aliases {
		refs[index] = rez.ProviderResourceRef{
			Provider:          alias.Provider,
			ProviderNamespace: alias.ProviderNamespace,
			ResourceRef:       alias.ProviderResourceRef,
		}
	}
	reader, alias, lookupErr := integrations.LookupRepositoryReader(ctx, s.integrations, refs)
	if lookupErr != nil {
		return nil, fmt.Errorf("look up repository reader: %w", lookupErr)
	}
	if reader == nil {
		return nil, nil
	}
	params := integrations.CompareRevisionsParams{Repository: *alias, Base: base, Head: head}
	comparison, compareErr := reader.CompareRevisions(ctx, params)
	if errors.Is(compareErr, integrations.ErrRevisionsUnavailable) {
		slog.WarnContext(ctx, "revisions cannot be compared; attributing by merge window", "error", compareErr)
		return nil, nil
	}
	if compareErr != nil {
		return nil, fmt.Errorf("compare revisions: %w", compareErr)
	}
	return comparison, nil
}

// exactProposalLinks links the repository's merged proposals whose merge commit is the revision.
func (s *DeploymentAttributionService) exactProposalLinks(ctx context.Context, repositoryID uuid.UUID, sha string) ([]proposalLink, error) {
	if sha == "" {
		return nil, nil
	}
	queryExact := s.db.Client(ctx).ChangeProposal.Query().
		Where(
			cprop.RepoEntityID(repositoryID),
			cprop.StateEQ(cprop.StateMerged),
			cprop.MergeCommitSha(strings.ToLower(sha)),
		)
	exact, queryErr := queryExact.IDs(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query exact proposal matches: %w", queryErr)
	}
	links := make([]proposalLink, len(exact))
	for index, proposalID := range exact {
		links[index] = proposalLink{proposalID: proposalID, method: cl.MatchMethodExactSha}
	}
	return links, nil
}

// mergeWindow is the merges of a repository after one deployment, up to and including the next.
type mergeWindow struct {
	repositoryID uuid.UUID
	after, until time.Time
}

// fallbackProposalLinks links the exact match, then the proposals merged into the default branch in the window,
// at most integrations.MaxComparedCommits of them, most recent first.
func (s *DeploymentAttributionService) fallbackProposalLinks(ctx context.Context, window mergeWindow, sha string) ([]proposalLink, error) {
	links, exactErr := s.exactProposalLinks(ctx, window.repositoryID, sha)
	if exactErr != nil {
		return nil, exactErr
	}
	linked := mapset.NewSet[uuid.UUID]()
	for _, link := range links {
		linked.Add(link.proposalID)
	}
	queryWindow := s.db.Client(ctx).ChangeProposal.Query().
		Where(
			cprop.RepoEntityID(window.repositoryID),
			cprop.StateEQ(cprop.StateMerged),
			cprop.IntoDefaultBranch(true),
			cprop.MergedAtGT(window.after),
			cprop.MergedAtLTE(window.until),
		).
		Order(cprop.ByMergedAt(sql.OrderDesc()), cprop.ByID()).
		Limit(integrations.MaxComparedCommits)
	merged, queryErr := queryWindow.IDs(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query proposals merged since the previous deployment: %w", queryErr)
	}
	for _, proposalID := range merged {
		if linked.Add(proposalID) {
			links = append(links, proposalLink{proposalID: proposalID, method: cl.MatchMethodWindowFallback})
		}
	}
	return links, nil
}
