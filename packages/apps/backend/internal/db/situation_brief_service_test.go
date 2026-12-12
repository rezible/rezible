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
)

type SituationBriefServiceSuite struct {
	test.Suite
}

func TestSituationBriefServiceSuite(t *testing.T) {
	suite.Run(t, &SituationBriefServiceSuite{Suite: test.NewSuite()})
}

// briefOpenedAt is when the brief tests' situations open: changesAt(0), so deployments use the same times as
// the changes tests.
var briefOpenedAt = changesTestStart

type briefFixture struct {
	tdb        rez.Database
	clock      *test.Clock
	knowledge  *KnowledgeGraphIngestionService
	alerts     *AlertService
	situations *SituationService
	proposals  *KnowledgeProposalService
	installed  *briefInstallations
	lookups    *countingChanges
	briefs     *SituationBriefService
	// deployments reports deployments and merges through the changes tests' helpers.
	deployments  *ServiceChangesSuite
	changesSetup *changesFixture
	// alertSegment is the segment of the alerts openSituation records, and alertExpression the expression
	// they state.
	alertSegment    *uuid.UUID
	alertExpression string
}

// briefInstallations is the organization's installations, each with only its capabilities.
type briefInstallations struct {
	installed []rez.InstalledIntegration
}

func (b *briefInstallations) GetInstalledIntegration(_ context.Context, id uuid.UUID) (rez.InstalledIntegration, error) {
	for _, ii := range b.installed {
		if ii.Integration().ID == id {
			return ii, nil
		}
	}
	return nil, fmt.Errorf("%w: integration installation %s", errs.ErrNotFound, id)
}

func (b *briefInstallations) ListAllInstalled(context.Context, ...predicate.Integration) ([]rez.InstalledIntegration, error) {
	return b.installed, nil
}

func (b *briefInstallations) install(provider string, capabilities ...string) {
	intg := &ent.Integration{ID: uuid.New(), Provider: provider, Name: provider}
	b.installed = append(b.installed, &briefInstallation{intg: intg, capabilities: capabilities})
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

func newBriefLogReader() *briefLogReader {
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

// briefMetricReader is an installation that can read metrics.
type briefMetricReader struct {
	*briefInstallation
}

func newBriefMetricReader() *briefMetricReader {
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

// countingChanges records each changes lookup before running it. A lookup of the failing service fails.
type countingChanges struct {
	rez.ChangePointService
	lookups []rez.ListServiceChangesParams
	failing uuid.UUID
}

func (c *countingChanges) ListServiceChanges(ctx context.Context, params rez.ListServiceChangesParams) (*rez.ServiceChanges, error) {
	c.lookups = append(c.lookups, params)
	if params.ServiceEntityID == c.failing {
		return nil, errors.New("lookup failed")
	}
	return c.ChangePointService.ListServiceChanges(ctx, params)
}

func (s *SituationBriefServiceSuite) newFixture(tdb rez.Database) *briefFixture {
	h := &briefFixture{
		tdb:         tdb,
		clock:       test.NewClock(briefOpenedAt.Add(2 * time.Hour)),
		installed:   &briefInstallations{},
		deployments: &ServiceChangesSuite{},
	}
	h.deployments.SetT(s.T())
	h.changesSetup = h.deployments.newFixture(tdb)
	h.lookups = &countingChanges{ChangePointService: h.changesSetup.changes}

	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	knowledgeQuery, queryErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(queryErr)
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, NewSituationObservationService(h.clock, jobService), mergingChangePoints(tdb))
	s.Require().NoError(knowledgeErr)
	analyses, analysesErr := NewSystemAnalysisService(tdb, knowledgeQuery)
	s.Require().NoError(analysesErr)
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, h.clock, tdb, jobService, NewSituationObservationService(h.clock, jobService))
	s.Require().NoError(alertsErr)
	messageQueue := mocks.NewMockMessageQueue(s.T())
	agentSessions, agentSessionsErr := NewAiAgentSessionService(tdb, jobService, messageQueue)
	s.Require().NoError(agentSessionsErr)
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		Return(nil).
		Maybe()
	investigations := NewInvestigationService(tdb, agentSessions, jobService, messageQueue, analyses)
	situations, situationsErr := NewSituationService(rez.SituationsConfig{}, tdb, h.clock, jobService, messageQueue, investigations, agentSessions, analyses, knowledgeQuery, offJudge{t: s.T()}, []rez.SituationObservationSource{NewAlertEpisodeObservationSource(tdb, h.clock)})
	s.Require().NoError(situationsErr)
	knowledgeAliases, aliasesErr := NewKnowledgeEntityAliasService(tdb, nil)
	s.Require().NoError(aliasesErr)
	proposals, proposalsErr := NewKnowledgeProposalService(tdb, knowledge, knowledgeAliases, nil)
	s.Require().NoError(proposalsErr)

	briefs, briefsErr := NewSituationBriefService(tdb, h.clock, h.lookups, proposals, h.installed, situations, nil, nil, knowledgeQuery)
	s.Require().NoError(briefsErr)

	h.knowledge = knowledge
	h.alerts = alerts
	h.situations = situations
	h.proposals = proposals
	h.briefs = briefs
	return h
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
func (s *SituationBriefServiceSuite) openSituation(ctx context.Context, h *briefFixture, entities ...rez.KnowledgeEntityRef) *ent.Situation {
	definition := "alert-" + uuid.NewString()
	event := s.alertEvent(ctx, h, definition, h.alertExpression, true, briefOpenedAt, briefOpenedAt)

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
	s.Require().NoError(h.knowledge.IngestEvidence(ctx, event, evidence...))
	definitionAlias, aliasErr := h.knowledge.ResolveInternalSubject(ctx, rez.KnowledgeSubjectRef{Entity: &definitionRef})
	s.Require().NoError(aliasErr)

	record := rez.RecordAlertInstanceParams{
		Event:      event,
		Definition: rez.AlertDefinitionValues{KnowledgeEntityID: *definitionAlias.EntityID, Title: definition, Expression: h.alertExpression},
		Instance: rez.AlertInstanceValues{
			InstanceID:           definition,
			EnvironmentID:        s.ProductionEnvironmentID(ctx, h.tdb),
			EnvironmentSegmentID: h.alertSegment,
			Severity:             schematypes.SignalSeverityCritical,
			Firing:               true,
			StartedAt:            briefOpenedAt,
		},
	}
	_, recordErr := h.alerts.RecordAlertInstance(ctx, record)
	s.Require().NoError(recordErr)
	queryEpisode := h.tdb.Client(ctx).AlertEpisode.Query().
		Where(ale.HasInstancesWith(ali.HasEventsWith(aie.EventID(event.ID))))
	episode, episodeErr := queryEpisode.Only(ctx)
	s.Require().NoError(episodeErr)
	// Processing stores the episode's entities before anything reads them; the situation is opened by hand.
	ref := rez.SituationObservationRef{AlertEpisodeID: episode.ID}
	observations, loadErr := h.situations.LoadObservations(ctx, []rez.SituationObservationRef{ref}, rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	s.Require().NoError(h.situations.storeObservationScope(ctx, observations[ref]))

	params := rez.CreateSituationParams{
		Title:        "Checkout errors",
		Observations: episodeRefs(episode.ID),
	}
	created, createErr := h.situations.CreateSituation(ctx, params)
	s.Require().NoError(createErr)
	s.Require().True(briefOpenedAt.Equal(created.OpenedAt))
	return created
}

// alertEvent stores a notification of the definition's alert stating the expression, as an alert projection
// stores it.
func (s *SituationBriefServiceSuite) alertEvent(ctx context.Context, h *briefFixture, definition, expression string, firing bool, at, startedAt time.Time) *ent.NormalizedEvent {
	ref := rez.ProviderResourceRef{Provider: "provider-a", ProviderNamespace: "alerts", ResourceRef: definition}
	attrs := projections.AlertInstanceEventAttributes{
		Title:      definition,
		Expression: expression,
		Severity:   string(schematypes.SignalSeverityCritical),
		StartedAt:  startedAt,
	}
	return createAlertEvent(ctx, s.Require(), h.tdb, ref, uuid.NewString(), at, firing, attrs)
}

// restateAlert resolves the situation's alert at the time and fires it again past the flap grace, in an episode the
// situation does not observe, stating the expression. The definition then states that expression.
func (s *SituationBriefServiceSuite) restateAlert(ctx context.Context, h *briefFixture, expression string, at time.Time) {
	definition, definitionErr := h.tdb.Client(ctx).AlertDefinition.Query().Only(ctx)
	s.Require().NoError(definitionErr)
	notify := func(firing bool, at, startedAt time.Time, expression string) {
		record := rez.RecordAlertInstanceParams{
			Event:      s.alertEvent(ctx, h, definition.Title, expression, firing, at, startedAt),
			Definition: rez.AlertDefinitionValues{KnowledgeEntityID: *definition.KnowledgeEntityID, Title: definition.Title, Expression: expression},
			Instance: rez.AlertInstanceValues{
				InstanceID:           definition.Title,
				EnvironmentID:        s.ProductionEnvironmentID(ctx, h.tdb),
				EnvironmentSegmentID: h.alertSegment,
				Severity:             schematypes.SignalSeverityCritical,
				Firing:               firing,
				StartedAt:            startedAt,
			},
		}
		_, recordErr := h.alerts.RecordAlertInstance(ctx, record)
		s.Require().NoError(recordErr)
	}
	notify(false, at, briefOpenedAt, h.alertExpression)
	notify(true, at.Add(30*time.Minute), at.Add(30*time.Minute), expression)

	episodes, episodesErr := h.tdb.Client(ctx).AlertEpisode.Query().Count(ctx)
	s.Require().NoError(episodesErr)
	s.Require().Equal(2, episodes, "the alert fired again in a new episode")
	restated, restatedErr := h.tdb.Client(ctx).AlertDefinition.Get(ctx, definition.ID)
	s.Require().NoError(restatedErr)
	s.Require().Equal(expression, restated.Expression, "the definition states the later episode's expression")
}

func (s *SituationBriefServiceSuite) closeAt(ctx context.Context, h *briefFixture, situation *ent.Situation, at time.Time) {
	h.clock.Set(at)
	_, closeErr := h.situations.CloseSituation(ctx, situation.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
}

func (s *SituationBriefServiceSuite) deploy(ctx context.Context, h *briefFixture, d testDeployment) *ent.ChangePoint {
	return h.deployments.deploy(ctx, h.tdb, h.changesSetup, d)
}

func (s *SituationBriefServiceSuite) brief(ctx context.Context, h *briefFixture, situation *ent.Situation) *rez.SituationBrief {
	brief, briefErr := h.briefs.GetSituationBrief(ctx, situation.ID)
	s.Require().NoError(briefErr)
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
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		h.deployments.merge(ctx, tdb, h.changesSetup, testMerge{number: 7, mergedAt: changesAt(-40)})
		s.deploy(ctx, h, checkoutDeployment("too-early", changesAt(-25*60)))
		before := s.deploy(ctx, h, checkoutDeployment("before", changesAt(-30)))
		after := s.deploy(ctx, h, checkoutDeployment("after", changesAt(10)))

		brief := s.brief(ctx, h, situation)

		s.True(brief.Changes.Available)
		s.True(changesAt(-24 * 60).Equal(brief.Changes.Start))
		s.True(h.clock.Now().Equal(brief.Changes.End), "an open situation's window ends now")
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
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		brief := s.brief(ctx, h, situation)

		s.True(brief.Changes.Available)
		s.Require().Len(brief.Changes.Services, 1)
		s.Require().Len(brief.Services, 1)
		s.Equal(brief.Services[0].Entity.ID, brief.Changes.Services[0].ServiceEntityID)
		s.Empty(brief.Changes.Services[0].UnavailableReason, "the lookup succeeded")
		s.Empty(brief.Changes.Services[0].Deployments)
	})

	s.Run("many deployments after opening do not push out the one before", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		before := s.deploy(ctx, h, checkoutDeployment("before", changesAt(-30)))
		for index := range 25 {
			s.deploy(ctx, h, checkoutDeployment("after-"+strconv.Itoa(index), changesAt(index+1)))
		}

		brief := s.brief(ctx, h, situation)

		ids := s.briefDeploymentIDs(brief)
		s.Contains(ids, before.ID)
		s.NotEmpty(brief.Changes.Services[0].Limits, "the cut is said")
	})

	s.Run("a closed situation's window ends when it closed", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
		s.closeAt(ctx, h, situation, changesAt(60))
		h.clock.Set(changesAt(180))

		during := s.deploy(ctx, h, checkoutDeployment("during", changesAt(30)))
		s.deploy(ctx, h, checkoutDeployment("after-closing", changesAt(90)))

		brief := s.brief(ctx, h, situation)

		s.True(changesAt(60).Equal(brief.Changes.End))
		s.Equal([]uuid.UUID{during.ID}, s.briefDeploymentIDs(brief))
	})

	s.Run("deployments whose merged changes cannot be linked say why", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		withoutRepositoryDeployment := checkoutDeployment("without-repository", changesAt(-20))
		withoutRepositoryDeployment.repository = ""
		s.deploy(ctx, h, withoutRepositoryDeployment)
		unseenDeployment := checkoutDeployment("unseen", changesAt(-10))
		unseenDeployment.repository = "acme/unseen"
		s.deploy(ctx, h, unseenDeployment)

		brief := s.brief(ctx, h, situation)

		listed := brief.Changes.Services[0].Deployments
		s.Require().Len(listed, 2)
		s.Equal(rez.SituationBriefUnlinkedRepositoryNotForge, listed[0].MergedChangesUnlinked)
		s.Equal(rez.SituationBriefUnlinkedNoRepository, listed[1].MergedChangesUnlinked)
	})

	s.Run("a service whose changes cannot be loaded says so, and the others are kept", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"), s.serviceRef("payments-api"))
		deployed := s.deploy(ctx, h, checkoutDeployment("before", changesAt(-30)))
		services, servicesErr := h.briefs.ListBriefServices(ctx, situation.ID)
		s.Require().NoError(servicesErr)
		s.Require().Len(services, 2)
		checkout, payments := services[0], services[1]
		s.Require().Equal("payments-api", payments.State.DisplayName)
		h.lookups.failing = payments.ID

		brief := s.brief(ctx, h, situation)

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
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"), s.containerRef("host", "node-1"))

		brief := s.brief(ctx, h, situation)

		s.Require().Len(brief.Services, 1)
		s.Equal("checkout-api", brief.Services[0].Entity.State.DisplayName)
		s.Len(h.lookups.lookups, 2, "only the service is looked up")
	})

	s.Run("without a deployments integration nothing is looked up", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		brief := s.brief(ctx, h, situation)

		s.False(brief.Changes.Available)
		s.NotEmpty(brief.Changes.UnavailableReason)
		s.Empty(brief.Changes.Services)
		s.Empty(h.lookups.lookups)
	})

	s.Run("a deployment at the opening is listed once, before it", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		atOpening := s.deploy(ctx, h, checkoutDeployment("at-opening", briefOpenedAt))

		brief := s.brief(ctx, h, situation)

		s.Equal([]uuid.UUID{atOpening.ID}, s.briefDeploymentIDs(brief))
		s.False(brief.Changes.Services[0].Deployments[0].AfterOpened)
	})

	s.Run("a situation closed when it opened runs only the first lookup", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
		s.closeAt(ctx, h, situation, briefOpenedAt)

		s.brief(ctx, h, situation)

		s.Require().Len(h.lookups.lookups, 1)
		s.True(briefOpenedAt.Equal(h.lookups.lookups[0].End))
	})
}

func (s *SituationBriefServiceSuite) TestSituationBriefRanksDeploymentsByPlace() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	h.installed.install("provider-b", "deployments")
	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	euCell := s.CreateEnvironmentSegment(ctx, tdb, production, &eu, "Cell 3")
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	h.alertSegment = &euCell
	situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

	otherSegmentDeployment := checkoutDeployment("us", changesAt(10))
	otherSegmentDeployment.segmentID = &us
	otherSegment := s.deploy(ctx, h, otherSegmentDeployment)
	ancestorDeployment := checkoutDeployment("eu", changesAt(-20))
	ancestorDeployment.segmentID = &eu
	ancestor := s.deploy(ctx, h, ancestorDeployment)
	mayOverlap := s.deploy(ctx, h, checkoutDeployment("unsegmented", changesAt(-30)))
	sameDeployment := checkoutDeployment("eu-cell-3", changesAt(-60))
	sameDeployment.segmentID = &euCell
	same := s.deploy(ctx, h, sameDeployment)
	stagingDeployment := checkoutDeployment("staging", changesAt(-10))
	stagingDeployment.environmentID = h.deployments.stagingEnvironment(ctx, tdb)
	staging := s.deploy(ctx, h, stagingDeployment)

	brief := s.brief(ctx, h, situation)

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
	h := s.newFixture(tdb)
	h.installed.install("provider-b", "deployments")
	situation := s.openSituation(ctx, h)

	brief := s.brief(ctx, h, situation)

	s.Empty(brief.Services)
	s.True(brief.Changes.Available)
	s.Empty(brief.Changes.Services)
	s.Empty(h.lookups.lookups)
}

func (s *SituationBriefServiceSuite) TestSituationBriefEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	h.alertSegment = &eu
	segmented := s.openSituation(ctx, h)
	h.alertSegment = &us
	s.openSituation(ctx, h)
	h.alertSegment = nil
	unsegmented := s.openSituation(ctx, h)

	brief := s.brief(ctx, h, segmented)
	s.Equal(production, brief.Environment.ID, "the situation's environment")
	s.Equal([]rez.EnvironmentScopeSegment{{ID: eu, Path: []string{"EU"}}}, brief.Segments, "only the situation's own observations")
	s.Empty(s.brief(ctx, h, unsegmented).Segments, "an observation that stated no segment shows none")
}

func (s *SituationBriefServiceSuite) TestArchivedEnvironmentStaysTheSituations() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	situation := s.openSituation(ctx, h)
	productionID := s.ProductionEnvironmentID(ctx, tdb)
	archive := tdb.Client(ctx).Environment.UpdateOneID(productionID).SetArchivedAt(time.Now())
	s.Require().NoError(archive.Exec(ctx), "archiving the environment keeps it on existing situations")

	s.Equal("Production", s.brief(ctx, h, situation).Environment.DisplayName)
	got, getErr := h.situations.GetSituation(ctx, sit.ID(situation.ID))
	s.Require().NoError(getErr)
	s.Require().NotNil(got.Edges.Environment)
	s.Equal("Production", got.Edges.Environment.DisplayName)
	listed, listErr := h.situations.ListSituations(ctx, rez.ListSituationsParams{})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Require().NotNil(listed.Data[0].Situation.Edges.Environment)
	s.Equal("Production", listed.Data[0].Situation.Edges.Environment.DisplayName)
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBefore() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"), s.serviceRef("payments-api"))

	none, noneErr := h.briefs.LatestDeploymentBefore(ctx, situation.ID)
	s.Require().NoError(noneErr)
	s.Nil(none, "none when there is no deployment")

	s.deploy(ctx, h, checkoutDeployment("checkout", changesAt(-120)))
	failedPayments := checkoutDeployment("payments", changesAt(-30))
	failedPayments.service = "payments-api"
	failedPayments.status = projections.DeploymentStatusFailed
	failedPayments.sha = "abc123"
	s.deploy(ctx, h, failedPayments)
	s.deploy(ctx, h, checkoutDeployment("after-opening", changesAt(5)))

	latest, latestErr := h.briefs.LatestDeploymentBefore(ctx, situation.ID)

	s.Require().NoError(latestErr)
	s.Require().NotNil(latest)
	s.Equal("payments-api", latest.Service.State.DisplayName)
	s.True(changesAt(-30).Equal(latest.DeployedAt))
	s.Equal(projections.DeploymentStatusFailed, latest.Status, "a deployment of any status counts")
	s.Equal("Production", latest.Deployment.ChangePoint.Edges.Environment.DisplayName)
	s.Equal(rez.EnvironmentScopeSame, latest.Relation)
	s.Equal("abc123", latest.Sha)
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBeforeByPlace() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	production := s.ProductionEnvironmentID(ctx, tdb)
	eu := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU")
	us := s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US")
	h.alertSegment = &eu
	situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
	latest := func() *rez.ServiceDeployment {
		deployment, latestErr := h.briefs.LatestDeploymentBefore(ctx, situation.ID)
		s.Require().NoError(latestErr)
		return deployment
	}

	otherSegment := checkoutDeployment("us", changesAt(-5))
	otherSegment.segmentID = &us
	s.deploy(ctx, h, otherSegment)
	staging := checkoutDeployment("staging", changesAt(-2))
	staging.environmentID = h.deployments.stagingEnvironment(ctx, tdb)
	s.deploy(ctx, h, staging)
	s.Nil(latest(), "deployments to another segment or environment are left out")

	s.deploy(ctx, h, checkoutDeployment("unsegmented", changesAt(-60)))
	mayOverlap := latest()
	s.Require().NotNil(mayOverlap)
	s.True(changesAt(-60).Equal(mayOverlap.DeployedAt))
	s.Equal(rez.EnvironmentScopeMayOverlap, mayOverlap.Relation)
	s.Nil(mayOverlap.Segment)

	same := checkoutDeployment("eu", changesAt(-120))
	same.segmentID = &eu
	s.deploy(ctx, h, same)
	sameSegment := latest()
	s.Require().NotNil(sameSegment)
	s.True(changesAt(-120).Equal(sameSegment.DeployedAt), "the same segment is preferred over a newer one that may overlap")
	s.Equal(rez.EnvironmentScopeSame, sameSegment.Relation)
	s.Equal(&rez.EnvironmentScopeSegment{ID: eu, Path: []string{"EU"}}, sameSegment.Segment)

	// Observed both without a segment and in EU, a deployment to US may overlap, so it is a candidate.
	checkout, servicesErr := h.briefs.ListBriefServices(ctx, situation.ID)
	s.Require().NoError(servicesErr)
	envScope := rez.EnvironmentScope{EnvironmentID: production, SegmentIDs: []uuid.UUID{uuid.Nil, eu}}
	window := changesWindow{start: changesAt(-10), openedAt: briefOpenedAt}
	tree, treeErr := newSegmentTrees(tdb).get(ctx, production)
	s.Require().NoError(treeErr)
	fallback, fallbackErr := h.briefs.latestServiceDeploymentBefore(ctx, tree, checkout[0], envScope, window)
	s.Require().NoError(fallbackErr)
	s.Require().NotNil(fallback)
	s.Equal(rez.EnvironmentScopeMayOverlap, fallback.deployment.Relation, "the deployment to US may overlap an observation that stated no segment")
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBeforeWhereNoSegmentWasObserved() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
	latest := func() *rez.ServiceDeployment {
		deployment, latestErr := h.briefs.LatestDeploymentBefore(ctx, situation.ID)
		s.Require().NoError(latestErr)
		s.Require().NotNil(deployment)
		return deployment
	}

	eu := s.CreateEnvironmentSegment(ctx, tdb, s.ProductionEnvironmentID(ctx, tdb), nil, "EU")
	segmented := checkoutDeployment("eu", changesAt(-5))
	segmented.segmentID = &eu
	s.deploy(ctx, h, segmented)
	s.deploy(ctx, h, checkoutDeployment("older-unsegmented", changesAt(-60)))
	newest := latest()
	s.True(changesAt(-5).Equal(newest.DeployedAt), "the newest deployment, whatever its segment")
	s.Equal(&rez.EnvironmentScopeSegment{ID: eu, Path: []string{"EU"}}, newest.Segment, "shown with its own segment")
	s.Equal(rez.EnvironmentScopeMayOverlap, newest.Relation, "a deployment to a segment is not a confirmed match")

	s.deploy(ctx, h, checkoutDeployment("unsegmented", changesAt(-2)))
	unsegmented := latest()
	s.True(changesAt(-2).Equal(unsegmented.DeployedAt))
	s.Equal(rez.EnvironmentScopeSame, unsegmented.Relation, "a deployment that states no segment is the same environment scope")
}

func (s *SituationBriefServiceSuite) TestLatestDeploymentBeforeTiesByChangePoint() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"), s.serviceRef("payments-api"))
	// Payments is created first, so its change point ID is lower, while checkout comes first in service order.
	paymentsDeployment := checkoutDeployment("payments", changesAt(-30))
	paymentsDeployment.service = "payments-api"
	payments := s.deploy(ctx, h, paymentsDeployment)
	checkout := s.deploy(ctx, h, checkoutDeployment("checkout", changesAt(-30)))
	s.Require().Less(payments.ID.String(), checkout.ID.String())

	latest, latestErr := h.briefs.LatestDeploymentBefore(ctx, situation.ID)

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
		h := s.newFixture(tdb)
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		brief := s.brief(ctx, h, situation)

		s.Equal([]rez.SituationBriefUnseenKind{
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenSourceUnavailable,
			rez.SituationBriefUnseenNotRead,
			rez.SituationBriefUnseenNotRead,
		}, kinds(brief))
		s.Contains(brief.Unseen[0].Text, "no logs integration installed", "logs say why")
	})

	s.Run("no code changes integration", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments")
		h.installed.installed = append(h.installed.installed, newBriefLogReader(), newBriefMetricReader())
		h.alertExpression = "errors > 0.05"
		situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

		brief := s.brief(ctx, h, situation)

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
			h := s.newFixture(tdb)
			h.installed.install("provider-b", "deployments")
			h.installed.installed = append(h.installed.installed, newBriefLogReader(), newBriefMetricReader())
			h.alertExpression = tc.observed
			situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
			s.restateAlert(ctx, h, tc.restatedAs, briefOpenedAt.Add(30*time.Minute))

			s.Equal(tc.want, kinds(s.brief(ctx, h, situation)), "the observed episode decides")
		})
	}

	// A situation merged into another observes nothing, so it has no alert observations.
	s.Run("no alert observations", func() {
		_, tdb := s.SetupTestDatabase()
		ctx, _ := s.NewIdentity(tdb, "responder")
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments", "code_changes")
		h.installed.installed = append(h.installed.installed, newBriefLogReader(), newBriefMetricReader())
		target := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
		source := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
		merge := rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID, Explanation: "same outage"}
		_, mergeErr := h.situations.MergeSituations(ctx, merge)
		s.Require().NoError(mergeErr)

		brief := s.brief(ctx, h, source)

		s.Equal([]rez.SituationBriefUnseen{{
			Kind: rez.SituationBriefUnseenNotRead,
			Text: "Rezible does not read metrics or traces.",
		}}, brief.Unseen, "no alert is checked for an expression, and no alert metric is read")
	})

	s.Run("eleven services", func() {
		ctx, tdb := s.SetupTestDatabase()
		h := s.newFixture(tdb)
		h.installed.install("provider-b", "deployments", "code_changes")
		h.installed.installed = append(h.installed.installed, newBriefLogReader(), newBriefMetricReader())
		h.alertExpression = "errors > 0.05"
		var services []rez.KnowledgeEntityRef
		for index := range 11 {
			services = append(services, s.serviceRef("service-"+strconv.Itoa(index)))
		}
		situation := s.openSituation(ctx, h, services...)

		brief := s.brief(ctx, h, situation)

		s.Len(brief.Services, maxBriefServices)
		s.Equal([]rez.SituationBriefUnseenKind{
			rez.SituationBriefUnseenServicesCut,
			rez.SituationBriefUnseenNotRead,
		}, kinds(brief))
	})
}

func (s *SituationBriefServiceSuite) TestSituationBriefUnconfirmedMatches() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	situation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))

	// Proposals sort their values, so checkout-api is value_a for the other names but checkout.
	otherNames := map[string]kp.Status{
		"checkout-svc":    kp.StatusConfirmed,
		"checkout-server": kp.StatusRejected,
	}
	for name, status := range otherNames {
		otherRef := s.serviceRef(name)
		otherRef.ProviderResourceRef.Provider = "provider-b"
		s.openSituation(ctx, h, otherRef)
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
	s.openSituation(ctx, h, checkoutRef)

	brief := s.brief(ctx, h, situation)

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
	h := s.newFixture(tdb)
	survivorSituation := s.openSituation(ctx, h, s.serviceRef("checkout-api"))
	checkoutRef := s.serviceRef("checkout")
	checkoutRef.ProviderResourceRef.Provider = "provider-b"
	mergedSituation := s.openSituation(ctx, h, checkoutRef)
	queryOther := client.KnowledgeEntity.Query().
		Where(kne.HasLinkingAttributesWith(kela.Value("checkout")))
	otherID := queryOther.OnlyIDX(ctx)
	proposal := client.KnowledgeProposal.Query().OnlyX(ctx)

	// A judgment of the merged-away service's situation, citing it in its facts.
	mergedMembers := client.SituationObservation.Query().Where(sitobs.SituationID(mergedSituation.ID)).AllX(ctx)
	s.Require().Len(mergedMembers, 1)
	facts := schematypes.SituationFacts{
		AsOf:     h.clock.Now(),
		OpenedAt: briefOpenedAt,
		Observations: []schematypes.SituationObservationFacts{
			{Ref: "o1", SituationObservationRef: mergedMembers[0].Ref(), EntityIDs: []uuid.UUID{otherID}},
		},
		Entities: []schematypes.SituationEntityFacts{{ID: otherID, Category: "container", Kind: "service"}},
	}
	createJudgment := client.SituationJudgment.Create().
		SetSituationID(mergedSituation.ID).
		SetJudgedAt(h.clock.Now()).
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
		SetRiverJobID(1).
		SetStatus(agentturn.StatusRunning)
	turn := createTurn.SaveX(ctx)
	readParams := rez.StartProviderReadParams{
		AgentTurnID:     turn.ID,
		ToolName:        "search_logs",
		SubjectEntityID: &otherID,
		IntegrationID:   createTestIntegration(ctx, s.Require(), tdb, "installation-1").ID,
		Input:           json.RawMessage(`{"service":"` + otherID.String() + `"}`),
	}
	providerRead, _, readErr := NewProviderReadService(tdb, h.clock).StartProviderRead(ctx, readParams)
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
	_, confirmErr := confirmAsShown(memberCtx, h.proposals, proposal.ID)
	s.Require().NoError(confirmErr)
	survivorID := client.KnowledgeEntity.Query().Where(kne.Kind("service"), kne.MergedIntoIDIsNil()).OnlyIDX(ctx)

	s.Run("the brief reads both situations through the survivor", func() {
		for _, situation := range []*ent.Situation{survivorSituation, mergedSituation} {
			brief := s.brief(ctx, h, situation)
			s.Require().Len(brief.Services, 1)
			s.Equal(survivorID, brief.Services[0].Entity.ID)
		}
	})

	s.Run("proposals still list", func() {
		listed, listErr := h.proposals.ListProposals(ctx, rez.ListProposalsParams{})
		s.Require().NoError(listErr)
		s.Len(listed.Data, 1)
		matches, matchesErr := h.proposals.ListUnconfirmedMatches(ctx, []uuid.UUID{survivorID})
		s.Require().NoError(matchesErr)
		s.Empty(matches)
	})

	s.Run("the investigation's introduction reads the situation and its observations", func() {
		listed, listErr := h.situations.ListSituations(ctx, rez.ListSituationsParams{})
		s.Require().NoError(listErr)
		s.Len(listed.Data, 2)
		_, observationsErr := h.situations.LoadObservations(ctx, episodeRefs(*mergedMembers[0].AlertEpisodeID), rez.LoadSituationObservationsOptions{})
		s.Require().NoError(observationsErr)
	})

	s.Run("a judgment citing the old service does not stop evaluation", func() {
		s.Require().NoError(h.situations.EvaluateSituation(ctx, mergedSituation.ID))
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
