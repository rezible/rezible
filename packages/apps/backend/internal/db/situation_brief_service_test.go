package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentmessage"
	"github.com/rezible/rezible/ent/agentturn"
	ale "github.com/rezible/rezible/ent/alertepisode"
	ali "github.com/rezible/rezible/ent/alertinstance"
	aie "github.com/rezible/rezible/ent/alertinstanceevent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	kela "github.com/rezible/rezible/ent/knowledgeentitylinkingattribute"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	"github.com/rezible/rezible/ent/predicate"
	provread "github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitjudg "github.com/rezible/rezible/ent/situationjudgment"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
	aimocks "github.com/rezible/rezible/test/mocks/pkg/ai"
)

type SituationBriefServiceSuite struct {
	dbTestSuite
}

func TestSituationBriefServiceSuite(t *testing.T) {
	suite.Run(t, &SituationBriefServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// briefOpenedAt is when the brief tests' situations open: changesAt(0), so deployments use the same times as
// the changes tests.
var briefOpenedAt = changesTestStart

type situationBriefServiceFixture struct {
	s          *SituationBriefServiceSuite
	tdb        rez.Database
	clock      *test.Clock
	knowledge  *KnowledgeGraphIngestionService
	alerts     *AlertService
	situations *SituationService
	proposals  *KnowledgeProposalService
	// installed are the organization's installations, each with only its capabilities.
	installed []rez.InstalledIntegration
	// lookups are the changes lookups made, in order. A lookup of failingLookup fails.
	lookups       []rez.ListServiceChangesParams
	failingLookup uuid.UUID
	briefs        *SituationBriefService
	// deployments reports deployments and merges through the changes tests' helpers.
	deployments  *ServiceChangesSuite
	changesSetup *serviceChangesFixture
	// alertSegment is the segment of the alerts openSituation records, and alertExpression the expression
	// they state.
	alertSegment    *uuid.UUID
	alertExpression string
}

// install adds an installation of provider with only the given capabilities.
func (f *situationBriefServiceFixture) install(provider string, capabilities ...string) {
	intg := &ent.Integration{ID: uuid.New(), Provider: provider, Name: provider}
	f.installed = append(f.installed, &briefInstallation{intg: intg, capabilities: capabilities})
}

func resolutions(installed ...rez.InstalledIntegration) []rez.InstallationResolution {
	resolved := make([]rez.InstallationResolution, len(installed))
	for index, ii := range installed {
		resolved[index] = rez.InstallationResolution{ID: ii.Integration().ID, Installation: ii}
	}
	return resolved
}

// installedIntegrations serves the installations in installed, read on each call so later installs are visible.
func (s *dbTestSuite) installedIntegrations(installed *[]rez.InstalledIntegration) *mocks.MockIntegrationService {
	service := mocks.NewMockIntegrationService(s.T())
	service.EXPECT().
		ResolveInstalled(mock.Anything).
		RunAndReturn(func(context.Context) ([]rez.InstallationResolution, error) {
			return resolutions(*installed...), nil
		}).
		Maybe()
	service.EXPECT().
		GetInstalledIntegration(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, id uuid.UUID) (rez.InstalledIntegration, error) {
			for _, ii := range *installed {
				if ii.Integration().ID == id {
					return ii, nil
				}
			}
			return nil, fmt.Errorf("%w: integration installation %s", errs.ErrNotFound, id)
		}).
		Maybe()
	return service
}

type briefInstallation struct {
	intg         *ent.Integration
	capabilities []string
}

func (b *briefInstallation) Integration() *ent.Integration             { return b.intg }
func (b *briefInstallation) Config() rez.IntegrationInstallationConfig { return nil }
func (b *briefInstallation) Capabilities() []string                    { return b.capabilities }

// briefLogReader is an installation that can read logs.
type briefLogReader struct {
	*briefInstallation
}

func (s *SituationBriefServiceSuite) newBriefLogReader() *briefLogReader {
	intg := &ent.Integration{ID: uuid.New(), Provider: "provider-c", Name: "provider-c"}
	return &briefLogReader{briefInstallation: &briefInstallation{intg: intg, capabilities: []string{"logs"}}}
}

func (b *briefLogReader) SearchLogs(context.Context, integrations.LogSearchParams) (*integrations.LogSearchResult, error) {
	return &integrations.LogSearchResult{}, nil
}

func (b *briefLogReader) CountLogs(context.Context, integrations.LogCountParams) (*integrations.LogCountResult, error) {
	return &integrations.LogCountResult{}, nil
}

func (b *briefLogReader) CheckLogsAvailable() error {
	return nil
}

func (b *briefLogReader) LogServiceName(service integrations.LogService) integrations.LogServiceName {
	return integrations.LogServiceName{Value: service.DisplayName}
}

// briefMetricReader is an installation that can read metrics.
type briefMetricReader struct {
	*briefInstallation
}

func (s *SituationBriefServiceSuite) newBriefMetricReader() *briefMetricReader {
	intg := &ent.Integration{ID: uuid.New(), Provider: "provider-d", Name: "provider-d"}
	return &briefMetricReader{briefInstallation: &briefInstallation{intg: intg}}
}

func (b *briefMetricReader) ListMetricNames(context.Context, integrations.MetricNamesParams) (*integrations.MetricNamesResult, error) {
	return &integrations.MetricNamesResult{}, nil
}

func (b *briefMetricReader) QueryMetricRange(context.Context, integrations.MetricRangeParams) (*integrations.MetricRangeResult, error) {
	return &integrations.MetricRangeResult{}, nil
}

func (b *briefMetricReader) ListAlertingRules(context.Context, string) ([]integrations.AlertingRule, error) {
	return nil, nil
}

func (b *briefMetricReader) CheckMetricsAvailable() error {
	return nil
}

func (s *SituationBriefServiceSuite) newSituationBriefServiceFixture(ctx context.Context, tdb rez.Database) *situationBriefServiceFixture {
	f := &situationBriefServiceFixture{
		s:           s,
		tdb:         tdb,
		clock:       test.NewClock(briefOpenedAt.Add(2 * time.Hour)),
		deployments: &ServiceChangesSuite{},
	}
	f.deployments.SetT(s.T())
	f.changesSetup = f.deployments.newServiceChangesFixture(ctx, tdb)
	changes := mocks.NewMockChangePointService(s.T())
	changes.EXPECT().
		ListServiceChanges(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, params rez.ListServiceChangesParams) (*rez.ServiceChanges, error) {
			f.lookups = append(f.lookups, params)
			if params.ServiceEntityID == f.failingLookup {
				return nil, errors.New("lookup failed")
			}
			return f.changesSetup.changes.ListServiceChanges(ctx, params)
		}).
		Maybe()
	changes.EXPECT().
		ListChangePoints(mock.Anything, mock.Anything).
		RunAndReturn(f.changesSetup.changes.ListChangePoints).
		Maybe()

	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	knowledgeQuery, queryErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(queryErr)
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, NewSituationObservationService(f.clock, jobService), f.s.mergingChangePoints(f.tdb))
	s.Require().NoError(knowledgeErr)
	analyses, analysesErr := NewSystemAnalysisService(tdb)
	s.Require().NoError(analysesErr)
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, f.clock, tdb, jobService, NewSituationObservationService(f.clock, jobService))
	s.Require().NoError(alertsErr)
	messageQueue := mocks.NewMockMessageQueue(s.T())
	agentSessions, agentSessionsErr := NewAiAgentSessionService(tdb, jobService, messageQueue)
	s.Require().NoError(agentSessionsErr)
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		Return(nil).
		Maybe()
	investigations := NewInvestigationService(tdb, agentSessions, jobService, messageQueue, analyses)
	// The model judge is off, so its workflow never runs.
	offJudge := aimocks.NewMockAiWorkflow[rezai.SituationJudgeInput, rezai.SituationJudgeOutput](s.T())
	situations, situationsErr := NewSituationService(rez.SituationsConfig{}, tdb, f.clock, jobService, messageQueue, investigations, agentSessions, analyses, knowledgeQuery, offJudge, []rez.SituationObservationSource{NewAlertEpisodeObservationSource(tdb, f.clock)})
	s.Require().NoError(situationsErr)
	knowledgeAliases, aliasesErr := NewKnowledgeEntityAliasService(tdb, nil)
	s.Require().NoError(aliasesErr)
	proposals, proposalsErr := NewKnowledgeProposalService(tdb, knowledge, knowledgeAliases, nil)
	s.Require().NoError(proposalsErr)

	briefs, briefsErr := NewSituationBriefService(tdb, f.clock, changes, proposals, s.installedIntegrations(&f.installed), situations, nil, nil, knowledgeQuery)
	s.Require().NoError(briefsErr)

	f.knowledge = knowledge
	f.alerts = alerts
	f.situations = situations
	f.proposals = proposals
	f.briefs = briefs
	return f
}

// serviceRef is a service as the alerting provider names it, linked to deployments by its normalized name.
func (s *SituationBriefServiceSuite) serviceRef(name string) rez.KnowledgeEntityRef {
	return s.containerRef("service", name)
}

func (s *SituationBriefServiceSuite) containerRef(kind string, name string) rez.KnowledgeEntityRef {
	ref := rez.KnowledgeEntityRef{
		Category: kne.CategoryContainer,
		Kind:     kind,
		ProviderResourceRef: rez.ProviderResourceRef{
			Provider:          "provider-a",
			ProviderNamespace: "alerts",
			ResourceRef:       kind + ":" + name,
		},
	}
	if kind == projections.EntityKindService {
		ref.LinkingAttributes = projections.LinkingAttributes{
			projections.LinkingAttributeServiceName: projections.NormalizeString(name),
		}
	}
	return ref
}

// openSituation records a firing alert at briefOpenedAt observing the entities, and opens a situation with it.
func (f *situationBriefServiceFixture) openSituation(ctx context.Context, entities ...rez.KnowledgeEntityRef) *ent.Situation {
	definition := "alert-" + uuid.NewString()
	event := f.alertEvent(ctx, definition, f.alertExpression, true, briefOpenedAt, briefOpenedAt)

	definitionRef := rez.KnowledgeEntityRef{
		Category: kne.CategorySignal,
		Kind:     "alert",
		ProviderResourceRef: rez.ProviderResourceRef{
			Provider:          "provider-a",
			ProviderNamespace: "alerts",
			ResourceRef:       "alert:" + definition,
		},
	}
	observed := func(entity *rez.KnowledgeEntityRef) rez.KnowledgeEvidenceRef {
		_, name, _ := strings.Cut(entity.ProviderResourceRef.ResourceRef, ":")
		return rez.KnowledgeEvidenceRef{
			Authority:    schematypes.KnowledgeAuthorityDeclared,
			Kind:         ke.KindObserved,
			Assertion:    "observed",
			EffectiveAt:  briefOpenedAt,
			SubjectState: schematypes.KnowledgeGraphSubjectState{DisplayName: name},
			Subject:      rez.KnowledgeSubjectRef{Entity: entity},
		}
	}
	evidence := []rez.KnowledgeEvidenceRef{observed(&definitionRef)}
	for _, entity := range entities {
		evidence = append(evidence, observed(&entity))
	}
	f.s.Require().NoError(f.knowledge.IngestEvidence(ctx, event, evidence...))
	definitionAlias, aliasErr := f.knowledge.ResolveInternalSubject(ctx, rez.KnowledgeSubjectRef{Entity: &definitionRef})
	f.s.Require().NoError(aliasErr)

	record := rez.RecordAlertInstanceParams{
		Event:      event,
		Definition: rez.AlertDefinitionValues{KnowledgeEntityID: *definitionAlias.EntityID, Title: definition, Expression: f.alertExpression},
		Instance: rez.AlertInstanceValues{
			InstanceID:           definition,
			EnvironmentID:        f.s.ProductionEnvironmentID(ctx, f.tdb),
			EnvironmentSegmentID: f.alertSegment,
			Severity:             schematypes.SignalSeverityCritical,
			Firing:               true,
			StartedAt:            briefOpenedAt,
		},
	}
	_, recordErr := f.alerts.RecordAlertInstance(ctx, record)
	f.s.Require().NoError(recordErr)
	queryEpisode := f.tdb.Client(ctx).AlertEpisode.Query().
		Where(ale.HasInstancesWith(ali.HasEventsWith(aie.EventID(event.ID))))
	episode, episodeErr := queryEpisode.Only(ctx)
	f.s.Require().NoError(episodeErr)
	// Processing stores the episode's entities before anything reads them; the situation is opened by hand.
	ref := rez.SituationObservationRef{AlertEpisodeID: episode.ID}
	observations, loadErr := f.situations.LoadObservations(ctx, []rez.SituationObservationRef{ref}, rez.LoadSituationObservationsOptions{})
	f.s.Require().NoError(loadErr)
	f.s.Require().NoError(f.situations.storeObservationScope(ctx, observations[ref]))

	params := rez.CreateSituationParams{
		Title:        "Checkout errors",
		Observations: f.s.episodeRefs(episode.ID),
	}
	created, createErr := f.situations.CreateSituation(ctx, params)
	f.s.Require().NoError(createErr)
	f.s.Require().True(briefOpenedAt.Equal(created.OpenedAt))
	return created
}

// alertEvent stores a notification of the definition's alert stating the expression, as an alert projection
// stores it.
func (f *situationBriefServiceFixture) alertEvent(ctx context.Context, definition, expression string, firing bool, at, startedAt time.Time) *ent.NormalizedEvent {
	ref := rez.ProviderResourceRef{Provider: "provider-a", ProviderNamespace: "alerts", ResourceRef: definition}
	attrs := projections.AlertInstanceEventAttributes{
		Title:      definition,
		Expression: expression,
		Severity:   string(schematypes.SignalSeverityCritical),
		StartedAt:  startedAt,
	}
	return f.s.createAlertEvent(ctx, f.tdb, ref, uuid.NewString(), at, firing, attrs)
}

// restateAlert resolves the situation's alert at the time and fires it again past the flap grace, in an episode the
// situation does not observe, stating the expression. The definition then states that expression.
func (f *situationBriefServiceFixture) restateAlert(ctx context.Context, expression string, at time.Time) {
	definition, definitionErr := f.tdb.Client(ctx).AlertDefinition.Query().Only(ctx)
	f.s.Require().NoError(definitionErr)
	notify := func(firing bool, at, startedAt time.Time, expression string) {
		record := rez.RecordAlertInstanceParams{
			Event:      f.alertEvent(ctx, definition.Title, expression, firing, at, startedAt),
			Definition: rez.AlertDefinitionValues{KnowledgeEntityID: *definition.KnowledgeEntityID, Title: definition.Title, Expression: expression},
			Instance: rez.AlertInstanceValues{
				InstanceID:           definition.Title,
				EnvironmentID:        f.s.ProductionEnvironmentID(ctx, f.tdb),
				EnvironmentSegmentID: f.alertSegment,
				Severity:             schematypes.SignalSeverityCritical,
				Firing:               firing,
				StartedAt:            startedAt,
			},
		}
		_, recordErr := f.alerts.RecordAlertInstance(ctx, record)
		f.s.Require().NoError(recordErr)
	}
	notify(false, at, briefOpenedAt, f.alertExpression)
	notify(true, at.Add(30*time.Minute), at.Add(30*time.Minute), expression)

	episodes, episodesErr := f.tdb.Client(ctx).AlertEpisode.Query().Count(ctx)
	f.s.Require().NoError(episodesErr)
	f.s.Require().Equal(2, episodes, "the alert fired again in a new episode")
	restated, restatedErr := f.tdb.Client(ctx).AlertDefinition.Get(ctx, definition.ID)
	f.s.Require().NoError(restatedErr)
	f.s.Require().Equal(expression, restated.Expression, "the definition states the later episode's expression")
}

func (f *situationBriefServiceFixture) closeAt(ctx context.Context, situation *ent.Situation, at time.Time) {
	f.clock.Set(at)
	_, closeErr := f.situations.CloseSituation(ctx, situation.ID, rez.CloseSituationParams{})
	f.s.Require().NoError(closeErr)
}

func (f *situationBriefServiceFixture) deploy(ctx context.Context, d testDeployment) *ent.ChangePoint {
	return f.changesSetup.deploy(ctx, d)
}

func (f *situationBriefServiceFixture) brief(ctx context.Context, situation *ent.Situation) *rez.SituationBrief {
	brief, briefErr := f.briefs.GetSituationBrief(ctx, situation.ID)
	f.s.Require().NoError(briefErr)
	return brief
}

// briefDeploymentIDs lists the deployments of the brief's only service, in order.
func (s *SituationBriefServiceSuite) briefDeploymentIDs(brief *rez.SituationBrief) []uuid.UUID {
	s.Require().Len(brief.Changes.Services, 1)
	ids := make([]uuid.UUID, 0)
	for _, deployment := range brief.Changes.Services[0].Deployments {
		ids = append(ids, deployment.Deployment.ChangePoint.ID)
	}
	return ids
}

func (s *SituationBriefServiceSuite) TestSituationBriefChanges() {
	s.Run("deployments before and after opening", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		f.changesSetup.merge(ctx, testMerge{number: 7, mergedAt: s.changesAt(-40)})
		f.deploy(ctx, s.checkoutDeployment("too-early", s.changesAt(-25*60)))
		before := f.deploy(ctx, s.checkoutDeployment("before", s.changesAt(-30)))
		after := f.deploy(ctx, s.checkoutDeployment("after", s.changesAt(10)))

		brief := f.brief(ctx, situation)

		s.True(brief.Changes.Available)
		s.True(s.changesAt(-24 * 60).Equal(brief.Changes.Start))
		s.True(f.clock.Now().Equal(brief.Changes.End), "an open situation's window ends now")
		s.Equal([]uuid.UUID{after.ID, before.ID}, s.briefDeploymentIDs(brief), "one 25 hours before is not listed")
		listed := brief.Changes.Services[0].Deployments
		s.True(listed[0].AfterOpened)
		s.False(listed[1].AfterOpened)
		s.Require().Len(listed[1].MergedChanges, 1, "merged changes are linked")
		s.Equal(7, listed[1].MergedChanges[0].Proposal.Number)
		s.Empty(listed[1].MergedChangesUnlinked)
		s.NotNil(listed[1].Deployment.Involvement, "a deployment carries its involvement")
	})

	s.Run("a service with no deployments was looked up and has none", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		brief := f.brief(ctx, situation)

		s.True(brief.Changes.Available)
		s.Require().Len(brief.Changes.Services, 1)
		s.Require().Len(brief.Services, 1)
		s.Equal(brief.Services[0].Entity.ID, brief.Changes.Services[0].ServiceEntityID)
		s.Empty(brief.Changes.Services[0].UnavailableReason, "the lookup succeeded")
		s.Empty(brief.Changes.Services[0].Deployments)
	})

	s.Run("many deployments after opening do not push out the one before", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		before := f.deploy(ctx, s.checkoutDeployment("before", s.changesAt(-30)))
		for index := range 25 {
			f.deploy(ctx, s.checkoutDeployment("after-"+strconv.Itoa(index), s.changesAt(index+1)))
		}

		brief := f.brief(ctx, situation)

		ids := s.briefDeploymentIDs(brief)
		s.Contains(ids, before.ID)
		s.NotEmpty(brief.Changes.Services[0].Limits, "the cut is said")
	})

	s.Run("a closed situation's window ends when it closed", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))
		f.closeAt(ctx, situation, s.changesAt(60))
		f.clock.Set(s.changesAt(180))

		during := f.deploy(ctx, s.checkoutDeployment("during", s.changesAt(30)))
		f.deploy(ctx, s.checkoutDeployment("after-closing", s.changesAt(90)))

		brief := f.brief(ctx, situation)

		s.True(s.changesAt(60).Equal(brief.Changes.End))
		s.Equal([]uuid.UUID{during.ID}, s.briefDeploymentIDs(brief))
	})

	s.Run("deployments whose merged changes cannot be linked say why", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		withoutRepositoryDeployment := s.checkoutDeployment("without-repository", s.changesAt(-20))
		withoutRepositoryDeployment.repository = ""
		f.deploy(ctx, withoutRepositoryDeployment)
		unseenDeployment := s.checkoutDeployment("unseen", s.changesAt(-10))
		unseenDeployment.repository = "acme/unseen"
		f.deploy(ctx, unseenDeployment)

		brief := f.brief(ctx, situation)

		listed := brief.Changes.Services[0].Deployments
		s.Require().Len(listed, 2)
		s.Equal(rez.SituationBriefUnlinkedRepositoryNotForge, listed[0].MergedChangesUnlinked)
		s.Equal(rez.SituationBriefUnlinkedNoRepository, listed[1].MergedChangesUnlinked)
	})

	s.Run("a service whose changes cannot be loaded says so, and the others are kept", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"), s.serviceRef("payments-api"))
		deployed := f.deploy(ctx, s.checkoutDeployment("before", s.changesAt(-30)))
		services, servicesErr := f.briefs.ListBriefServices(ctx, situation.ID)
		s.Require().NoError(servicesErr)
		s.Require().Len(services, 2)
		checkout, payments := services[0], services[1]
		s.Require().Equal("payments-api", payments.State.DisplayName)
		f.failingLookup = payments.ID

		brief := f.brief(ctx, situation)

		s.Require().Len(brief.Changes.Services, 2)
		loaded, failed := brief.Changes.Services[0], brief.Changes.Services[1]
		s.Equal(checkout.ID, loaded.ServiceEntityID)
		s.Empty(loaded.UnavailableReason)
		s.Require().Len(loaded.Deployments, 1)
		s.Equal(deployed.ID, loaded.Deployments[0].Deployment.ChangePoint.ID)
		s.Equal(payments.ID, failed.ServiceEntityID)
		s.NotEmpty(failed.UnavailableReason)
		s.Empty(failed.Deployments)
	})

	s.Run("a container that is not a service is left out", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"), s.containerRef("host", "node-1"))

		brief := f.brief(ctx, situation)

		s.Require().Len(brief.Services, 1)
		s.Equal("checkout-api", brief.Services[0].Entity.State.DisplayName)
		s.Len(f.lookups, 2, "only the service is looked up")
	})

	s.Run("without a deployments integration nothing is looked up", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		brief := f.brief(ctx, situation)

		s.False(brief.Changes.Available)
		s.NotEmpty(brief.Changes.UnavailableReason)
		s.Empty(brief.Changes.Services)
		s.Empty(f.lookups)
	})

	s.Run("a deployment at the opening is listed once, before it", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		atOpening := f.deploy(ctx, s.checkoutDeployment("at-opening", briefOpenedAt))

		brief := f.brief(ctx, situation)

		s.Equal([]uuid.UUID{atOpening.ID}, s.briefDeploymentIDs(brief))
		s.False(brief.Changes.Services[0].Deployments[0].AfterOpened)
	})

	s.Run("a situation closed when it opened runs only the first lookup", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))
		f.closeAt(ctx, situation, briefOpenedAt)

		f.brief(ctx, situation)

		s.Require().Len(f.lookups, 1)
		s.True(briefOpenedAt.Equal(f.lookups[0].End))
	})
}

func (s *SituationBriefServiceSuite) TestSituationBriefRanksDeploymentsByPlace() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	f.install("provider-b", "deployments")
	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	euCell := s.CreateEnvironmentSegment(ctx, tdb, production, &eu, "Cell 3")
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	f.alertSegment = &euCell
	situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

	otherSegmentDeployment := s.checkoutDeployment("us", s.changesAt(10))
	otherSegmentDeployment.segmentID = &us
	otherSegment := f.deploy(ctx, otherSegmentDeployment)
	ancestorDeployment := s.checkoutDeployment("eu", s.changesAt(-20))
	ancestorDeployment.segmentID = &eu
	ancestor := f.deploy(ctx, ancestorDeployment)
	mayOverlap := f.deploy(ctx, s.checkoutDeployment("unsegmented", s.changesAt(-30)))
	sameDeployment := s.checkoutDeployment("eu-cell-3", s.changesAt(-60))
	sameDeployment.segmentID = &euCell
	same := f.deploy(ctx, sameDeployment)
	stagingDeployment := s.checkoutDeployment("staging", s.changesAt(-10))
	stagingDeployment.environmentID = f.changesSetup.stagingEnvironment(ctx)
	staging := f.deploy(ctx, stagingDeployment)

	brief := f.brief(ctx, situation)

	s.Equal([]uuid.UUID{same.ID, ancestor.ID, mayOverlap.ID, otherSegment.ID}, s.briefDeploymentIDs(brief), "same, then may overlap, then other segment")
	listed := brief.Changes.Services[0]
	relations := make([]rez.EnvironmentScopeRelation, len(listed.Deployments))
	for i, deployment := range listed.Deployments {
		relations[i] = deployment.Relation
	}
	s.Equal([]rez.EnvironmentScopeRelation{rez.EnvironmentScopeSame, rez.EnvironmentScopeMayOverlap, rez.EnvironmentScopeMayOverlap, rez.EnvironmentScopeOtherSegment}, relations,
		"a deployment to the observed segment's ancestor may overlap it")
	s.Equal(&rez.EnvironmentScopeSegment{ID: euCell, Path: []string{"EU", "Cell 3"}}, listed.Deployments[0].Segment, "shown by its path")
	s.True(listed.Deployments[3].AfterOpened)
	s.Require().Len(listed.OtherEnvironments, 1, "another environment's deployments are grouped apart")
	s.Equal(staging.ID, listed.OtherEnvironments[0].Deployment.ChangePoint.ID)
	s.Equal(rez.EnvironmentScopeDifferent, listed.OtherEnvironments[0].Relation)
}

func (s *SituationBriefServiceSuite) TestSituationBriefWithoutServices() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	f.install("provider-b", "deployments")
	situation := f.openSituation(ctx)

	brief := f.brief(ctx, situation)

	s.Empty(brief.Services)
	s.True(brief.Changes.Available)
	s.Empty(brief.Changes.Services)
	s.Empty(f.lookups)
}

func (s *SituationBriefServiceSuite) TestSituationBriefEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	f.alertSegment = &eu
	segmented := f.openSituation(ctx)
	f.alertSegment = &us
	f.openSituation(ctx)
	f.alertSegment = nil
	unsegmented := f.openSituation(ctx)

	brief := f.brief(ctx, segmented)
	s.Equal(production, brief.Environment.ID, "the situation's environment")
	s.Equal([]rez.EnvironmentScopeSegment{{ID: eu, Path: []string{"EU"}}}, brief.Segments, "only the situation's own observations")
	s.Empty(f.brief(ctx, unsegmented).Segments, "an observation that stated no segment shows none")
}

func (s *SituationBriefServiceSuite) TestArchivedEnvironmentStaysTheSituations() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	situation := f.openSituation(ctx)
	productionID := s.ProductionEnvironmentID(ctx, tdb)
	archive := tdb.Client(ctx).Environment.UpdateOneID(productionID).SetArchivedAt(time.Now())
	s.Require().NoError(archive.Exec(ctx), "archiving the environment keeps it on existing situations")

	s.Equal("Production", f.brief(ctx, situation).Environment.DisplayName)
	got, getErr := f.situations.GetSituation(ctx, sit.ID(situation.ID))
	s.Require().NoError(getErr)
	s.Require().NotNil(got.Edges.Environment)
	s.Equal("Production", got.Edges.Environment.DisplayName)
	listed, listErr := f.situations.ListSituations(ctx, rez.ListSituationsParams{})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Require().NotNil(listed.Data[0].Situation.Edges.Environment)
	s.Equal("Production", listed.Data[0].Situation.Edges.Environment.DisplayName)
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBefore() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	situation := f.openSituation(ctx, s.serviceRef("checkout-api"), s.serviceRef("payments-api"))

	none, noneErr := f.briefs.LatestDeploymentBefore(ctx, situation.ID)
	s.Require().NoError(noneErr)
	s.Nil(none, "none when there is no deployment")

	f.deploy(ctx, s.checkoutDeployment("checkout", s.changesAt(-120)))
	failedPayments := s.checkoutDeployment("payments", s.changesAt(-30))
	failedPayments.service = "payments-api"
	failedPayments.status = projections.DeploymentStatusFailed
	failedPayments.sha = "abc123"
	f.deploy(ctx, failedPayments)
	f.deploy(ctx, s.checkoutDeployment("after-opening", s.changesAt(5)))

	latest, latestErr := f.briefs.LatestDeploymentBefore(ctx, situation.ID)

	s.Require().NoError(latestErr)
	s.Require().NotNil(latest)
	s.Equal("payments-api", latest.Service.State.DisplayName)
	s.True(s.changesAt(-30).Equal(latest.DeployedAt))
	s.Equal(projections.DeploymentStatusFailed, latest.Status, "a deployment of any status counts")
	s.Equal("Production", latest.Deployment.ChangePoint.Edges.Environment.DisplayName)
	s.Equal(rez.EnvironmentScopeSame, latest.Relation)
	s.Equal("abc123", latest.Sha)
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBeforeByPlace() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	f.alertSegment = &eu
	situation := f.openSituation(ctx, s.serviceRef("checkout-api"))
	latest := func() *rez.ServiceDeployment {
		deployment, latestErr := f.briefs.LatestDeploymentBefore(ctx, situation.ID)
		s.Require().NoError(latestErr)
		return deployment
	}

	otherSegment := s.checkoutDeployment("us", s.changesAt(-5))
	otherSegment.segmentID = &us
	f.deploy(ctx, otherSegment)
	staging := s.checkoutDeployment("staging", s.changesAt(-2))
	staging.environmentID = f.changesSetup.stagingEnvironment(ctx)
	f.deploy(ctx, staging)
	s.Nil(latest(), "deployments to another segment or environment are left out")

	f.deploy(ctx, s.checkoutDeployment("unsegmented", s.changesAt(-60)))
	mayOverlap := latest()
	s.Require().NotNil(mayOverlap)
	s.True(s.changesAt(-60).Equal(mayOverlap.DeployedAt))
	s.Equal(rez.EnvironmentScopeMayOverlap, mayOverlap.Relation)
	s.Nil(mayOverlap.Segment)

	same := s.checkoutDeployment("eu", s.changesAt(-120))
	same.segmentID = &eu
	f.deploy(ctx, same)
	sameSegment := latest()
	s.Require().NotNil(sameSegment)
	s.True(s.changesAt(-120).Equal(sameSegment.DeployedAt), "the same segment is preferred over a newer one that may overlap")
	s.Equal(rez.EnvironmentScopeSame, sameSegment.Relation)
	s.Equal(&rez.EnvironmentScopeSegment{ID: eu, Path: []string{"EU"}}, sameSegment.Segment)

	// Observed both without a segment and in EU, a deployment to US may overlap, so it is a candidate.
	checkout, servicesErr := f.briefs.ListBriefServices(ctx, situation.ID)
	s.Require().NoError(servicesErr)
	envScope := rez.EnvironmentScope{EnvironmentID: production, SegmentIDs: []uuid.UUID{uuid.Nil, eu}}
	window := changesWindow{start: s.changesAt(-10), openedAt: briefOpenedAt}
	tree, treeErr := newSegmentTrees(tdb).get(ctx, production)
	s.Require().NoError(treeErr)
	fallback, fallbackErr := f.briefs.latestServiceDeploymentBefore(ctx, tree, checkout[0], envScope, window)
	s.Require().NoError(fallbackErr)
	s.Require().NotNil(fallback)
	s.Equal(rez.EnvironmentScopeMayOverlap, fallback.deployment.Relation, "the deployment to US may overlap an observation that stated no segment")
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBeforeWhereNoSegmentWasObserved() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	situation := f.openSituation(ctx, s.serviceRef("checkout-api"))
	latest := func() *rez.ServiceDeployment {
		deployment, latestErr := f.briefs.LatestDeploymentBefore(ctx, situation.ID)
		s.Require().NoError(latestErr)
		s.Require().NotNil(deployment)
		return deployment
	}

	eu := s.CreateEnvironmentSegment(ctx, tdb, s.ProductionEnvironmentID(ctx, tdb), nil, "EU")
	segmented := s.checkoutDeployment("eu", s.changesAt(-5))
	segmented.segmentID = &eu
	f.deploy(ctx, segmented)
	f.deploy(ctx, s.checkoutDeployment("older-unsegmented", s.changesAt(-60)))
	newest := latest()
	s.True(s.changesAt(-5).Equal(newest.DeployedAt), "the newest deployment, whatever its segment")
	s.Equal(&rez.EnvironmentScopeSegment{ID: eu, Path: []string{"EU"}}, newest.Segment, "shown with its own segment")
	s.Equal(rez.EnvironmentScopeMayOverlap, newest.Relation, "a deployment to a segment is not a confirmed match")

	f.deploy(ctx, s.checkoutDeployment("unsegmented", s.changesAt(-2)))
	unsegmented := latest()
	s.True(s.changesAt(-2).Equal(unsegmented.DeployedAt))
	s.Equal(rez.EnvironmentScopeSame, unsegmented.Relation, "a deployment that states no segment is the same environment scope")
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBeforeTiesByChangePoint() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	situation := f.openSituation(ctx, s.serviceRef("checkout-api"), s.serviceRef("payments-api"))
	// Payments is created first, so its change point ID is lower, while checkout comes first in service order.
	paymentsDeployment := s.checkoutDeployment("payments", s.changesAt(-30))
	paymentsDeployment.service = "payments-api"
	payments := f.deploy(ctx, paymentsDeployment)
	checkout := f.deploy(ctx, s.checkoutDeployment("checkout", s.changesAt(-30)))
	s.Require().Less(payments.ID.String(), checkout.ID.String())

	latest, latestErr := f.briefs.LatestDeploymentBefore(ctx, situation.ID)

	s.Require().NoError(latestErr)
	s.Require().NotNil(latest)
	s.Equal("payments-api", latest.Service.State.DisplayName, "the lower change point ID wins a tie, not service order")
}

func (s *SituationBriefServiceSuite) TestSituationBriefUnseen() {
	kinds := func(brief *rez.SituationBrief) []rez.SituationBriefUnseenKind {
		listed := make([]rez.SituationBriefUnseenKind, 0, len(brief.Unseen))
		for _, unseen := range brief.Unseen {
			listed = append(listed, unseen.Kind)
		}
		return listed
	}

	s.Run("nothing installed", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		brief := f.brief(ctx, situation)

		s.Equal([]rez.SituationBriefUnseenKind{
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenNotRead,
		}, kinds(brief), "without a metrics source, alerts without a query are not listed")
		s.Contains(brief.Unseen[0].Text, "no logs integration installed", "logs say why")
	})

	s.Run("no code changes integration", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments")
		f.installed = append(f.installed, s.newBriefLogReader(), s.newBriefMetricReader())
		f.alertExpression = "errors > 0.05"
		situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

		brief := f.brief(ctx, situation)

		s.Equal([]rez.SituationBriefUnseenKind{
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenNotRead,
		}, kinds(brief), "only code changes cannot be read")
	})

	// The brief and read_signal_metric judge an alert by the situation's own episode, not by its definition,
	// which a later episode may restate.
	restated := []struct {
		name                 string
		observed, restatedAs string
		want                 []rez.SituationBriefUnseenKind
	}{
		{
			name:       "an expression a later episode drops",
			observed:   "errors > 0.05",
			restatedAs: "",
			want:       []rez.SituationBriefUnseenKind{rez.SituationBriefUnseenSourceUnavailable, rez.SituationBriefUnseenNotRead},
		},
		{
			name:       "an expression a later episode adds",
			observed:   "",
			restatedAs: "errors > 0.05",
			want: []rez.SituationBriefUnseenKind{
				rez.SituationBriefUnseenSourceUnavailable,
				rez.SituationBriefUnseenNotRead,
				rez.SituationBriefUnseenNotRead,
			},
		},
	}
	for _, tc := range restated {
		s.Run(tc.name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newSituationBriefServiceFixture(ctx, tdb)
			f.install("provider-b", "deployments")
			f.installed = append(f.installed, s.newBriefLogReader(), s.newBriefMetricReader())
			f.alertExpression = tc.observed
			situation := f.openSituation(ctx, s.serviceRef("checkout-api"))
			f.restateAlert(ctx, tc.restatedAs, briefOpenedAt.Add(30*time.Minute))

			s.Equal(tc.want, kinds(f.brief(ctx, situation)), "the observed episode decides")
		})
	}

	// A situation merged into another observes nothing, so it has no alert observations.
	s.Run("no alert observations", func() {
		_, tdb := s.SetupTestDatabase()
		ctx, _ := s.NewIdentity(tdb, "responder")
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments", "code_changes")
		f.installed = append(f.installed, s.newBriefLogReader(), s.newBriefMetricReader())
		target := f.openSituation(ctx, s.serviceRef("checkout-api"))
		source := f.openSituation(ctx, s.serviceRef("checkout-api"))
		merge := rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID, Explanation: "same outage"}
		_, mergeErr := f.situations.MergeSituations(ctx, merge)
		s.Require().NoError(mergeErr)

		brief := f.brief(ctx, source)

		s.Equal([]rez.SituationBriefUnseen{{
			Kind: rez.SituationBriefUnseenNotRead,
			Text: "Rezible does not read metrics or traces.",
		}}, brief.Unseen, "no alert is checked for an expression, and no alert metric is read")
	})

	s.Run("eleven services", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationBriefServiceFixture(ctx, tdb)
		f.install("provider-b", "deployments", "code_changes")
		f.installed = append(f.installed, s.newBriefLogReader(), s.newBriefMetricReader())
		f.alertExpression = "errors > 0.05"
		var services []rez.KnowledgeEntityRef
		for index := range 11 {
			services = append(services, s.serviceRef("service-"+strconv.Itoa(index)))
		}
		situation := f.openSituation(ctx, services...)

		brief := f.brief(ctx, situation)

		s.Len(brief.Services, maxBriefServices)
		s.Equal([]rez.SituationBriefUnseenKind{
			rez.SituationBriefUnseenServicesCut,
			rez.SituationBriefUnseenNotRead,
		}, kinds(brief))
	})
}

func (s *SituationBriefServiceSuite) TestSituationBriefUnconfirmedMatches() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	situation := f.openSituation(ctx, s.serviceRef("checkout-api"))

	// Proposals sort their values, so checkout-api is value_a for the other names but checkout.
	otherNames := map[string]kp.Status{
		"checkout-svc":    kp.StatusConfirmed,
		"checkout-server": kp.StatusRejected,
	}
	for name, status := range otherNames {
		otherRef := s.serviceRef(name)
		otherRef.ProviderResourceRef.Provider = "provider-b"
		f.openSituation(ctx, otherRef)
		// Other names are proposed against each other too; only the proposal naming checkout-api matters.
		updateStatus := tdb.Client(ctx).KnowledgeProposal.Update().
			Where(kp.ValueA("checkout-api"), kp.ValueB(name)).
			SetStatus(status)
		updated, updateErr := updateStatus.Save(ctx)
		s.Require().NoError(updateErr)
		s.Require().Equal(1, updated, "ingesting %s proposes it", name)
	}
	checkoutRef := s.serviceRef("checkout")
	checkoutRef.ProviderResourceRef.Provider = "provider-b"
	f.openSituation(ctx, checkoutRef)

	brief := f.brief(ctx, situation)

	s.Require().Len(brief.Services, 1)
	matches := brief.Services[0].UnconfirmedMatches
	s.Require().Len(matches, 1, "confirmed and rejected proposals are not listed")
	s.Equal("checkout", matches[0].Value)
	s.Equal("checkout", matches[0].Entity.State.DisplayName)
	s.Contains(matches[0].Rationale, "`api`")
}

// TestReadersAfterServiceMerge checks the readers of history that names a service a confirmed match merged away:
// a judgment's facts, a provider read's input and an agent's tool call and result keep the old ID, and are not
// rewritten.
func (s *SituationBriefServiceSuite) TestReadersAfterServiceMerge() {
	ctx, tdb := s.SetupTestDatabase()
	client := tdb.Client(ctx)
	f := s.newSituationBriefServiceFixture(ctx, tdb)
	survivorSituation := f.openSituation(ctx, s.serviceRef("checkout-api"))
	checkoutRef := s.serviceRef("checkout")
	checkoutRef.ProviderResourceRef.Provider = "provider-b"
	mergedSituation := f.openSituation(ctx, checkoutRef)
	queryOther := client.KnowledgeEntity.Query().
		Where(kne.HasLinkingAttributesWith(kela.Value("checkout")))
	otherID := queryOther.OnlyIDX(ctx)
	proposal := client.KnowledgeProposal.Query().OnlyX(ctx)

	// A judgment of the merged-away service's situation, citing it in its facts.
	mergedMembers := client.SituationObservation.Query().Where(sitobs.SituationID(mergedSituation.ID)).AllX(ctx)
	s.Require().Len(mergedMembers, 1)
	facts := schematypes.SituationFacts{
		AsOf:     f.clock.Now(),
		OpenedAt: briefOpenedAt,
		Observations: []schematypes.SituationObservationFacts{
			{Ref: "o1", SituationObservationRef: mergedMembers[0].Ref(), EntityIDs: []uuid.UUID{otherID}},
		},
		Entities: []schematypes.SituationEntityFacts{{ID: otherID, Category: "container", Kind: "service"}},
	}
	createJudgment := client.SituationJudgment.Create().
		SetSituationID(mergedSituation.ID).
		SetJudgedAt(f.clock.Now()).
		SetOutcome(sitjudg.OutcomeNeedsDecision).
		SetDecision(sitjudg.DecisionHold).
		SetReasons([]schematypes.SituationReasonResult{}).
		SetCitedReasons([]schematypes.SituationRaiseReason{}).
		SetFacts(facts).
		SetExplanation("Held.").
		SetJudge("model").
		SetFingerprint("before-the-merge")
	judgment := createJudgment.SaveX(ctx)

	// An agent turn that read the merged-away service's logs, through a tool call naming it.
	createSession := client.AgentSession.Create().
		SetAgentName("investigation").
		SetInput([]byte(`{}`))
	session := createSession.SaveX(ctx)
	createTurn := client.AgentTurn.Create().
		SetID(uuid.New()).
		SetAgentSessionID(session.ID).
		SetSequence(1).
		SetAttemptID(uuid.New()).
		SetRiverJobID(1).
		SetStatus(agentturn.StatusRunning)
	turn := createTurn.SaveX(ctx)
	readParams := rez.StartProviderReadParams{
		AgentTurnID:        turn.ID,
		AgentTurnAttemptID: *turn.AttemptID,
		ToolName:           "search_logs",
		SubjectEntityID:    &otherID,
		IntegrationID:      f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID,
		Input:              json.RawMessage(`{"service":"` + otherID.String() + `"}`),
	}
	providerRead, _, readErr := NewProviderReadService(tdb, f.clock).StartProviderRead(ctx, readParams)
	s.Require().NoError(readErr)
	toolCall := ai.NewToolRequestPart(&ai.ToolRequest{Name: "read_entity", Input: map[string]any{"ref": otherID.String()}})
	toolResult := ai.NewToolResponsePart(&ai.ToolResponse{Name: "read_entity", Output: map[string]any{"id": otherID.String()}})
	createMessage := client.AgentMessage.Create().
		SetAgentSessionID(session.ID).
		SetAgentTurnID(turn.ID).
		SetSequence(1).
		SetRole(agentmessage.RoleTool).
		SetContent([]*ai.Part{toolCall, toolResult})
	createMessage.ExecX(ctx)

	createMember := client.User.Create().
		SetEmail(uuid.NewString() + "@example.com").
		SetName("Member")
	member := createMember.SaveX(ctx)
	memberCtx := execution.NewUserContext(ctx, &ent.UserAuthSession{
		UserID:    member.ID,
		TenantID:  member.TenantID,
		ExpiresAt: time.Now().Add(time.Hour),
	})
	_, confirmErr := s.confirmAsShown(memberCtx, f.proposals, proposal.ID)
	s.Require().NoError(confirmErr)
	survivorID := client.KnowledgeEntity.Query().Where(kne.Kind("service"), kne.MergedIntoIDIsNil()).OnlyIDX(ctx)

	s.Run("the brief reads both situations through the survivor", func() {
		for _, situation := range []*ent.Situation{survivorSituation, mergedSituation} {
			brief := f.brief(ctx, situation)
			s.Require().Len(brief.Services, 1)
			s.Equal(survivorID, brief.Services[0].Entity.ID)
		}
	})

	s.Run("proposals still list", func() {
		listed, listErr := f.proposals.ListProposals(ctx, rez.ListProposalsParams{})
		s.Require().NoError(listErr)
		s.Len(listed.Data, 1)
		matches, matchesErr := f.proposals.ListUnconfirmedMatches(ctx, []uuid.UUID{survivorID})
		s.Require().NoError(matchesErr)
		s.Empty(matches)
	})

	s.Run("the investigation's introduction reads the situation and its observations", func() {
		listed, listErr := f.situations.ListSituations(ctx, rez.ListSituationsParams{})
		s.Require().NoError(listErr)
		s.Len(listed.Data, 2)
		_, observationsErr := f.situations.LoadObservations(ctx, s.episodeRefs(*mergedMembers[0].AlertEpisodeID), rez.LoadSituationObservationsOptions{})
		s.Require().NoError(observationsErr)
	})

	s.Run("a judgment citing the old service does not stop evaluation", func() {
		s.Require().NoError(f.situations.EvaluateSituation(ctx, mergedSituation.ID))
		stored := client.SituationJudgment.GetX(ctx, judgment.ID)
		s.Equal([]uuid.UUID{otherID}, stored.Facts.Observations[0].EntityIDs, "facts are history and keep the old ID")
	})

	s.Run("the provider read names the survivor and keeps its input", func() {
		queryRead := client.ProviderRead.Query().
			Where(provread.ID(providerRead.ID)).
			WithSubjectEntity()
		read := queryRead.OnlyX(ctx)
		s.Equal(survivorID, read.Edges.SubjectEntity.ID)
		s.Contains(string(read.Input), otherID.String())
	})

	s.Run("the agent's tool call still decodes, and reading the old ref finds its redirect", func() {
		messagesParams := rez.ListAiAgentMessagesParams{Predicates: []predicate.AgentMessage{agentmessage.AgentSessionID(session.ID)}}
		messages, messagesErr := (&AiAgentSessionService{db: tdb}).ListAgentMessages(ctx, messagesParams)
		s.Require().NoError(messagesErr)
		s.Require().Len(messages.Data, 1)
		s.Len(rezai.GenkitMessage(messages.Data[0]).Content, 2)

		queryService, serviceErr := NewKnowledgeGraphQueryService(tdb)
		s.Require().NoError(serviceErr)
		merged, getErr := queryService.GetEntity(ctx, otherID, rez.KnowledgeEntityExpand{})
		s.Require().NoError(getErr)
		s.Equal(&survivorID, merged.MergedIntoID, "a tool reading the old ref learns where it went")
	})
}
