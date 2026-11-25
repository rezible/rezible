package db

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/internal/db/eventprojection"
	"github.com/rezible/rezible/pkg/errs"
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
	projection *eventprojection.ProjectionService
	changes    *ChangePointService
}

func (s *ServiceChangesSuite) newFixture(tdb rez.Database) *changesFixture {
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, discardedObservationNotices{})
	s.Require().NoError(knowledgeErr)

	knowledgeQuery, knowledgeQueryErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(knowledgeQueryErr)

	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	clock := test.NewClock(changesTestStart)
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, clock, tdb, jobService, NewSituationObservationService(clock, jobService))
	s.Require().NoError(alertsErr)

	changePoints, changePointsErr := NewChangePointService(tdb)
	s.Require().NoError(changePointsErr)
	projection, projectionErr := eventprojection.NewProjectionService(tdb, knowledge, knowledgeQuery, nil, nil, alerts, changePoints)
	s.Require().NoError(projectionErr)

	return &changesFixture{projection: projection, changes: changePoints}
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
	_, projectErr := projector(ctx, saved)
	s.Require().NoError(projectErr)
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
		Service: projections.EntityObservation{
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
	sha        string
	mergedAt   time.Time
}

func (s *ServiceChangesSuite) merge(ctx context.Context, tdb rez.Database, h *changesFixture, m testMerge) {
	baseRef := m.baseRef
	if baseRef == "" {
		baseRef = "main"
	}
	sha := m.sha
	if sha == "" {
		sha = fmt.Sprintf("%040d", m.number)
	}
	repository := m.repository
	if repository == "" {
		repository = "Acme/Checkout"
	}
	repositoryRef := "repository:" + projections.NormalizeRepositoryFullName(repository)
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
		Merge: &projections.CodeChangeMerge{
			MergedAt:          m.mergedAt,
			MergeCommitSha:    sha,
			BaseRef:           baseRef,
			IntoDefaultBranch: baseRef == "main",
			Number:            m.number,
		},
	}
	event := &ent.NormalizedEvent{
		Provider:            "github",
		ProviderNamespace:   "github-installation",
		ProviderResourceRef: fmt.Sprintf("change:%s:pr:%d", repositoryRef, m.number),
		ProviderEventSource: "pull_request",
		Kind:                projections.KindCodeChange,
		OccurredAt:          m.mergedAt,
	}
	event.Attributes = s.encode(attrs)

	s.project(ctx, tdb, h, event)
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
		linked = append(linked, fmt.Sprintf("#%d %s", change.Number, change.Link))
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

func (s *ServiceChangesSuite) TestMergeCommitLink() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	mergeCommit := "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392"

	s.merge(ctx, tdb, h, testMerge{number: 7, sha: mergeCommit, mergedAt: changesAt(-10)})
	s.merge(ctx, tdb, h, testMerge{number: 8, mergedAt: changesAt(-5)})
	otherRepositoryMatch := testMerge{
		repository: "Acme/Payments",
		number:     20,
		sha:        mergeCommit,
		mergedAt:   changesAt(-30 * 24 * 60),
	}
	s.merge(ctx, tdb, h, otherRepositoryMatch)
	otherRepositoryInRange := testMerge{
		repository: "Acme/Payments",
		number:     21,
		mergedAt:   changesAt(-3),
	}
	s.merge(ctx, tdb, h, otherRepositoryInRange)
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
	expected := []string{
		"#7 merge_commit",
		"#8 merged_in_lookback",
	}
	s.Equal(expected, linkedNumbers(listed), "the merge commit match is listed once, first, and only the deployment's repository is matched")

	match := listed.MergedChanges[0]
	s.Equal("Change 7", match.Title)
	s.True(changesAt(-10).Equal(match.MergedAt))
	s.Equal(mergeCommit, match.MergeCommitSha)
	s.Equal("main", match.BaseRef)
	s.True(match.IntoDefaultBranch)
}

func (s *ServiceChangesSuite) TestMergedSincePreviousDeployment() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	s.deploy(ctx, tdb, h, checkoutDeployment("older", changesAt(-30)))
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
	s.deploy(ctx, tdb, h, renamedDeployment)
	otherRepositoryDeployment := checkoutDeployment("other-repository", changesAt(16))
	otherRepositoryDeployment.repository = "acme/checkout-worker"
	s.deploy(ctx, tdb, h, otherRepositoryDeployment)
	failedDeployment := checkoutDeployment("failed", changesAt(20))
	failedDeployment.status = projections.DeploymentStatusFailed
	s.deploy(ctx, tdb, h, failedDeployment)
	s.deploy(ctx, tdb, h, checkoutDeployment("this", changesAt(60)))

	s.merge(ctx, tdb, h, testMerge{number: 7, mergedAt: changesAt(-10)})
	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(0)})
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(10)})
	s.merge(ctx, tdb, h, testMerge{number: 3, mergedAt: changesAt(25)})
	s.merge(ctx, tdb, h, testMerge{number: 4, mergedAt: changesAt(60)})
	s.merge(ctx, tdb, h, testMerge{number: 5, mergedAt: changesAt(61)})
	s.merge(ctx, tdb, h, testMerge{number: 6, baseRef: "release-1", mergedAt: changesAt(30)})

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
		"#4 merged_since_previous_deployment",
		"#3 merged_since_previous_deployment",
		"#2 merged_since_previous_deployment",
	}
	s.Equal(expected, linkedNumbers(listed), "merges in (previous, this], into the default branch only")
	s.False(listed.MergedChangesCut)
}

func (s *ServiceChangesSuite) TestMergedInLookback() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	lookback := 7 * 24 * time.Hour

	s.deploy(ctx, tdb, h, checkoutDeployment("first", changesAt(0)))
	s.merge(ctx, tdb, h, testMerge{number: 1, mergedAt: changesAt(0).Add(-lookback)})
	s.merge(ctx, tdb, h, testMerge{number: 2, mergedAt: changesAt(1).Add(-lookback)})
	s.merge(ctx, tdb, h, testMerge{number: 3, mergedAt: changesAt(0)})

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(-60),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.Nil(listed.PreviousDeployedAt)
	expected := []string{
		"#3 merged_in_lookback",
		"#2 merged_in_lookback",
	}
	s.Equal(expected, linkedNumbers(listed))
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
	s.Equal([]string{"#1 merged_in_lookback"}, linkedNumbers(listed))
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

func (s *ServiceChangesSuite) TestMergedChangeLimitKeepsMergeCommitMatches() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	mergeCommit := "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392"

	oldMatch := testMerge{
		number:   100,
		baseRef:  "release-1",
		sha:      mergeCommit,
		mergedAt: changesAt(-30 * 24 * 60),
	}
	s.merge(ctx, tdb, h, oldMatch)
	for number := 1; number <= 21; number++ {
		s.merge(ctx, tdb, h, testMerge{number: number, mergedAt: changesAt(-number)})
	}
	deployment := checkoutDeployment("run-1", changesAt(0))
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
	s.True(listed.MergedChangesCut)
	s.Empty(changes.Limits, "a merged change cut is recorded on the deployment")
	linked := linkedNumbers(listed)
	s.Require().Len(linked, 20)
	s.Equal("#100 merge_commit", linked[0], "an old merge commit match into another branch is kept")
	s.Equal("#1 merged_in_lookback", linked[1])
	s.Equal("#19 merged_in_lookback", linked[19])
}

func (s *ServiceChangesSuite) TestMergedChangeLimitCountsAMatchInTheRangeOnce() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	mergeCommit := "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392"

	s.merge(ctx, tdb, h, testMerge{number: 100, sha: mergeCommit, mergedAt: changesAt(-1)})
	for number := 1; number <= 19; number++ {
		s.merge(ctx, tdb, h, testMerge{number: number, mergedAt: changesAt(-1 - number)})
	}
	deployment := checkoutDeployment("run-1", changesAt(0))
	deployment.sha = mergeCommit
	s.deploy(ctx, tdb, h, deployment)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	atTheLimit := s.list(ctx, h, params)

	s.Require().Len(atTheLimit.Deployments, 1)
	atTheLimitLinked := linkedNumbers(atTheLimit.Deployments[0])
	s.Require().Len(atTheLimitLinked, 20)
	s.Equal("#100 merge_commit", atTheLimitLinked[0])
	s.Equal("#19 merged_in_lookback", atTheLimitLinked[19])
	s.False(atTheLimit.Deployments[0].MergedChangesCut, "the match and 19 other merges are 20 changes")

	s.merge(ctx, tdb, h, testMerge{number: 20, mergedAt: changesAt(-21)})
	overTheLimit := s.list(ctx, h, params)

	s.Require().Len(overTheLimit.Deployments, 1)
	overTheLimitLinked := linkedNumbers(overTheLimit.Deployments[0])
	s.Require().Len(overTheLimitLinked, 20)
	s.Equal("#100 merge_commit", overTheLimitLinked[0])
	s.Equal("#19 merged_in_lookback", overTheLimitLinked[19])
	s.True(overTheLimit.Deployments[0].MergedChangesCut, "the match and 20 other merges are 21 changes")
}

func (s *ServiceChangesSuite) TestMergedChangeTiesOrderByChangePointID() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)

	for number := 1; number <= 22; number++ {
		s.merge(ctx, tdb, h, testMerge{number: number, mergedAt: changesAt(-5)})
	}
	s.deploy(ctx, tdb, h, checkoutDeployment("run-1", changesAt(0)))

	queryChanges := tdb.Client(ctx).ChangePoint.Query().
		Where(cp.Kind(projections.KindCodeChange)).
		Order(cp.ByID())
	changeIDs, idsErr := queryChanges.IDs(ctx)
	s.Require().NoError(idsErr)
	s.Require().Len(changeIDs, 22)

	params := rez.ListServiceChangesParams{
		ServiceEntityID: s.serviceEntityID(ctx, tdb, "checkout-api"),
		Start:           changesAt(0),
		End:             changesAt(60),
	}
	changes := s.list(ctx, h, params)

	s.Require().Len(changes.Deployments, 1)
	listed := changes.Deployments[0]
	s.True(listed.MergedChangesCut)
	linkedIDs := make([]uuid.UUID, 0, len(listed.MergedChanges))
	for _, change := range listed.MergedChanges {
		linkedIDs = append(linkedIDs, change.Change.ChangePoint.ID)
	}
	s.Equal(changeIDs[:20], linkedIDs, "merges at the same time are ordered by change point ID, and the last are cut")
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
