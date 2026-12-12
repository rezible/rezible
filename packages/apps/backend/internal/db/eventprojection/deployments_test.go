package eventprojection

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/internal/db"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
)

const (
	testWebhookInstallation = "webhook-installation"
	testDeploymentRefPrefix = "deployment:checkout-api-production-"
)

var (
	deploymentStartedAt  = time.Date(2026, 10, 7, 14, 1, 10, 0, time.UTC)
	deploymentFinishedAt = time.Date(2026, 10, 7, 14, 3, 52, 0, time.UTC)
)

// deploymentReportFixture is one report as the webhook integration's deployment preset normalizes it.
type deploymentReportFixture struct {
	status     string
	receivedAt time.Time
	attrs      projections.DeploymentEventAttributes
}

func (s *ProjectionServiceSuite) newDeploymentReport(status string, receivedAt time.Time, service string) deploymentReportFixture {
	serviceName := projections.NormalizeString(service)
	attrs := projections.DeploymentEventAttributes{
		ExternalID: "run-1",
		Status:     status,
		Service: &projections.EntityObservation{
			Ref: rez.ProviderResourceRef{
				Provider:          "webhook",
				ProviderNamespace: testWebhookInstallation,
				ResourceRef:       "service:" + serviceName,
			},
			Category:    kne.CategoryContainer,
			Kind:        "service",
			DisplayName: service,
			LinkingAttributes: projections.LinkingAttributes{
				projections.LinkingAttributeServiceName: serviceName,
			},
		},
	}
	return deploymentReportFixture{status: status, receivedAt: receivedAt, attrs: attrs}
}

func (r deploymentReportFixture) withRepository(fullName string) deploymentReportFixture {
	r.attrs.Repository = &projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "webhook",
			ProviderNamespace: testWebhookInstallation,
			ResourceRef:       "repository:" + projections.NormalizeRepositoryFullName(fullName),
		},
		Category:          kne.CategoryCode,
		Kind:              knowledgegraph.EntityKindRepository,
		DisplayName:       fullName,
		LinkingAttributes: projections.RepositoryLinkingAttributes(fullName),
	}
	return r
}

// startedReport is checkout-api's deployment starting.
func (s *ProjectionServiceSuite) startedReport() deploymentReportFixture {
	report := s.newDeploymentReport(projections.DeploymentStatusStarted, deploymentStartedAt, "checkout-api")
	report.attrs.StartedAt = &deploymentStartedAt
	return report
}

// finishedReport is checkout-api's deployment finishing with a status at a time.
func (s *ProjectionServiceSuite) finishedReport(status string, finishedAt time.Time) deploymentReportFixture {
	report := s.newDeploymentReport(status, finishedAt, "checkout-api")
	report.attrs.FinishedAt = &finishedAt
	return report
}

// deploymentFixtureProcessor stands in for the webhook integration's processor: the provider event's
// attributes are the normalized attributes, and the event's time is the deployment's time.
type deploymentFixtureProcessor struct{}

func (deploymentFixtureProcessor) ProcessProviderEvent(ctx context.Context, prov rez.ProviderEvent) (ent.NormalizedEvents, error) {
	var attrs projections.DeploymentEventAttributes
	if decodeErr := json.Unmarshal(prov.Attributes, &attrs); decodeErr != nil {
		return nil, decodeErr
	}
	occurredAt := prov.ReceivedAt
	if attrs.FinishedAt != nil {
		occurredAt = *attrs.FinishedAt
	} else if attrs.StartedAt != nil {
		occurredAt = *attrs.StartedAt
	}
	normalized := &ent.NormalizedEvent{
		Provider:            prov.Provider,
		ProviderNamespace:   prov.ProviderNamespace,
		ProviderResourceRef: testDeploymentRefPrefix + attrs.ExternalID,
		ProviderEventSource: prov.ProviderEventSource,
		ProviderEventRef:    prov.ProviderEventRef,
		Kind:                projections.KindDeployment,
		OccurredAt:          occurredAt,
		ReceivedAt:          prov.ReceivedAt,
		Attributes:          prov.Attributes,
	}
	return ent.NormalizedEvents{normalized}, nil
}

// deploymentPipeline persists reports through the provider event ingester, which drops redelivered reports by
// the normalized event's unique index, and projects them when the test chooses.
type deploymentPipeline struct {
	fixture  *projectionServiceFixture
	ingester *db.ProviderEventIngester
}

func (f *projectionServiceFixture) newDeploymentPipeline(service *ProjectionService) *deploymentPipeline {
	processors := map[string]rez.ProviderEventProcessor{
		"webhook": deploymentFixtureProcessor{},
	}
	return &deploymentPipeline{fixture: f, ingester: db.NewProviderEventIngester(f.tdb, processors, service, f.ingestionService())}
}

// persist processes a report's provider event and returns the normalized event it stored, or nil when the
// report was a duplicate.
func (p *deploymentPipeline) persist(ctx context.Context, report deploymentReportFixture) *uuid.UUID {
	if report.attrs.EnvironmentScope.Resolved == nil && report.attrs.EnvironmentScope.Reported.Environment == "" {
		report.attrs.EnvironmentScope = p.fixture.watchedScope(ctx)
	}
	encoded, encodeErr := projections.EncodeAttributes(report.attrs)
	p.fixture.s.Require().NoError(encodeErr)
	event := rez.ProviderEvent{
		Provider:            "webhook",
		ProviderNamespace:   testWebhookInstallation,
		ProviderEventSource: "deployment",
		ProviderEventRef:    testDeploymentRefPrefix + report.attrs.ExternalID + ":" + report.status,
		Attributes:          encoded,
		ReceivedAt:          report.receivedAt,
	}
	eventIDs, processErr := p.ingester.ProcessProviderEvent(ctx, event)
	p.fixture.s.Require().NoError(processErr)
	if len(eventIDs.NewEventIDs) == 0 {
		return nil
	}
	p.fixture.s.Require().Len(eventIDs.NewEventIDs, 1)
	return &eventIDs.NewEventIDs[0]
}

func (p *deploymentPipeline) project(ctx context.Context, eventID uuid.UUID) {
	p.fixture.s.Require().NoError(p.ingester.ProjectNormalizedEvent(ctx, eventID, false))
}

// receiveDeploymentReports persists and projects reports one at a time, in the order given.
func (f *projectionServiceFixture) receiveDeploymentReports(ctx context.Context, service *ProjectionService, reports ...deploymentReportFixture) {
	p := f.newDeploymentPipeline(service)
	for _, report := range reports {
		eventID := p.persist(ctx, report)
		if eventID != nil {
			p.project(ctx, *eventID)
		}
	}
}

func (f *projectionServiceFixture) onlyDeployment(ctx context.Context) *ent.ChangePoint {
	point, queryErr := f.tdb.Client(ctx).ChangePoint.Query().WithLatestEvent().Only(ctx)
	f.s.Require().NoError(queryErr)
	return point
}

func (s *ProjectionServiceSuite) deploymentAttributes(point *ent.ChangePoint) projections.DeploymentEventAttributes {
	decoded, decodeErr := projections.DecodeDeploymentEvent(point.Edges.LatestEvent)
	s.Require().NoError(decodeErr)
	return decoded.Attributes
}

func (f *projectionServiceFixture) assertInvolvement(ctx context.Context, role string, entityID uuid.UUID, count int) {
	query := f.tdb.Client(ctx).KnowledgeEvidence.Query().
		Where(ke.Assertion(role), ke.HasSubjectAliasWith(ksa.EntityID(entityID)))
	evidence, queryErr := query.All(ctx)
	f.s.Require().NoError(queryErr)
	f.s.Require().Len(evidence, count)
	for _, item := range evidence {
		f.s.Equal(ke.KindObserved, item.Kind)
		f.s.Equal(ke.StateModeMerge, item.StateMode)
		f.s.Nil(item.ExpiresAt)
		f.s.Empty(item.SubjectState.Description)
		f.s.Empty(item.SubjectState.Properties)
	}
}

func (s *ProjectionServiceSuite) TestDeploymentStateIsTheFinishedReportInEitherProcessingOrder() {
	started := s.startedReport().
		withRepository("acme/checkout")
	started.attrs.Sha = "0000000000000000000000000000000000000000"
	started.attrs.Version = "v1.41.0"
	started.attrs.URL = "https://ci.test/runs/1"

	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt).
		withRepository("Acme/Checkout")
	// The started report's step ran late, so it is received after the succeeded report.
	started.receivedAt = deploymentFinishedAt.Add(time.Minute)
	succeeded.attrs.StartedAt = &deploymentStartedAt
	succeeded.attrs.Sha = "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392"
	succeeded.attrs.Version = "v1.42.0"

	orders := map[string][]deploymentReportFixture{
		"started first":   {started, succeeded},
		"succeeded first": {succeeded, started},
	}
	for name, order := range orders {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newProjectionServiceFixture(ctx, tdb)
			service := f.projectionService()

			f.receiveDeploymentReports(ctx, service, order...)

			deployment := f.onlyDeployment(ctx)
			expected := succeeded.attrs
			expected.EnvironmentScope = f.watchedScope(ctx)
			s.Equal(expected, s.deploymentAttributes(deployment))
			s.True(deploymentFinishedAt.Equal(deployment.OccurredAt))
			s.Empty(s.deploymentAttributes(deployment).URL, "fields omitted by the latest snapshot are absent")

			// Graph evidence is kept for every report.
			queryReportEvidence := tdb.Client(ctx).KnowledgeEvidence.Query().
				Where(ke.Assertion(projections.AssertionDeploymentService))
			reportEvidence, countErr := queryReportEvidence.Count(ctx)
			s.Require().NoError(countErr)
			s.Equal(2, reportEvidence)
		})
	}
}

func (s *ProjectionServiceSuite) TestLaterFinishedReportWinsInEitherProcessingOrder() {
	later := deploymentFinishedAt.Add(time.Minute)
	// The report later by deployment time is received first: deployment time decides, not receipt.
	receivedInReverse := func(status string, finishedAt time.Time) deploymentReportFixture {
		report := s.finishedReport(status, finishedAt)
		report.receivedAt = later.Add(time.Hour).Add(-finishedAt.Sub(deploymentFinishedAt))
		return report
	}

	cases := map[string]struct {
		reports  []deploymentReportFixture
		expected string
	}{
		"failed later, succeeded processed first": {
			reports: []deploymentReportFixture{
				receivedInReverse(projections.DeploymentStatusSucceeded, deploymentFinishedAt),
				receivedInReverse(projections.DeploymentStatusFailed, later),
			},
			expected: projections.DeploymentStatusFailed,
		},
		"failed later, failed processed first": {
			reports: []deploymentReportFixture{
				receivedInReverse(projections.DeploymentStatusFailed, later),
				receivedInReverse(projections.DeploymentStatusSucceeded, deploymentFinishedAt),
			},
			expected: projections.DeploymentStatusFailed,
		},
		"succeeded later, failed processed first": {
			reports: []deploymentReportFixture{
				receivedInReverse(projections.DeploymentStatusFailed, deploymentFinishedAt),
				receivedInReverse(projections.DeploymentStatusSucceeded, later),
			},
			expected: projections.DeploymentStatusSucceeded,
		},
		"succeeded later, succeeded processed first": {
			reports: []deploymentReportFixture{
				receivedInReverse(projections.DeploymentStatusSucceeded, later),
				receivedInReverse(projections.DeploymentStatusFailed, deploymentFinishedAt),
			},
			expected: projections.DeploymentStatusSucceeded,
		},
	}
	for name, tc := range cases {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newProjectionServiceFixture(ctx, tdb)
			service := f.projectionService()

			f.receiveDeploymentReports(ctx, service, tc.reports...)

			deployment := f.onlyDeployment(ctx)
			s.Equal(tc.expected, s.deploymentAttributes(deployment).Status)
			s.True(later.Equal(deployment.OccurredAt))
		})
	}
}

func (s *ProjectionServiceSuite) TestReportsAtTheSameTimeGoToTheLastProcessed() {
	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
	succeeded.attrs.Version = "v1.42.0"
	failed := s.finishedReport(projections.DeploymentStatusFailed, deploymentFinishedAt)
	failed.attrs.Version = "v1.43.0"

	cases := map[string]struct {
		order           []deploymentReportFixture
		expectedStatus  string
		expectedVersion string
	}{
		"failed processed last":    {order: []deploymentReportFixture{succeeded, failed}, expectedStatus: "failed", expectedVersion: "v1.43.0"},
		"succeeded processed last": {order: []deploymentReportFixture{failed, succeeded}, expectedStatus: "succeeded", expectedVersion: "v1.42.0"},
	}
	for name, tc := range cases {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newProjectionServiceFixture(ctx, tdb)
			service := f.projectionService()

			f.receiveDeploymentReports(ctx, service, tc.order...)

			attributes := s.deploymentAttributes(f.onlyDeployment(ctx))
			s.Equal(tc.expectedStatus, attributes.Status)
			s.Equal(tc.expectedVersion, attributes.Version)
		})
	}
}

func (s *ProjectionServiceSuite) TestRedeliveredReportAddsNothing() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt).
		withRepository("acme/checkout")
	succeeded.attrs.Version = "v1.42.0"
	f.receiveDeploymentReports(ctx, service, succeeded)
	before := f.onlyDeployment(ctx)
	evidenceBefore, beforeErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
	s.Require().NoError(beforeErr)

	// A later delivery of a report with the same status is a duplicate, even with other fields changed.
	redelivered := succeeded
	redelivered.receivedAt = deploymentFinishedAt.Add(time.Minute)
	redelivered.attrs.Version = "v1.43.0"
	p := f.newDeploymentPipeline(service)
	redeliveredID := p.persist(ctx, redelivered)

	s.Nil(redeliveredID, "the pipeline drops the redelivered report")
	after := f.onlyDeployment(ctx)
	s.Equal(before.LatestEventID, after.LatestEventID)
	s.Equal("v1.42.0", s.deploymentAttributes(after).Version)
	evidenceAfter, afterErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
	s.Require().NoError(afterErr)
	s.Equal(evidenceBefore, evidenceAfter)
}

func (s *ProjectionServiceSuite) TestDeploymentProjection() {
	for _, status := range []string{projections.DeploymentStatusStarted, projections.DeploymentStatusSucceeded, projections.DeploymentStatusFailed} {
		s.Run(status, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newProjectionServiceFixture(ctx, tdb)
			service := f.projectionService()
			report := s.finishedReport(status, deploymentFinishedAt).withRepository("acme/checkout")
			f.receiveDeploymentReports(ctx, service, report)
			point := f.onlyDeployment(ctx)
			s.Equal(status, s.deploymentAttributes(point).Status)
			services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
			repositories := f.entitiesOfKind(ctx, kne.CategoryCode, knowledgegraph.EntityKindRepository)
			s.Require().Len(services, 1)
			s.Require().Len(repositories, 1)
			f.assertInvolvement(ctx, projections.AssertionDeploymentService, services[0].ID, 1)
			f.assertInvolvement(ctx, projections.AssertionDeploymentRepository, repositories[0].ID, 1)
		})
	}
}

func (s *ProjectionServiceSuite) TestDeploymentAndAlertObserveOneService() {
	deployment := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)

	s.Run("alert first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.projectServiceAlert(ctx, service, "alertmanager-installation", "Checkout_API")
		f.receiveDeploymentReports(ctx, service, deployment)

		f.assertDeploymentAndAlertShareService(ctx)
	})

	s.Run("deployment first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.receiveDeploymentReports(ctx, service, deployment)
		f.projectServiceAlert(ctx, service, "alertmanager-installation", "Checkout_API")

		f.assertDeploymentAndAlertShareService(ctx)
	})
}

func (f *projectionServiceFixture) assertDeploymentAndAlertShareService(ctx context.Context) {
	services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
	f.s.Require().Len(services, 1)
	observes := f.relationshipsOf(ctx, knr.PredicateObserves)
	f.s.Require().Len(observes, 1)
	f.s.Equal(services[0].ID, observes[0].TargetEntityID)
	f.assertInvolvement(ctx, projections.AssertionDeploymentService, services[0].ID, 1)
}

func (s *ProjectionServiceSuite) TestDeploymentAndGithubResolveToOneRepository() {
	deployment := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt).
		withRepository("acme/checkout")
	githubCheckout := s.githubRepositoryObservation("42", "Acme/Checkout", "acme/checkout")

	s.Run("deployment first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.receiveDeploymentReports(ctx, service, deployment)
		s.Require().NoError(f.projectGithubChange(ctx, service, "change:42:abc123", githubCheckout))

		f.assertDeploymentAndGithubShareRepository(ctx)
	})

	s.Run("GitHub first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		s.Require().NoError(f.projectGithubChange(ctx, service, "change:42:abc123", githubCheckout))
		f.receiveDeploymentReports(ctx, service, deployment)

		f.assertDeploymentAndGithubShareRepository(ctx)
	})
}

func (f *projectionServiceFixture) assertDeploymentAndGithubShareRepository(ctx context.Context) {
	repositories := f.entitiesOfKind(ctx, kne.CategoryCode, knowledgegraph.EntityKindRepository)
	f.s.Require().Len(repositories, 1)
	f.assertInvolvement(ctx, projections.AssertionDeploymentRepository, repositories[0].ID, 1)
	f.assertInvolvement(ctx, projections.AssertionChangeRepository, repositories[0].ID, 1)
}

func (s *ProjectionServiceSuite) TestDeploymentPinsTheFirstReportsEnvironmentScope() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	started := s.startedReport()
	started.attrs.EnvironmentScope = f.watchedScope(ctx)
	eu := s.CreateEnvironmentSegment(ctx, tdb, s.ProductionEnvironmentID(ctx, tdb), nil, "EU")
	started.attrs.EnvironmentScope.Resolved.EnvironmentSegmentID = &eu
	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
	// The installation's aliases changed between the reports: the rollout keeps the environment and segment it
	// started in.
	succeeded.attrs.EnvironmentScope = f.passiveScope(ctx)

	f.receiveDeploymentReports(ctx, service, started, succeeded)

	deployment := f.onlyDeployment(ctx)
	s.Equal(projections.DeploymentStatusSucceeded, s.deploymentAttributes(deployment).Status, "a passive report updates a recorded deployment")
	s.Equal(s.ProductionEnvironmentID(ctx, tdb), deployment.EnvironmentID)
	s.Equal(&eu, deployment.EnvironmentSegmentID)
}

func (s *ProjectionServiceSuite) TestDeploymentRecordsInAnEnvironmentArchivedAfterReceipt() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	started := s.startedReport()
	started.attrs.EnvironmentScope = f.passiveScope(ctx)
	started.attrs.EnvironmentScope.Resolved.WatchMode = environment.WatchModeWatched
	archive := tdb.Client(ctx).Environment.UpdateOneID(started.attrs.EnvironmentScope.Resolved.EnvironmentID).SetArchivedAt(time.Now())
	s.Require().NoError(archive.Exec(ctx))

	f.receiveDeploymentReports(ctx, service, started)

	s.Equal(started.attrs.EnvironmentScope.Resolved.EnvironmentID, f.onlyDeployment(ctx).EnvironmentID)
}

func (s *ProjectionServiceSuite) TestUnresolvedDeploymentChangesNothing() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	f.receiveDeploymentReports(ctx, service, s.startedReport())
	evidenceBefore, beforeErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
	s.Require().NoError(beforeErr)

	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
	succeeded.attrs.EnvironmentScope = rez.EventEnvironmentScope{Reported: rez.ReportedEnvironmentScope{Environment: "unknown"}}
	f.receiveDeploymentReports(ctx, service, succeeded)

	deployment := f.onlyDeployment(ctx)
	s.Equal(projections.DeploymentStatusStarted, s.deploymentAttributes(deployment).Status)
	evidenceAfter, afterErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
	s.Require().NoError(afterErr)
	s.Equal(evidenceBefore, evidenceAfter, "the report writes nothing to the graph")
}

func (s *ProjectionServiceSuite) TestDeploymentOutsideAWatchedEnvironmentRecordsNothingNew() {
	envScopes := map[string]func(f *projectionServiceFixture, ctx context.Context) rez.EventEnvironmentScope{
		"passive": (*projectionServiceFixture).passiveScope,
		"unresolved": func(*projectionServiceFixture, context.Context) rez.EventEnvironmentScope {
			return rez.EventEnvironmentScope{Reported: rez.ReportedEnvironmentScope{Environment: "unknown"}}
		},
	}
	for name, envScope := range envScopes {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newProjectionServiceFixture(ctx, tdb)
			service := f.projectionService()
			report := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
			report.attrs.EnvironmentScope = envScope(f, ctx)

			f.receiveDeploymentReports(ctx, service, report)

			points, pointsErr := tdb.Client(ctx).ChangePoint.Query().Count(ctx)
			s.Require().NoError(pointsErr)
			s.Zero(points)
			evidence, evidenceErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
			s.Require().NoError(evidenceErr)
			s.Zero(evidence, "the report writes nothing to the graph")
		})
	}
}

func (f *projectionServiceFixture) deploymentDetails(ctx context.Context, point *ent.ChangePoint) *ent.DeploymentChangeDetails {
	details, queryErr := f.tdb.Client(ctx).ChangePoint.QueryDeploymentDetails(point).Only(ctx)
	f.s.Require().NoError(queryErr)
	return details
}

func (s *ProjectionServiceSuite) TestLateStartKeepsTheFinishedReport() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	started := s.startedReport().
		withRepository("acme/checkout")
	started.attrs.Sha = "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392"
	started.attrs.Version = "v1.42.0"
	// The finish states only its status; its start webhook is received two minutes after it.
	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
	started.receivedAt = deploymentFinishedAt.Add(2 * time.Minute)

	f.receiveDeploymentReports(ctx, service, succeeded)
	finished := f.onlyDeployment(ctx)
	involvementBefore, beforeErr := tdb.Client(ctx).ChangePointInvolvement.Query().IDs(ctx)
	s.Require().NoError(beforeErr)

	f.receiveDeploymentReports(ctx, service, started)

	deployment := f.onlyDeployment(ctx)
	s.Equal(finished.LatestEventID, deployment.LatestEventID, "the finished report stays the latest")
	involvementAfter, afterErr := tdb.Client(ctx).ChangePointInvolvement.Query().IDs(ctx)
	s.Require().NoError(afterErr)
	s.ElementsMatch(involvementBefore, involvementAfter, "the finished report's involvement stays")
	details := f.deploymentDetails(ctx, deployment)
	s.Require().NotNil(details.StartedAt)
	s.True(deploymentStartedAt.Equal(*details.StartedAt))
	s.Require().NotNil(details.FinishedAt)
	s.True(deploymentFinishedAt.Equal(*details.FinishedAt))
	s.Equal(dcd.RolloutStatusSucceeded, details.RolloutStatus)
	s.Equal(&started.attrs.Sha, details.RevisionSha, "the start's revision fills in the status-only finish")
	s.Equal(&started.attrs.Version, details.VersionLabel)
	repositories := f.entitiesOfKind(ctx, kne.CategoryCode, knowledgegraph.EntityKindRepository)
	s.Require().Len(repositories, 1)
	s.Equal(&repositories[0].ID, details.RepoEntityID)
}

func (s *ProjectionServiceSuite) TestPassivePhaseMergesIntoTheWatchedRollout() {
	for name, finishFirst := range map[string]bool{"start projected first": false, "finish projected first": true} {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newProjectionServiceFixture(ctx, tdb)
			service := f.projectionService()
			started := s.startedReport()
			started.attrs.EnvironmentScope = f.watchedScope(ctx)
			// The environment moved to passive before the finish was received.
			succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
			succeeded.attrs.EnvironmentScope = f.watchedScope(ctx)
			succeeded.attrs.EnvironmentScope.Resolved.WatchMode = environment.WatchModePassive
			p := f.newDeploymentPipeline(service)
			startedID, succeededID := p.persist(ctx, started), p.persist(ctx, succeeded)
			s.Require().NotNil(startedID)
			s.Require().NotNil(succeededID)

			if finishFirst {
				p.project(ctx, *succeededID)
				points, pointsErr := tdb.Client(ctx).ChangePoint.Query().Count(ctx)
				s.Require().NoError(pointsErr)
				s.Zero(points, "a passive phase alone records nothing, though a watched phase was received")
				p.project(ctx, *startedID)
			} else {
				p.project(ctx, *startedID)
				p.project(ctx, *succeededID)
			}

			deployment := f.onlyDeployment(ctx)
			s.Equal(*succeededID, deployment.LatestEventID)
			details := f.deploymentDetails(ctx, deployment)
			s.Equal(dcd.RolloutStatusSucceeded, details.RolloutStatus)
			s.Require().NotNil(details.StartedAt)
			s.True(deploymentStartedAt.Equal(*details.StartedAt))
			s.Require().NotNil(details.FinishedAt)
			s.True(deploymentFinishedAt.Equal(*details.FinishedAt))
			services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
			s.Require().Len(services, 1)
			f.assertInvolvement(ctx, projections.AssertionDeploymentService, services[0].ID, 2)
		})
	}
}

func (s *ProjectionServiceSuite) TestRolloutIsPinnedWhereItsCreatingPhaseWasReceived() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	productionID := s.ProductionEnvironmentID(ctx, tdb)
	us := s.CreateEnvironmentSegment(ctx, tdb, productionID, nil, "US")
	eu := s.CreateEnvironmentSegment(ctx, tdb, productionID, nil, "EU")
	started := s.startedReport()
	started.attrs.EnvironmentScope = f.watchedScope(ctx)
	started.attrs.EnvironmentScope.Resolved.EnvironmentSegmentID = &us
	// The installation's aliases changed between the reports.
	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
	succeeded.attrs.EnvironmentScope = f.watchedScope(ctx)
	succeeded.attrs.EnvironmentScope.Resolved.EnvironmentSegmentID = &eu
	p := f.newDeploymentPipeline(service)
	startedID, succeededID := p.persist(ctx, started), p.persist(ctx, succeeded)
	s.Require().NotNil(startedID)
	s.Require().NotNil(succeededID)

	// The finish is projected first, though the start was received first.
	p.project(ctx, *succeededID)
	p.project(ctx, *startedID)

	deployment := f.onlyDeployment(ctx)
	s.Equal(&eu, deployment.EnvironmentSegmentID)
	details := f.deploymentDetails(ctx, deployment)
	s.Require().NotNil(details.StartedAt)
	s.True(deploymentStartedAt.Equal(*details.StartedAt), "the start received earlier merged in when the finish created the rollout")
}

func (s *ProjectionServiceSuite) TestRollbackRevertsTheDeploymentItSuperseded() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	productionID := s.ProductionEnvironmentID(ctx, tdb)
	us := s.CreateEnvironmentSegment(ctx, tdb, productionID, nil, "US")
	eu := s.CreateEnvironmentSegment(ctx, tdb, productionID, nil, "EU")
	const (
		previousSha = "1111111111111111111111111111111111111111"
		releaseSha  = "2222222222222222222222222222222222222222"
	)
	deployed := func(run string, segment uuid.UUID, sha string, status string, offset time.Duration) deploymentReportFixture {
		finishedAt := deploymentFinishedAt.Add(offset)
		report := s.finishedReport(status, finishedAt)
		report.attrs.ExternalID = run
		report.attrs.Sha = sha
		report.attrs.EnvironmentScope = f.watchedScope(ctx)
		report.attrs.EnvironmentScope.Resolved.EnvironmentSegmentID = &segment
		return report
	}
	f.receiveDeploymentReports(ctx, service,
		deployed("us-1", us, previousSha, projections.DeploymentStatusSucceeded, 0),
		deployed("eu-1", eu, previousSha, projections.DeploymentStatusSucceeded, 0),
		deployed("us-2", us, releaseSha, projections.DeploymentStatusSucceeded, time.Hour),
		deployed("eu-2", eu, releaseSha, projections.DeploymentStatusSucceeded, time.Hour),
		deployed("eu-3", eu, previousSha, projections.DeploymentStatusSucceeded, 2*time.Hour),
		// Redeploying the running revision reverts nothing.
		deployed("us-3", us, releaseSha, projections.DeploymentStatusSucceeded, 2*time.Hour),
	)

	reverts := map[string]*uuid.UUID{}
	ids := map[string]uuid.UUID{}
	points, queryErr := tdb.Client(ctx).ChangePoint.Query().WithDeploymentDetails().All(ctx)
	s.Require().NoError(queryErr)
	for _, point := range points {
		run := strings.TrimPrefix(point.ProviderResourceRef, testDeploymentRefPrefix)
		ids[run] = point.ID
		reverts[run] = point.Edges.DeploymentDetails.RevertsChangePointID
	}
	s.Require().Len(points, 6)
	for run, reverted := range reverts {
		if run == "eu-3" {
			s.Equal(ids["eu-2"], *reverted, "the rollback reverts the segment's release")
		} else {
			s.Nil(reverted, "%s reverts nothing", run)
		}
	}
}

func (s *ProjectionServiceSuite) TestSubjectlessFinishMergesIntoItsRollout() {
	started := s.startedReport()
	// The finish reports only its status: it names no service.
	succeeded := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt)
	succeeded.attrs.Service = nil

	s.Run("alone it records nothing", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.receiveDeploymentReports(ctx, service, succeeded)

		points, pointsErr := tdb.Client(ctx).ChangePoint.Query().Count(ctx)
		s.Require().NoError(pointsErr)
		s.Zero(points, "no phase names what was deployed")
	})

	for name, order := range map[string][]deploymentReportFixture{
		"start first":  {started, succeeded},
		"finish first": {succeeded, started},
	} {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newProjectionServiceFixture(ctx, tdb)
			service := f.projectionService()

			f.receiveDeploymentReports(ctx, service, order...)

			deployment := f.onlyDeployment(ctx)
			s.Equal(projections.DeploymentStatusSucceeded, s.deploymentAttributes(deployment).Status, "the finish is the latest")
			s.Equal(dcd.RolloutStatusSucceeded, f.deploymentDetails(ctx, deployment).RolloutStatus)
			involvement, involvementErr := tdb.Client(ctx).ChangePointInvolvement.Query().WithEvidence().All(ctx)
			s.Require().NoError(involvementErr)
			s.Require().Len(involvement, 1)
			s.Equal(projections.RoleChangedSubject, involvement[0].Role)
			s.NotEqual(deployment.LatestEventID, involvement[0].Edges.Evidence.EventID, "the start's service evidence is kept")
		})
	}
}

func (s *ProjectionServiceSuite) TestRollbacksReconcileAsTheHistoryChanges() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	const (
		previousSha = "1111111111111111111111111111111111111111"
		releaseSha  = "2222222222222222222222222222222222222222"
	)
	deployed := func(run string, sha string, offset time.Duration) deploymentReportFixture {
		report := s.finishedReport(projections.DeploymentStatusSucceeded, deploymentFinishedAt.Add(offset))
		report.attrs.ExternalID = run
		report.attrs.Sha = sha
		return report
	}
	reverts := func() map[string]string {
		points, queryErr := tdb.Client(ctx).ChangePoint.Query().WithDeploymentDetails().All(ctx)
		s.Require().NoError(queryErr)
		runs := map[uuid.UUID]string{}
		for _, point := range points {
			runs[point.ID] = strings.TrimPrefix(point.ProviderResourceRef, testDeploymentRefPrefix)
		}
		result := map[string]string{}
		for _, point := range points {
			if reverted := point.Edges.DeploymentDetails.RevertsChangePointID; reverted != nil {
				result[runs[point.ID]] = runs[*reverted]
			}
		}
		return result
	}

	f.receiveDeploymentReports(ctx, service, deployed("1", previousSha, 0), deployed("3", previousSha, 2*time.Hour))
	s.Empty(reverts(), "redeploying the running revision reverts nothing")

	// The release between them is reported late.
	f.receiveDeploymentReports(ctx, service, deployed("2", releaseSha, time.Hour))
	s.Equal(map[string]string{"3": "2"}, reverts(), "a late earlier deployment makes the later one a rollback")

	// A redeploy of the earlier revision is reported between the release and the rollback.
	f.receiveDeploymentReports(ctx, service, deployed("2b", previousSha, 90*time.Minute))
	s.Equal(map[string]string{"2b": "2"}, reverts(), "the rollback moves to the new predecessor's successor, and the stale link is cleared")

	// A deployment from another repository is in another history.
	f.receiveDeploymentReports(ctx, service,
		deployed("4", previousSha, 3*time.Hour).withRepository("acme/other"),
		deployed("5", releaseSha, 4*time.Hour),
	)
	s.Equal(map[string]string{"2b": "2", "5": "3"}, reverts(), "5 follows 3 in its repository's history, not 4")
}

func (s *ProjectionServiceSuite) TestMergingServicesReconcilesTheirRollbacks() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	const (
		previousSha = "1111111111111111111111111111111111111111"
		releaseSha  = "2222222222222222222222222222222222222222"
	)
	deployed := func(serviceName string, run string, sha string, offset time.Duration) deploymentReportFixture {
		finishedAt := deploymentFinishedAt.Add(offset)
		report := s.newDeploymentReport(projections.DeploymentStatusSucceeded, finishedAt, serviceName)
		report.attrs.FinishedAt = &finishedAt
		report.attrs.ExternalID = run
		report.attrs.Sha = sha
		return report
	}
	reverts := func() map[string]string {
		points, queryErr := tdb.Client(ctx).ChangePoint.Query().WithDeploymentDetails().All(ctx)
		s.Require().NoError(queryErr)
		runs := map[uuid.UUID]string{}
		for _, point := range points {
			runs[point.ID] = strings.TrimPrefix(point.ProviderResourceRef, testDeploymentRefPrefix)
		}
		result := map[string]string{}
		for _, point := range points {
			if reverted := point.Edges.DeploymentDetails.RevertsChangePointID; reverted != nil {
				result[runs[point.ID]] = runs[*reverted]
			}
		}
		return result
	}
	f.receiveDeploymentReports(ctx, service,
		deployed("checkout-api", "1", previousSha, 0),
		deployed("checkout-api", "2", releaseSha, time.Hour),
		deployed("checkout-api", "4", previousSha, 3*time.Hour),
		// The same service, deployed under another name.
		deployed("checkout", "3", previousSha, 2*time.Hour),
	)
	s.Equal(map[string]string{"4": "2"}, reverts(), "before the merge, each name has its own history")

	proposal, proposalErr := tdb.Client(ctx).KnowledgeProposal.Query().Only(ctx)
	s.Require().NoError(proposalErr)
	services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
	s.Require().Len(services, 2)
	merge := rez.MergeEntitiesParams{
		ProposalID: proposal.ID,
		EntityIDs:  [2]uuid.UUID{services[0].ID, services[1].ID},
	}
	_, mergeErr := f.ingestionService().MergeEntities(ctx, merge)
	s.Require().NoError(mergeErr)

	s.Equal(map[string]string{"3": "2"}, reverts(), "the merged deployment rolls back the release, and the redeploy after it reverts nothing")
}
