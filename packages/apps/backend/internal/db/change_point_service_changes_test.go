package db

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	cprop "github.com/rezible/rezible/ent/changeproposal"
	cprev "github.com/rezible/rezible/ent/changeproposalrevision"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/internal/db/eventprojection"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type ServiceChangesSuite struct {
	test.Suite
}

func TestServiceChanges(t *testing.T) {
	suite.Run(t, &ServiceChangesSuite{Suite: test.NewSuite()})
}

var changesTestStart = time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)

// changesAt is `minutes` after changesTestStart.
func changesAt(minutes int) time.Time {
	return changesTestStart.Add(time.Duration(minutes) * time.Minute)
}

type changesFixture struct {
	projection  *eventprojection.ProjectionService
	changes     *ChangePointService
	attribution *DeploymentAttributionService
	proposals   *ChangeProposalService
	clock       *test.Clock
	// comparer, when set, compares the revisions of every repository.
	comparer *stubRevisionComparer
	// pending are the deployments whose attribution was scheduled and has not run.
	pending []uuid.UUID
	// holdAttribution leaves scheduled attributions pending after a projection.
	holdAttribution bool
}

func (s *ServiceChangesSuite) newFixture(tdb rez.Database) *changesFixture {
	h := &changesFixture{}
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, discardedObservationNotices{}, mergingChangePoints(tdb))
	s.Require().NoError(knowledgeErr)

	knowledgeQuery, knowledgeQueryErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(knowledgeQueryErr)

	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	jobService.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
			for _, param := range params {
				h.pending = append(h.pending, param.Args.(jobs.AttributeDeploymentChanges).ChangePointID)
			}
			return nil, nil
		}).
		Maybe()
	clock := test.NewClock(changesTestStart)
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, clock, tdb, jobService, NewSituationObservationService(clock, jobService))
	s.Require().NoError(alertsErr)

	msgs := mocks.NewMockMessageQueue(s.T())
	msgs.EXPECT().
		Publish(mock.Anything, mock.Anything).
		Return(nil).
		Maybe()
	// Deployments are recorded at the database's time, which a proposal's merge is compared with.
	h.clock = test.NewClock(time.Now())
	proposals := NewChangeProposalService(tdb, h.clock, jobService)
	changePoints, changePointsErr := NewChangePointService(tdb, msgs, jobService, proposals)
	s.Require().NoError(changePointsErr)
	projection, projectionErr := eventprojection.NewProjectionService(tdb, knowledge, knowledgeQuery, nil, nil, alerts, changePoints, proposals)
	s.Require().NoError(projectionErr)

	h.projection, h.changes, h.proposals = projection, changePoints, proposals
	h.attribution = NewDeploymentAttributionService(tdb, msgs, stubComparers{h}, changePoints)
	return h
}

// stubComparers is the installations of a fixture: one comparing every repository, when the fixture has a
// comparer.
type stubComparers struct {
	h *changesFixture
}

func (g stubComparers) GetInstalledIntegration(context.Context, uuid.UUID) (rez.InstalledIntegration, error) {
	return nil, errs.ErrNotFound
}

func (g stubComparers) ListAllInstalled(context.Context, ...predicate.Integration) ([]rez.InstalledIntegration, error) {
	if g.h.comparer == nil {
		return nil, nil
	}
	return []rez.InstalledIntegration{g.h.comparer}, nil
}

// stubRevisionComparer is an installation reading every repository, which lists the commits between two
// revisions from ranges, by "base..head", or fails with the range's failure; any other range is empty and ahead.
// onCompare, when set, runs before each comparison, as the provider call it stands for. Its other reads are not
// implemented.
type stubRevisionComparer struct {
	integrations.RepositoryReader
	ranges    map[string]*integrations.RevisionComparison
	failures  map[string]error
	onCompare func(rangeName string)
	compared  []string
}

func (c *stubRevisionComparer) Integration() *ent.Integration {
	return &ent.Integration{ID: uuid.New()}
}

func (c *stubRevisionComparer) Config() rez.IntegrationInstallationConfig { return nil }

func (c *stubRevisionComparer) Capabilities() []string { return nil }

func (c *stubRevisionComparer) ReadsRepository(rez.ProviderResourceRef) bool { return true }

func (c *stubRevisionComparer) CompareRevisions(_ context.Context, params integrations.CompareRevisionsParams) (*integrations.RevisionComparison, error) {
	rangeName := params.Base + ".." + params.Head
	c.compared = append(c.compared, rangeName)
	if c.onCompare != nil {
		c.onCompare(rangeName)
	}
	if failure, failed := c.failures[rangeName]; failed {
		return nil, failure
	}
	if comparison, found := c.ranges[rangeName]; found {
		return comparison, nil
	}
	return &integrations.RevisionComparison{Status: integrations.RevisionsAhead}, nil
}

// project records a normalized event and projects it, as the provider event pipeline does.
func (s *ServiceChangesSuite) project(ctx context.Context, tdb rez.Database, h *changesFixture, event *ent.NormalizedEvent) {
	createEvent := tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider(event.Provider).
		SetProviderNamespace(event.ProviderNamespace).
		SetProviderResourceRef(event.ProviderResourceRef).
		SetProviderEventSource(event.ProviderEventSource).
		SetProviderEventRef(uuid.NewString()).
		SetKind(event.Kind).
		SetOccurredAt(event.OccurredAt).
		SetLastOccurredAt(event.OccurredAt).
		SetReceivedAt(event.OccurredAt).
		SetAttributes(event.Attributes)
	saved, saveErr := createEvent.Save(ctx)
	s.Require().NoError(saveErr)

	projector, ok := h.projection.GetEventProjectorFunc(saved)
	s.Require().True(ok)
	// The pipeline projects each event in a transaction.
	projectErr := tdb.WithTx(ctx, func(ctx context.Context, _ *ent.Client) error {
		_, projectorErr := projector(ctx, saved)
		return projectorErr
	})
	s.Require().NoError(projectErr)
	if !h.holdAttribution {
		s.runAttribution(ctx, h)
	}
}

// runAttribution runs the scheduled attributions, as their jobs do once the projection commits.
func (s *ServiceChangesSuite) runAttribution(ctx context.Context, h *changesFixture) {
	for len(h.pending) > 0 {
		pointID := h.pending[0]
		h.pending = h.pending[1:]
		s.Require().NoError(h.attribution.AttributeDeploymentChanges(ctx, pointID))
	}
}

// testDeployment is a deployment as the webhook integration's deployment preset reports it, resolved to the
// environment, production unless set, and the segment.
type testDeployment struct {
	id            string
	service       string
	environment   string
	environmentID uuid.UUID
	segmentID     *uuid.UUID
	status        string
	repository    string
	sha           string
	at            time.Time
}

// envScope is where the deployment resolved to.
func (s *ServiceChangesSuite) envScope(ctx context.Context, tdb rez.Database, d testDeployment) rez.EventEnvironmentScope {
	environmentID := d.environmentID
	if environmentID == uuid.Nil {
		environmentID = s.ProductionEnvironmentID(ctx, tdb)
	}
	return rez.EventEnvironmentScope{
		Resolved: &rez.ResolvedEnvironmentScope{
			EnvironmentID:        environmentID,
			EnvironmentSegmentID: d.segmentID,
			WatchMode:            environment.WatchModeWatched,
		},
	}
}

// stagingEnvironment creates a staging environment.
func (s *ServiceChangesSuite) stagingEnvironment(ctx context.Context, tdb rez.Database) uuid.UUID {
	createStaging := tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModeWatched)
	return createStaging.SaveX(ctx).ID
}

// deploy reports the deployment and returns its change point.
func (s *ServiceChangesSuite) deploy(ctx context.Context, tdb rez.Database, h *changesFixture, d testDeployment) *ent.ChangePoint {
	serviceName := projections.NormalizeString(d.service)
	environmentName := projections.NormalizeString(d.environment)
	attrs := projections.DeploymentEventAttributes{
		ExternalID: d.id,
		Status:     d.status,
		Service: &projections.EntityObservation{
			Ref: rez.ProviderResourceRef{
				Provider:          "webhook",
				ProviderNamespace: "webhook-installation",
				ResourceRef:       "service:" + serviceName,
			},
			Category:    kne.CategoryContainer,
			Kind:        "service",
			DisplayName: d.service,
			LinkingAttributes: projections.LinkingAttributes{
				projections.LinkingAttributeServiceName: serviceName,
			},
		},
		EnvironmentScope: s.envScope(ctx, tdb, d),
		Sha:              d.sha,
	}
	if d.repository != "" {
		attrs.Repository = &projections.EntityObservation{
			Ref: rez.ProviderResourceRef{
				Provider:          "webhook",
				ProviderNamespace: "webhook-installation",
				ResourceRef:       "repository:" + projections.NormalizeRepositoryFullName(d.repository),
			},
			Category:          kne.CategoryCode,
			Kind:              "repository",
			DisplayName:       d.repository,
			LinkingAttributes: projections.RepositoryLinkingAttributes(d.repository),
		}
	}
	if attrs.Finished() {
		attrs.FinishedAt = &d.at
	} else {
		attrs.StartedAt = &d.at
	}
	segment := ""
	if d.segmentID != nil {
		segment = d.segmentID.String()
	}
	event := &ent.NormalizedEvent{
		Provider:            "webhook",
		ProviderNamespace:   "webhook-installation",
		ProviderResourceRef: fmt.Sprintf("deployment:%s:%s:%s:%s", serviceName, environmentName, segment, d.id),
		ProviderEventSource: "deployments",
		Kind:                projections.KindDeployment,
		OccurredAt:          d.at,
	}
	event.Attributes = s.encode(attrs)

	s.project(ctx, tdb, h, event)
	query := tdb.Client(ctx).ChangePoint.Query().Where(cp.ProviderResourceRef(event.ProviderResourceRef))
	deployment, getErr := query.Only(ctx)
	s.Require().NoError(getErr)
	return deployment
}

// checkoutDeployment is a succeeded production deployment of checkout-api from acme/checkout.
func checkoutDeployment(id string, at time.Time) testDeployment {
	return testDeployment{
		id:          id,
		service:     "checkout-api",
		environment: "production",
		status:      projections.DeploymentStatusSucceeded,
		repository:  "acme/checkout",
		at:          at,
	}
}

// testMerge is a change GitHub reports merged into a repository, Acme/Checkout unless named, whose default
// branch is main.
type testMerge struct {
	repository string
	number     int
	baseRef    string
	// headSha is head<number> unless set.
	headSha string
	// open reports the proposal open at mergedAt instead of merged.
	open     bool
	sha      string
	mergedAt time.Time
	// files are the paths the proposal changes; filesTruncated reports them as only some of its files.
	files          []string
	filesTruncated bool
}

func (s *ServiceChangesSuite) merge(ctx context.Context, tdb rez.Database, h *changesFixture, m testMerge) {
	baseRef := m.baseRef
	if baseRef == "" {
		baseRef = "main"
	}
	sha := m.sha
	if sha == "" {
		sha = mergeSha(m.number)
	}
	repository := m.repository
	if repository == "" {
		repository = "Acme/Checkout"
	}
	repositoryRef := "repository:" + projections.NormalizeRepositoryFullName(repository)
	mergedAt := m.mergedAt
	headSha := m.headSha
	if headSha == "" {
		headSha = fmt.Sprintf("head%d", m.number)
	}
	attrs := projections.CodeChangeEventAttributes{
		Repository: projections.EntityObservation{
			Ref: rez.ProviderResourceRef{
				Provider:          "github",
				ProviderNamespace: "github-installation",
				ResourceRef:       repositoryRef,
			},
			Category:          kne.CategoryCode,
			Kind:              "repository",
			DisplayName:       repository,
			LinkingAttributes: projections.RepositoryLinkingAttributes(repository),
		},
		DisplayName: "Change " + strconv.Itoa(m.number),
		Proposal: &projections.CodeChangeProposal{
			Kind:              projections.ProposalKindPullRequest,
			State:             projections.ProposalStateMerged,
			Number:            m.number,
			Title:             "Change " + strconv.Itoa(m.number),
			BaseRef:           baseRef,
			BaseSha:           "base",
			HeadSha:           headSha,
			IntoDefaultBranch: baseRef == "main",
			MergeCommitSha:    sha,
			MergedAt:          &mergedAt,
			ChangedFiles:      schematypes.ChangedFilesSummary{TotalFiles: len(m.files), Truncated: m.filesTruncated},
		},
	}
	for _, path := range m.files {
		attrs.Proposal.ChangedFiles.Files = append(attrs.Proposal.ChangedFiles.Files, schematypes.ChangedFile{Path: path, Status: schematypes.ChangedFileModified})
	}
	if m.open {
		attrs.Proposal.State, attrs.Proposal.MergeCommitSha, attrs.Proposal.MergedAt = projections.ProposalStateOpen, "", nil
	}
	event := &ent.NormalizedEvent{
		Provider:            "github",
		ProviderNamespace:   "github-installation",
		ProviderResourceRef: fmt.Sprintf("change:%s:pr:%d", repositoryRef, m.number),
		ProviderEventSource: "pull_request_state",
		Kind:                projections.KindCodeChange,
		OccurredAt:          m.mergedAt,
	}
	event.Attributes = s.encode(attrs)

	s.project(ctx, tdb, h, event)
}

// mergeSha is the merge commit of a test merge that states none.
func mergeSha(number int) string {
	return fmt.Sprintf("%040d", number)
}

func (s *ServiceChangesSuite) encode(attrs any) []byte {
	encoded, encodeErr := projections.EncodeAttributes(attrs)
	s.Require().NoError(encodeErr)
	return encoded
}

// serviceEntityID is the entity the webhook installation's observation of a service resolves to.
func (s *ServiceChangesSuite) serviceEntityID(ctx context.Context, tdb rez.Database, service string) uuid.UUID {
	queryAlias := tdb.Client(ctx).KnowledgeSubjectAlias.Query().
		Where(
			ksa.Provider("webhook"),
			ksa.ProviderResourceRef("service:"+projections.NormalizeString(service)),
		)
	alias, queryErr := queryAlias.Only(ctx)
	s.Require().NoError(queryErr)
	return *alias.EntityID
}

func (s *ServiceChangesSuite) list(ctx context.Context, h *changesFixture, params rez.ListServiceChangesParams) *rez.ServiceChanges {
	changes, listErr := h.changes.ListServiceChanges(ctx, params)
	s.Require().NoError(listErr)
	return changes
}

// listedByID lists checkout-api's deployments in the hours around changesTestStart, by the ID they were reported
// with.
func (s *ServiceChangesSuite) listedByID(ctx context.Context, tdb rez.Database, h *changesFixture) map[string]rez.ServiceDeployment {
	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(-60),
		End:             changesAt(120),
	}
	byID := map[string]rez.ServiceDeployment{}
	for _, listed := range s.list(ctx, h, params).Deployments {
		ref := listed.Deployment.ChangePoint.ProviderResourceRef
		byID[ref[strings.LastIndex(ref, ":")+1:]] = listed
	}
	return byID
}

func deploymentIDs(changes *rez.ServiceChanges) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(changes.Deployments))
	for _, listed := range changes.Deployments {
		ids = append(ids, listed.Deployment.ChangePoint.ID)
	}
	return ids
}

// linkedNumbers lists a deployment's merged change numbers with how each was linked, in order.
func linkedNumbers(listed rez.ServiceDeployment) []string {
	linked := make([]string, 0, len(listed.MergedChanges))
	for _, change := range listed.MergedChanges {
		linked = append(linked, fmt.Sprintf("#%d %s", change.Proposal.Number, change.Link))
	}
	return linked
}

func (s *ServiceChangesSuite) TestWindowServiceAndEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	atStart := s.deploy(ctx, tdb, h, checkoutDeployment("at-start", changesAt(0)))
	failedDeployment := checkoutDeployment("production", changesAt(10))
	failedDeployment.status = projections.DeploymentStatusFailed
	production := s.deploy(ctx, tdb, h, failedDeployment)
	stagingID := s.stagingEnvironment(ctx, tdb)
	stagingDeployment := checkoutDeployment("staging", changesAt(20))
	stagingDeployment.environment = "staging"
	stagingDeployment.environmentID = stagingID
	stagingDeployment.status = projections.DeploymentStatusStarted
	staging := s.deploy(ctx, tdb, h, stagingDeployment)
	atEnd := s.deploy(ctx, tdb, h, checkoutDeployment("at-end", changesAt(60)))
	s.deploy(ctx, tdb, h, checkoutDeployment("before", changesAt(-1)))
	s.deploy(ctx, tdb, h, checkoutDeployment("after", changesAt(61)))
	paymentsDeployment := checkoutDeployment("payments", changesAt(30))
	paymentsDeployment.service = "payments-api"
	s.deploy(ctx, tdb, h, paymentsDeployment)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	everyEnvironment := s.list(ctx, h, params)
	s.Equal([]uuid.UUID{atEnd.ID, staging.ID, production.ID, atStart.ID}, deploymentIDs(everyEnvironment), "deployments of any status are listed")
	s.Empty(everyEnvironment.Limits)

	params.EnvironmentScope = &rez.EnvironmentScope{EnvironmentID: s.ProductionEnvironmentID(ctx, tdb)}
	productionOnly := s.list(ctx, h, params)
	s.Equal([]uuid.UUID{atEnd.ID, production.ID, atStart.ID}, deploymentIDs(productionOnly))
	s.Require().Len(productionOnly.OtherEnvironments, 1, "another environment's deployments are listed apart")
	s.Equal(staging.ID, productionOnly.OtherEnvironments[0].Deployment.ChangePoint.ID)
	s.Equal(rez.EnvironmentScopeDifferent, productionOnly.OtherEnvironments[0].Relation)
	s.Equal("Staging", productionOnly.OtherEnvironments[0].Deployment.ChangePoint.Edges.Environment.DisplayName)

	createMerged := tdb.Client(ctx).KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service").
		SetMergedIntoID(params.ServiceEntityID)
	params.ServiceEntityID = createMerged.SaveX(ctx).ID
	byMerged := s.list(ctx, h, params)
	s.Equal(deploymentIDs(productionOnly), deploymentIDs(byMerged), "a service merged into checkout lists checkout's changes")
}

func (s *ServiceChangesSuite) TestTiesOrderStably() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	first := s.deploy(ctx, tdb, h, checkoutDeployment("first", changesAt(10)))
	second := s.deploy(ctx, tdb, h, checkoutDeployment("second", changesAt(10)))
	expected := []uuid.UUID{first.ID, second.ID}
	if second.ID.String() < first.ID.String() {
		expected = []uuid.UUID{second.ID, first.ID}
	}

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	for range 3 {
		s.Equal(expected, deploymentIDs(s.list(ctx, h, params)))
	}
}

// coverage is the deployment's linkage coverage, or "" when it has none.
func coverage(listed rez.ServiceDeployment) string {
	if listed.LinkageCoverage == nil {
		return ""
	}
	return string(*listed.LinkageCoverage)
}

func (s *ServiceChangesSuite) TestFirstDeploymentLinksItsExactMatch() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	mergeCommit := "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392"

	s.merge(ctx, tdb, h, testMerge{number: 7, sha: mergeCommit, mergedAt: changesAt(-10)})
	s.merge(ctx, tdb, h, testMerge{number: 8, mergedAt: changesAt(-5)})
	s.merge(ctx, tdb, h, testMerge{repository: "Acme/Payments", number: 20, sha: mergeCommit, mergedAt: changesAt(-30 * 24 * 60)})
	deployment := checkoutDeployment("run-1", changesAt(10))
	deployment.sha = mergeCommit
	s.deploy(ctx, tdb, h, deployment)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.Equal("acme/checkout", listed.RepositoryName, "the latest observation names the repository")
	s.True(listed.RepositorySeenByCodeForge)
	s.Equal([]string{"#7 exact_sha"}, linkedNumbers(listed), "only the deployment's repository is matched, and nothing merged before it")
	s.Equal("partial_no_previous_deploy", coverage(listed))
	match := listed.MergedChanges[0]
	s.Equal("Change 7", match.Proposal.Title)
	s.True(changesAt(-10).Equal(*match.Proposal.MergedAt))
	cited := tdb.Client(ctx).KnowledgeEvidence.GetX(ctx, match.RepositoryEvidenceID)
	s.Equal(projections.AssertionChangeRepository, cited.Assertion, "the repository's evidence, to cite")
}

func (s *ServiceChangesSuite) TestCompareRangeLinksEveryBundledProposal() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{ranges: map[string]*integrations.RevisionComparison{
		"previous..head": {Status: integrations.RevisionsAhead, CommitShas: []string{mergeSha(1), "unmerged", mergeSha(2), mergeSha(3)}},
	}}

	for number := 1; number <= 4; number++ {
		s.merge(ctx, tdb, h, testMerge{number: number, mergedAt: changesAt(number)})
	}
	previous := checkoutDeployment("previous", changesAt(0))
	previous.sha = "previous"
	s.deploy(ctx, tdb, h, previous)
	bundled := checkoutDeployment("bundled", changesAt(10))
	bundled.sha = "head"
	s.deploy(ctx, tdb, h, bundled)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(5),
		End:             changesAt(60),
	}
	listed := s.list(ctx, h, params).Deployments[0]

	s.Equal([]string{"#3 compare_range", "#2 compare_range", "#1 compare_range"}, linkedNumbers(listed),
		"every merged proposal in the range, not only the one at its head; #4 was merged in the window but is not in it")
	s.Equal("complete", coverage(listed))
}

func (s *ServiceChangesSuite) TestCompareRangeLinksEveryMergedProposalIncludingTruncatedFileLists() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{ranges: map[string]*integrations.RevisionComparison{
		"previous..head": {Status: integrations.RevisionsAhead, CommitShas: []string{mergeSha(1), mergeSha(2), mergeSha(3)}},
	}}
	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(1), files: []string{"services/checkout/handler.go"}})
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(2), files: []string{"services/payments/api.go"}})
	s.merge(ctx, tdb, h, testMerge{number: 3, mergedAt: changesAt(3), files: []string{"services/payments/api.go"}, filesTruncated: true})
	previous := checkoutDeployment("previous", changesAt(0))
	previous.sha = "previous"
	s.deploy(ctx, tdb, h, previous)
	bundled := checkoutDeployment("bundled", changesAt(10))
	bundled.sha = "head"
	s.deploy(ctx, tdb, h, bundled)

	listed := s.listedByID(ctx, tdb, h)["bundled"]
	s.Equal([]string{"#3 compare_range", "#2 compare_range", "#1 compare_range"}, linkedNumbers(listed),
		"every merged PR in the compared commit range is linked regardless of changed paths or file-list truncation")
	s.Equal("complete", coverage(listed))
}

func (s *ServiceChangesSuite) TestRollbacksLinkNoProposals() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{ranges: map[string]*integrations.RevisionComparison{
		"two..one": {Status: integrations.RevisionsBehind},
		"one..two": {Status: integrations.RevisionsAhead, CommitShas: []string{mergeSha(2)}},
	}}

	s.merge(ctx, tdb, h, testMerge{number: 1, sha: "one", mergedAt: changesAt(-10)})
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(-5)})
	first := checkoutDeployment("first", changesAt(0))
	first.sha = "one"
	s.deploy(ctx, tdb, h, first)
	second := checkoutDeployment("second", changesAt(10))
	second.sha = "two"
	s.deploy(ctx, tdb, h, second)
	rollback := checkoutDeployment("rollback", changesAt(20))
	rollback.sha = "one"
	s.deploy(ctx, tdb, h, rollback)
	// Deployed to staging with only a reversed range to compare against.
	staging := s.stagingEnvironment(ctx, tdb)
	stagingSecond := checkoutDeployment("staging-second", changesAt(30))
	stagingSecond.sha, stagingSecond.environmentID = "two", staging
	s.deploy(ctx, tdb, h, stagingSecond)
	reversed := checkoutDeployment("staging-reversed", changesAt(40))
	reversed.sha, reversed.environmentID = "one", staging
	s.deploy(ctx, tdb, h, reversed)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	byID := map[string]rez.ServiceDeployment{}
	for _, listed := range s.list(ctx, h, params).Deployments {
		byID[listed.Deployment.ChangePoint.ProviderResourceRef] = listed
	}
	s.Len(byID, 5)
	for ref, deployment := range byID {
		switch {
		case strings.HasSuffix(ref, ":second"):
			s.Equal([]string{"#2 compare_range"}, linkedNumbers(deployment))
		case strings.HasSuffix(ref, ":rollback"):
			s.NotNil(deployment.Deployment.ChangePoint.Edges.DeploymentDetails.RevertsChangePointID)
			s.Equal("rollback", coverage(deployment))
			s.Empty(deployment.MergedChanges, "a rollback includes no forward proposal")
		case strings.HasSuffix(ref, ":staging-reversed"):
			s.Equal("rollback", coverage(deployment), "a reversed range")
			s.Empty(deployment.MergedChanges)
			s.Equal(byID[strings.Replace(ref, "staging-reversed", "staging-second", 1)].Deployment.ChangePoint.ID, *deployment.Deployment.ChangePoint.Edges.DeploymentDetails.RevertsChangePointID, "it reverts the deployment it superseded")
		}
	}
}

func (s *ServiceChangesSuite) TestUninstalledRepositoryFallsBackToMergesSincePreviousDeployment() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	s.merge(ctx, tdb, h, testMerge{number: 7, mergedAt: changesAt(-10)})
	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(0)})
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(10)})
	s.merge(ctx, tdb, h, testMerge{number: 3, mergedAt: changesAt(25)})
	s.merge(ctx, tdb, h, testMerge{number: 4, mergedAt: changesAt(60)})
	s.merge(ctx, tdb, h, testMerge{number: 5, mergedAt: changesAt(61)})
	s.merge(ctx, tdb, h, testMerge{number: 6, baseRef: "release-1", mergedAt: changesAt(30)})
	s.merge(ctx, tdb, h, testMerge{number: 8, sha: "this", baseRef: "release-1", mergedAt: changesAt(-20)})
	older := checkoutDeployment("older", changesAt(-30))
	older.sha = "older"
	s.deploy(ctx, tdb, h, older)
	paymentsDeployment := checkoutDeployment("payments", changesAt(50))
	paymentsDeployment.service = "payments-api"
	s.deploy(ctx, tdb, h, paymentsDeployment)
	stagingDeployment := checkoutDeployment("staging", changesAt(15))
	stagingDeployment.environmentID = s.stagingEnvironment(ctx, tdb)
	s.deploy(ctx, tdb, h, stagingDeployment)
	otherSegmentDeployment := checkoutDeployment("other-segment", changesAt(17))
	otherSegmentDeployment.segmentID = new(s.CreateEnvironmentSegment(ctx, tdb, s.ProductionEnvironmentID(ctx, tdb), nil, "EU"))
	s.deploy(ctx, tdb, h, otherSegmentDeployment)
	// A deployment reported under another name for the same environment is to the same place.
	renamedDeployment := checkoutDeployment("previous", changesAt(0))
	renamedDeployment.environment = "prod"
	renamedDeployment.sha = "previous"
	s.deploy(ctx, tdb, h, renamedDeployment)
	otherRepositoryDeployment := checkoutDeployment("other-repository", changesAt(16))
	otherRepositoryDeployment.repository = "acme/checkout-worker"
	s.deploy(ctx, tdb, h, otherRepositoryDeployment)
	failedDeployment := checkoutDeployment("failed", changesAt(20))
	failedDeployment.status = projections.DeploymentStatusFailed
	s.deploy(ctx, tdb, h, failedDeployment)
	this := checkoutDeployment("this", changesAt(60))
	this.sha = "this"
	s.deploy(ctx, tdb, h, this)

	params := rez.ListServiceChangesParams{
		ServiceEntityID:  s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:            changesAt(30),
		End:              changesAt(90),
		EnvironmentScope: &rez.EnvironmentScope{EnvironmentID: s.ProductionEnvironmentID(ctx, tdb)},
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.Require().NotNil(listed.PreviousDeployedAt)
	s.True(changesAt(0).Equal(*listed.PreviousDeployedAt), "the latest earlier success to the same place is previous; a failed deployment, or one of another service, environment, segment or repository, is not")
	expected := []string{
		"#4 window_fallback",
		"#3 window_fallback",
		"#2 window_fallback",
		"#8 exact_sha",
	}
	s.Equal(expected, linkedNumbers(listed), "the exact match, and merges in (previous, this] into the default branch, most recently merged first")
	s.Equal("partial_uninstalled", coverage(listed))
	s.False(listed.MergedChangesCut)
}

func (s *ServiceChangesSuite) TestTruncatedOrUnknownRangeFallsBack() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{ranges: map[string]*integrations.RevisionComparison{
		"previous..head": {Status: integrations.RevisionsAhead, CommitShas: []string{mergeSha(1)}, Truncated: true},
	}}

	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(1)})
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(2)})
	previous := checkoutDeployment("previous", changesAt(0))
	previous.sha = "previous"
	s.deploy(ctx, tdb, h, previous)
	truncated := checkoutDeployment("truncated", changesAt(10))
	truncated.sha = "head"
	s.deploy(ctx, tdb, h, truncated)
	s.merge(ctx, tdb, h, testMerge{number: 3, mergedAt: changesAt(11)})
	noRevision := checkoutDeployment("no-revision", changesAt(20))
	s.deploy(ctx, tdb, h, noRevision)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(5),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 2)
	s.Equal([]string{"#3 window_fallback"}, linkedNumbers(changes.Deployments[0]))
	s.Equal("partial_no_revision", coverage(changes.Deployments[0]))
	s.Equal([]string{"#2 window_fallback", "#1 window_fallback"}, linkedNumbers(changes.Deployments[1]))
	s.Equal("partial_truncated", coverage(changes.Deployments[1]))
}

func (s *ServiceChangesSuite) TestDeploymentBeforeItsProposalReconcilesIsAttributedAgain() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{ranges: map[string]*integrations.RevisionComparison{
		"previous..head": {Status: integrations.RevisionsAhead, CommitShas: []string{mergeSha(1), mergeSha(2)}},
	}}
	previous := checkoutDeployment("previous", changesAt(0))
	previous.sha = "previous"
	s.deploy(ctx, tdb, h, previous)
	fast := checkoutDeployment("fast", changesAt(10))
	fast.sha = "head"
	s.deploy(ctx, tdb, h, fast)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(5),
		End:             changesAt(60),
	}
	s.Empty(s.list(ctx, h, params).Deployments[0].MergedChanges, "the deployment arrived before its proposals")

	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(8)})
	s.Equal([]string{"#1 compare_range"}, linkedNumbers(s.list(ctx, h, params).Deployments[0]), "a proposal that finishes reconciling attributes the recent deployment again")

	h.clock.Advance(proposalAttributionLookback + time.Minute)
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(9)})
	s.Equal([]string{"#1 compare_range"}, linkedNumbers(s.list(ctx, h, params).Deployments[0]), "a deployment recorded before the lookback is not")
}

func (s *ServiceChangesSuite) TestOneProposalDeployedToThreePlacesThenRolledBackInOne() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{ranges: map[string]*integrations.RevisionComparison{
		mergeSha(1) + "..earlier": {Status: integrations.RevisionsBehind},
	}}
	production := s.ProductionEnvironmentID(ctx, tdb)
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")

	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(-5)})
	staging := checkoutDeployment("staging", changesAt(0))
	staging.sha, staging.environmentID = mergeSha(1), s.stagingEnvironment(ctx, tdb)
	s.deploy(ctx, tdb, h, staging)
	prodUS := checkoutDeployment("prod-us", changesAt(10))
	prodUS.sha, prodUS.segmentID = mergeSha(1), &us
	s.deploy(ctx, tdb, h, prodUS)
	prodEU := checkoutDeployment("prod-eu", changesAt(20))
	prodEU.sha, prodEU.segmentID = mergeSha(1), &eu
	s.deploy(ctx, tdb, h, prodEU)
	// No earlier deployment to the EU shows the revision; comparing shows the range reversed.
	rollback := checkoutDeployment("rollback", changesAt(30))
	rollback.sha, rollback.segmentID = "earlier", &eu
	s.deploy(ctx, tdb, h, rollback)

	s.Equal(1, tdb.Client(ctx).ChangeProposal.Query().CountX(ctx))
	s.Equal(4, tdb.Client(ctx).ChangePoint.Query().CountX(ctx))
	byID := s.listedByID(ctx, tdb, h)
	for _, id := range []string{"staging", "prod-us", "prod-eu"} {
		s.Equal([]string{"#1 exact_sha"}, linkedNumbers(byID[id]), id)
	}
	rolledBack := byID["rollback"]
	s.Equal("rollback", coverage(rolledBack))
	s.Empty(rolledBack.MergedChanges)
	reverts := rolledBack.Deployment.ChangePoint.Edges.DeploymentDetails.RevertsChangePointID
	s.Require().NotNil(reverts)
	s.Equal(byID["prod-eu"].Deployment.ChangePoint.ID, *reverts)

	// The comparison becomes unavailable: the known rollback stands without comparing again.
	h.comparer.ranges = nil
	h.comparer.failures = map[string]error{mergeSha(1) + "..earlier": integrations.ErrRevisionsUnavailable}
	compared := len(h.comparer.compared)
	s.Require().NoError(h.attribution.AttributeDeploymentChanges(ctx, rolledBack.Deployment.ChangePoint.ID))
	rolledBack = s.listedByID(ctx, tdb, h)["rollback"]
	s.Equal("rollback", coverage(rolledBack))
	s.Empty(rolledBack.MergedChanges)
	s.Len(h.comparer.compared, compared, "not compared again")

	// A deployment of the rollback's revision reported between them: the rollback redeploys what runs.
	between := checkoutDeployment("between", changesAt(25))
	between.sha, between.segmentID = "earlier", &eu
	s.deploy(ctx, tdb, h, between)
	rolledBack = s.listedByID(ctx, tdb, h)["rollback"]
	s.Nil(rolledBack.Deployment.ChangePoint.Edges.DeploymentDetails.RevertsChangePointID, "a reverted deployment found by comparing is attributed again")
	s.Equal("complete", coverage(rolledBack))
	s.Nil(rolledBack.Deployment.ChangePoint.Edges.DeploymentDetails.ComparedRollbackKey, "another predecessor is another range")
}

func (s *ServiceChangesSuite) TestUnavailableComparisonFallsBack() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{failures: map[string]error{
		"previous..head": fmt.Errorf("get repository: %w", integrations.ErrRevisionsUnavailable),
		"head..retry":    fmt.Errorf("compare commits: 502 Bad Gateway"),
	}}

	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(5)})
	s.merge(ctx, tdb, h, testMerge{number: 2, sha: "head", baseRef: "release-1", mergedAt: changesAt(-5)})
	previous := checkoutDeployment("previous", changesAt(0))
	previous.sha = "previous"
	s.deploy(ctx, tdb, h, previous)
	this := checkoutDeployment("this", changesAt(10))
	this.sha = "head"
	s.deploy(ctx, tdb, h, this)

	listed := s.listedByID(ctx, tdb, h)["this"]
	s.Equal([]string{"#1 window_fallback", "#2 exact_sha"}, linkedNumbers(listed), "the exact match, and the merges since the previous deployment")
	s.Equal("partial_uninstalled", coverage(listed))

	h.holdAttribution = true
	retried := checkoutDeployment("retried", changesAt(20))
	retried.sha = "retry"
	retriedPoint := s.deploy(ctx, tdb, h, retried)
	s.Error(h.attribution.AttributeDeploymentChanges(ctx, retriedPoint.ID), "a provider failure is retried")
}

func (s *ServiceChangesSuite) TestDeploymentRecordedDuringItsComparisonIsAttributedFromCurrentInputs() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.comparer = &stubRevisionComparer{ranges: map[string]*integrations.RevisionComparison{
		"one..three": {Status: integrations.RevisionsAhead, CommitShas: []string{mergeSha(2), mergeSha(3)}},
		"two..three": {Status: integrations.RevisionsAhead, CommitShas: []string{mergeSha(3)}},
	}}
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(5)})
	s.merge(ctx, tdb, h, testMerge{number: 3, mergedAt: changesAt(15)})
	first := checkoutDeployment("first", changesAt(0))
	first.sha = "one"
	s.deploy(ctx, tdb, h, first)
	h.holdAttribution = true
	third := checkoutDeployment("third", changesAt(20))
	third.sha = "three"
	thirdPoint := s.deploy(ctx, tdb, h, third)
	h.pending = nil

	h.comparer.onCompare = func(rangeName string) {
		if rangeName != "one..three" {
			return
		}
		second := checkoutDeployment("second", changesAt(10))
		second.sha = "two"
		s.deploy(ctx, tdb, h, second)
	}
	s.Require().NoError(h.attribution.AttributeDeploymentChanges(ctx, thirdPoint.ID))

	s.Equal([]string{"one..three", "two..three"}, h.comparer.compared, "compared again from the deployment recorded meanwhile")
	s.Equal([]string{"#3 compare_range"}, linkedNumbers(s.listedByID(ctx, tdb, h)["third"]))
}

func (s *ServiceChangesSuite) TestEarlierSuccessAttributesAgainThroughTheNextSuccess() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(3)})
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(7)})
	s.merge(ctx, tdb, h, testMerge{number: 3, mergedAt: changesAt(25)})
	s.deploy(ctx, tdb, h, checkoutDeployment("first", changesAt(0)))
	failed := checkoutDeployment("failed", changesAt(10))
	failed.status = projections.DeploymentStatusFailed
	s.deploy(ctx, tdb, h, failed)
	s.deploy(ctx, tdb, h, checkoutDeployment("second", changesAt(20)))
	s.deploy(ctx, tdb, h, checkoutDeployment("third", changesAt(30)))
	s.Equal([]string{"#2 window_fallback", "#1 window_fallback"}, linkedNumbers(s.listedByID(ctx, tdb, h)["second"]))

	// Reported late: the previous success of the failed deployment and the next success.
	s.deploy(ctx, tdb, h, checkoutDeployment("late", changesAt(5)))

	byID := s.listedByID(ctx, tdb, h)
	s.Equal([]string{"#2 window_fallback"}, linkedNumbers(byID["failed"]))
	s.Equal([]string{"#2 window_fallback"}, linkedNumbers(byID["second"]), "through the failed deployment to the next success")
	s.Equal([]string{"#3 window_fallback"}, linkedNumbers(byID["third"]))
}

func (s *ServiceChangesSuite) TestLinkedProposalCitesItsCurrentRevision() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	s.merge(ctx, tdb, h, testMerge{number: 1, headSha: "a", open: true, mergedAt: changesAt(1)})
	s.merge(ctx, tdb, h, testMerge{number: 1, headSha: "b", open: true, mergedAt: changesAt(2)})
	s.merge(ctx, tdb, h, testMerge{number: 1, headSha: "a", mergedAt: changesAt(3)})
	this := checkoutDeployment("this", changesAt(10))
	this.sha = mergeSha(1)
	s.deploy(ctx, tdb, h, this)

	s.Equal(2, tdb.Client(ctx).ChangeProposalRevision.Query().CountX(ctx), "returning to a pair records no revision")
	listed := s.listedByID(ctx, tdb, h)["this"]
	s.Require().Len(listed.MergedChanges, 1)
	revision := tdb.Client(ctx).ChangeProposalRevision.Query().
		Where(cprev.RepositoryEvidenceID(listed.MergedChanges[0].RepositoryEvidenceID)).
		OnlyX(ctx)
	s.Equal("a", revision.HeadSha, "the revision of the current pair, though b was recorded later")
}

func (s *ServiceChangesSuite) TestDeploymentsWithoutMergedChanges() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(-5)})
	withoutRepositoryDeployment := checkoutDeployment("without-repository", changesAt(10))
	withoutRepositoryDeployment.repository = ""
	withoutRepository := s.deploy(ctx, tdb, h, withoutRepositoryDeployment)
	unseenDeployment := checkoutDeployment("unseen", changesAt(20))
	unseenDeployment.repository = "acme/unseen"
	unseen := s.deploy(ctx, tdb, h, unseenDeployment)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Equal([]uuid.UUID{unseen.ID, withoutRepository.ID}, deploymentIDs(changes))

	unseenListed := changes.Deployments[0]
	s.Equal("acme/unseen", unseenListed.RepositoryName)
	s.False(unseenListed.RepositorySeenByCodeForge)
	s.Empty(unseenListed.MergedChanges)

	withoutRepositoryListed := changes.Deployments[1]
	s.Nil(withoutRepositoryListed.RepositoryEntityID)
	s.Empty(withoutRepositoryListed.RepositoryName)
	s.Empty(withoutRepositoryListed.MergedChanges)
}

func (s *ServiceChangesSuite) TestPreviousDeploymentWithoutRepository() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	earlier := checkoutDeployment("earlier", changesAt(0))
	earlier.repository = ""
	s.deploy(ctx, tdb, h, earlier)
	s.deploy(ctx, tdb, h, checkoutDeployment("with-repository", changesAt(10)))
	later := checkoutDeployment("later", changesAt(20))
	later.repository = ""
	s.deploy(ctx, tdb, h, later)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(15),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.Nil(listed.RepositoryEntityID)
	s.Require().NotNil(listed.PreviousDeployedAt)
	s.True(changesAt(0).Equal(*listed.PreviousDeployedAt), "the previous deployment also names no repository")
}

func (s *ServiceChangesSuite) TestDeploymentWhoseRepositoryChangedBetweenReports() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(-5)})
	started := checkoutDeployment("run-1", changesAt(0))
	started.status = projections.DeploymentStatusStarted
	started.repository = "acme/checkout-old"
	started.sha = mergeSha(1)
	s.deploy(ctx, tdb, h, started)
	s.deploy(ctx, tdb, h, checkoutDeployment("run-1", changesAt(1)))

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.Equal("acme/checkout", listed.RepositoryName, "the repository the deployment's state names")
	s.Equal([]string{"#1 exact_sha"}, linkedNumbers(listed))
}

func (s *ServiceChangesSuite) TestInvalidRequests() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	s.deploy(ctx, tdb, h, checkoutDeployment("run-1", changesAt(0)))
	serviceID := s.serviceEntityID(ctx, tdb, "checkout-api")
	queryRepository := tdb.Client(ctx).KnowledgeEntity.Query().
		Where(kne.CategoryEQ(kne.CategoryCode), kne.Kind("repository"))
	repository, repositoryErr := queryRepository.Only(ctx)
	s.Require().NoError(repositoryErr)

	sevenDays := rez.ListServiceChangesParams{
		ServiceEntityID: serviceID,
		Start:           changesAt(0),
		End:             changesAt(0).Add(7 * 24 * time.Hour),
	}
	_, sevenDaysErr := h.changes.ListServiceChanges(ctx, sevenDays)
	s.NoError(sevenDaysErr, "a window of exactly 7 days is allowed")

	overSevenDays := sevenDays
	overSevenDays.End = sevenDays.End.Add(time.Second)
	_, overErr := h.changes.ListServiceChanges(ctx, overSevenDays)
	s.ErrorIs(overErr, errs.ErrInvalidInput)
	s.ErrorContains(overErr, "7 day limit")

	invalid := map[string]rez.ListServiceChangesParams{
		"end equal to start": {
			ServiceEntityID: serviceID,
			Start:           changesAt(0),
			End:             changesAt(0),
		},
		"end before start": {
			ServiceEntityID: serviceID,
			Start:           changesAt(10),
			End:             changesAt(0),
		},
		"an unknown environment": {
			ServiceEntityID:  serviceID,
			Start:            changesAt(0),
			End:              changesAt(60),
			EnvironmentScope: &rez.EnvironmentScope{EnvironmentID: uuid.New()},
		},
		"an unknown entity": {
			ServiceEntityID: uuid.New(),
			Start:           changesAt(0),
			End:             changesAt(60),
		},
		"an entity that is not a service": {
			ServiceEntityID: repository.ID,
			Start:           changesAt(0),
			End:             changesAt(60),
		},
	}
	for name, params := range invalid {
		_, listErr := h.changes.ListServiceChanges(ctx, params)
		s.ErrorIs(listErr, errs.ErrInvalidInput, name)
	}
}

func (s *ServiceChangesSuite) TestDeploymentLimit() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	for i := range 20 {
		s.deploy(ctx, tdb, h, checkoutDeployment("run-"+strconv.Itoa(i), changesAt(i)))
	}
	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	atTheLimit := s.list(ctx, h, params)

	s.Len(atTheLimit.Deployments, 20)
	s.Empty(atTheLimit.Limits, "exactly 20 deployments are not cut")

	s.deploy(ctx, tdb, h, checkoutDeployment("run-20", changesAt(20)))
	changes := s.list(ctx, h, params)

	s.Len(changes.Deployments, 20)
	s.True(changesAt(20).Equal(changes.Deployments[0].DeployedAt), "the most recent are kept")
	s.True(changesAt(1).Equal(changes.Deployments[19].DeployedAt))
	s.Len(changes.Limits, 1)
}

func (s *ServiceChangesSuite) TestEnvironmentScopeRanksBeforeTheLimit() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	unsegmented := checkoutDeployment("unsegmented", changesAt(0))
	mayOverlap := s.deploy(ctx, tdb, h, unsegmented)
	for i := range 20 {
		otherSegment := checkoutDeployment("us-"+strconv.Itoa(i), changesAt(10+i))
		otherSegment.segmentID = &us
		s.deploy(ctx, tdb, h, otherSegment)
	}
	euDeployment := checkoutDeployment("eu", changesAt(5))
	euDeployment.segmentID = &eu
	same := s.deploy(ctx, tdb, h, euDeployment)

	params := rez.ListServiceChangesParams{
		ServiceEntityID:  s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:            changesAt(0),
		End:              changesAt(60),
		EnvironmentScope: &rez.EnvironmentScope{EnvironmentID: production, SegmentIDs: []uuid.UUID{eu}},
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 20)
	s.Equal(same.ID, changes.Deployments[0].Deployment.ChangePoint.ID)
	s.Equal(rez.EnvironmentScopeSame, changes.Deployments[0].Relation)
	s.Equal(mayOverlap.ID, changes.Deployments[1].Deployment.ChangePoint.ID, "an older deployment that may overlap is kept over newer ones to another segment")
	s.Equal(rez.EnvironmentScopeMayOverlap, changes.Deployments[1].Relation)
	s.Equal(rez.EnvironmentScopeOtherSegment, changes.Deployments[19].Relation)
	s.Equal(&rez.EnvironmentScopeSegment{ID: us, Path: []string{"US"}}, changes.Deployments[19].Segment, "shown by its path")
	s.True(changesAt(29).Equal(changes.Deployments[2].DeployedAt), "other segments follow, most recent first")
	s.Len(changes.Limits, 1)

	onlyUS := params
	onlyUS.EnvironmentScope = &rez.EnvironmentScope{EnvironmentID: params.EnvironmentScope.EnvironmentID, SegmentIDs: []uuid.UUID{us}}
	onlyUS.Start = changesAt(10)
	exactly := s.list(ctx, h, onlyUS)
	s.Len(exactly.Deployments, 20)
	s.Empty(exactly.Limits, "exactly 20 deployments of the same segment, with no others, are not cut")
}

func (s *ServiceChangesSuite) TestMergedChangeLimit() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	previous := checkoutDeployment("previous", changesAt(-60))
	previous.sha = "previous"
	s.deploy(ctx, tdb, h, previous)
	for number := 1; number <= 19; number++ {
		s.merge(ctx, tdb, h, testMerge{number: number, mergedAt: changesAt(-number)})
	}
	// Merges at the same time are ordered by proposal ID.
	for number := 100; number <= 102; number++ {
		s.merge(ctx, tdb, h, testMerge{number: number, mergedAt: changesAt(-30)})
	}
	deployment := checkoutDeployment("run-1", changesAt(0))
	deployment.sha = "head"
	s.deploy(ctx, tdb, h, deployment)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.True(listed.MergedChangesCut)
	s.Empty(changes.Limits, "a merged change cut is recorded on the deployment")
	linked := linkedNumbers(listed)
	s.Require().Len(linked, 20)
	s.Equal("#1 window_fallback", linked[0], "most recently merged first")
	s.Equal("#19 window_fallback", linked[18])
	queryTied := tdb.Client(ctx).ChangeProposal.Query().
		Where(cprop.NumberGTE(100)).
		Order(cprop.ByID())
	tied, tiedErr := queryTied.All(ctx)
	s.Require().NoError(tiedErr)
	s.Equal(tied[0].ID, listed.MergedChanges[19].Proposal.ID, "the lowest proposal ID of those merged at once is kept")
}

func (s *ServiceChangesSuite) TestReportedDeploymentSharesAlertedService() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	alertedService := projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "alertmanager",
			ProviderNamespace: "alertmanager-installation",
			ResourceRef:       "service:checkout-api",
		},
		Category:    kne.CategoryContainer,
		Kind:        "service",
		DisplayName: "Checkout_API",
		LinkingAttributes: projections.LinkingAttributes{
			projections.LinkingAttributeServiceName: "checkout-api",
		},
	}
	alert := projections.AlertInstanceEventAttributes{
		Title:            "HighErrorRate",
		State:            projections.AlertStateFiring,
		Severity:         "critical",
		StartedAt:        changesAt(30),
		ObservedEntities: []projections.EntityObservation{alertedService},
		EnvironmentScope: s.envScope(ctx, tdb, testDeployment{}),
	}
	alertEvent := &ent.NormalizedEvent{
		Provider:            "alertmanager",
		ProviderNamespace:   "alertmanager-installation",
		ProviderResourceRef: "HighErrorRate",
		ProviderEventSource: "alerts",
		Kind:                projections.KindAlertInstance,
		OccurredAt:          changesAt(30),
	}
	alertEvent.Attributes = s.encode(alert)
	s.project(ctx, tdb, h, alertEvent)

	reported := s.deploy(ctx, tdb, h, checkoutDeployment("run-1", changesAt(10)))

	queryAlias := tdb.Client(ctx).KnowledgeSubjectAlias.Query().
		Where(
			ksa.Provider("alertmanager"),
			ksa.ProviderResourceRef("service:checkout-api"),
		)
	alertedAlias, aliasErr := queryAlias.Only(ctx)
	s.Require().NoError(aliasErr)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: *alertedAlias.EntityID,
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Equal([]uuid.UUID{reported.ID}, deploymentIDs(changes))
}

func (s *ServiceChangesSuite) TestDeploymentListsItsMergedRollout() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	started := checkoutDeployment("run-1", changesAt(0))
	started.status = projections.DeploymentStatusStarted
	started.sha = "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392"
	s.deploy(ctx, tdb, h, started)
	// The finish names neither the revision nor the repository.
	finished := checkoutDeployment("run-1", changesAt(1))
	finished.repository = ""
	s.deploy(ctx, tdb, h, finished)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.Equal(projections.DeploymentStatusSucceeded, listed.Status)
	s.Equal(started.sha, listed.Sha, "the start's revision")
	s.Equal("acme/checkout", listed.RepositoryName, "the start's repository")
}

func (s *ServiceChangesSuite) TestPreviousDeploymentAtTheSameTime() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	first := s.deploy(ctx, tdb, h, checkoutDeployment("first", changesAt(0)))
	second := s.deploy(ctx, tdb, h, checkoutDeployment("second", changesAt(0)))

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 2)
	for _, listed := range changes.Deployments {
		switch listed.Deployment.ChangePoint.ID {
		case first.ID:
			s.Nil(listed.PreviousDeployedAt, "the lower change point ID comes first")
		case second.ID:
			s.Require().NotNil(listed.PreviousDeployedAt, "a deployment at the same time with a lower ID precedes it")
			s.True(changesAt(0).Equal(*listed.PreviousDeployedAt))
		}
	}
}
