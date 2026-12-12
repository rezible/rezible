package db

import (
	"cmp"
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"encoding/json"
	"fmt"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	ale "github.com/rezible/rezible/ent/alertepisode"
	ali "github.com/rezible/rezible/ent/alertinstance"
	aie "github.com/rezible/rezible/ent/alertinstanceevent"
	cprop "github.com/rezible/rezible/ent/changeproposal"
	"github.com/rezible/rezible/ent/environment"
	hr "github.com/rezible/rezible/ent/humanreport"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	knev "github.com/rezible/rezible/ent/knowledgeevidence"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitact "github.com/rezible/rezible/ent/situationaction"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	saes "github.com/rezible/rezible/ent/systemanalysisentrysubject"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/internal/db/eventprojection"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type SituationServiceSuite struct {
	test.Suite
}

func TestSituationServiceSuite(t *testing.T) {
	suite.Run(t, &SituationServiceSuite{
		Suite: test.NewSuite(),
	})
}

var situationTestStart = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

type situationServiceFixture struct {
	clock      *test.Clock
	knowledge  *KnowledgeGraphIngestionService
	alerts     *AlertService
	situations *SituationService
	// investigations is the situations' investigation service, with its agent sessions.
	investigations *InvestigationService
	agents         *AiAgentSessionService
	// environmentID and segmentID are the place alertEpisode records alerts in; the production environment
	// when environmentID is unset.
	environmentID uuid.UUID
	segmentID     *uuid.UUID
	// notified are the observations captured from inserted process-situation-observation jobs, not yet processed.
	notified []uuid.UUID
	// scopeRefreshes counts the captured refresh-observation-scopes jobs.
	scopeRefreshes int
	// evaluations are the captured evaluate-situation jobs, in order.
	evaluations []jobs.EvaluateSituation
	// situationUpdates are the published situation updates, not yet delivered.
	situationUpdates []rez.EventOnSituationUpdated
	// turnUpdates are the published agent turn updates, not yet delivered.
	turnUpdates []rezai.AgentTurnUpdated
	// incidentUpdates are the incidents the situation service announced as updated.
	incidentUpdates []uuid.UUID
	jobs            rez.JobService
	analyses        rez.SystemAnalysisService
}

func (s *SituationServiceSuite) newFixture(tdb rez.Database) *situationServiceFixture {
	h := &situationServiceFixture{clock: test.NewClock(situationTestStart.Add(30 * time.Minute))}
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			switch args := args.(type) {
			case jobs.ProcessSituationObservation:
				h.notified = append(h.notified, args.Ref.AlertEpisodeID)
			case jobs.EvaluateSituation:
				if args.DueAt != nil {
					s.True(args.DueAt.Equal(opts.ScheduledAt), "an evaluation is scheduled at its due time")
				}
				h.evaluations = append(h.evaluations, args)
			case *jobs.RefreshObservationScopes:
				s.True(args.DueAt.Equal(opts.ScheduledAt), "a scope refresh is scheduled at its due time")
				h.scopeRefreshes++
			}
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
		}).
		Maybe()
	jobService.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
			for _, param := range params {
				if args, isObservation := param.Args.(jobs.ProcessSituationObservation); isObservation {
					h.notified = append(h.notified, args.Ref.AlertEpisodeID)
				}
			}
			return make([]*rivertype.JobInsertResult, len(params)), nil
		}).
		Maybe()
	knowledgeQuery, queryServiceErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(queryServiceErr)
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, NewSituationObservationService(h.clock, jobService), mergingChangePoints(tdb))
	s.Require().NoError(knowledgeErr)
	analysisService, analysisServiceErr := NewSystemAnalysisService(tdb, knowledgeQuery)
	s.Require().NoError(analysisServiceErr)

	h.knowledge = knowledge
	h.jobs = jobService
	h.analyses = analysisService
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, h.clock, tdb, jobService, NewSituationObservationService(h.clock, jobService))
	s.Require().NoError(alertsErr)
	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, msg any) error {
			switch update := msg.(type) {
			case rez.EventOnSituationUpdated:
				h.situationUpdates = append(h.situationUpdates, update)
			case rezai.AgentTurnUpdated:
				h.turnUpdates = append(h.turnUpdates, update)
			case rez.EventOnIncidentUpdated:
				h.incidentUpdates = append(h.incidentUpdates, update.IncidentId)
			}
			return nil
		}).
		Maybe()
	agentService, agentServiceErr := NewAiAgentSessionService(tdb, jobService, messageQueue)
	s.Require().NoError(agentServiceErr)
	investigations := NewInvestigationService(tdb, agentService, jobService, messageQueue, analysisService)
	h.agents = agentService
	situationService, situationServiceErr := NewSituationService(rez.SituationsConfig{}, tdb, h.clock, jobService, messageQueue, investigations, agentService, analysisService, knowledgeQuery, offJudge{t: s.T()}, []rez.SituationObservationSource{NewAlertEpisodeObservationSource(tdb, h.clock), NewWatchFindingObservationSource(tdb), NewHumanReportObservationSource(tdb)})
	s.Require().NoError(situationServiceErr)
	h.alerts = alerts
	h.situations = situationService
	h.investigations = investigations
	return h
}

func (s *SituationServiceSuite) entityRef(category kne.Category, name string) rez.KnowledgeEntityRef {
	resourceRef := rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "situations", ResourceRef: name}
	return rez.KnowledgeEntityRef{Category: category, Kind: string(category), ProviderResourceRef: resourceRef}
}

func (s *SituationServiceSuite) testEvent(ctx context.Context, tdb rez.Database, resourceRef string, at time.Time) *ent.NormalizedEvent {
	createEvent := tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("situations").
		SetProviderResourceRef(resourceRef).
		SetProviderEventSource("situation-test").
		SetProviderEventRef(uuid.NewString()).
		SetKind("alert").
		SetOccurredAt(at).
		SetLastOccurredAt(at).
		SetReceivedAt(at).
		SetAttributes([]byte(`{}`))
	event, eventErr := createEvent.Save(ctx)
	s.Require().NoError(eventErr)
	return event
}

// changeProposal projects an open pull request to the checkout repository, as the event pipeline does.
func (s *SituationServiceSuite) changeProposal(ctx context.Context, tdb rez.Database, h *situationServiceFixture, number int, title string) *ent.ChangeProposal {
	repositoryRef := "repository:" + projections.NormalizeRepositoryFullName("Acme/Checkout")
	attributes := projections.CodeChangeEventAttributes{
		Repository: projections.EntityObservation{
			Ref:         rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "situations", ResourceRef: repositoryRef},
			Category:    kne.CategoryCode,
			Kind:        knowledgegraph.EntityKindRepository,
			DisplayName: "Acme/Checkout",
		},
		DisplayName: title,
		Proposal: &projections.CodeChangeProposal{
			Kind:              projections.ProposalKindPullRequest,
			State:             projections.ProposalStateOpen,
			Number:            number,
			Title:             title,
			BaseRef:           "main",
			BaseSha:           "base",
			HeadRef:           "timeout",
			HeadSha:           "head",
			IntoDefaultBranch: true,
		},
	}
	encoded, encodeErr := json.Marshal(attributes)
	s.Require().NoError(encodeErr)
	createEvent := tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("situations").
		SetProviderResourceRef(fmt.Sprintf("change:%s:pr:%d", repositoryRef, number)).
		SetProviderEventSource("pull_request_state").
		SetProviderEventRef(uuid.NewString()).
		SetKind(projections.KindCodeChange).
		SetOccurredAt(h.clock.Now()).
		SetLastOccurredAt(h.clock.Now()).
		SetReceivedAt(h.clock.Now()).
		SetAttributes(encoded)
	event, eventErr := createEvent.Save(ctx)
	s.Require().NoError(eventErr)

	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	knowledgeQuery, knowledgeQueryErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(knowledgeQueryErr)
	proposals := NewChangeProposalService(tdb, h.clock, jobService)
	projection, projectionErr := eventprojection.NewProjectionService(tdb, h.knowledge, knowledgeQuery, nil, nil, h.alerts, nil, proposals)
	s.Require().NoError(projectionErr)
	projector, isProjected := projection.GetEventProjectorFunc(event)
	s.Require().True(isProjected)
	// The pipeline projects each event in a transaction.
	projectErr := tdb.WithTx(ctx, func(ctx context.Context, _ *ent.Client) error {
		_, projectorErr := projector(ctx, event)
		return projectorErr
	})
	s.Require().NoError(projectErr)

	proposal, queryErr := tdb.Client(ctx).ChangeProposal.Query().
		Where(cprop.Number(number)).
		Only(ctx)
	s.Require().NoError(queryErr)
	return proposal
}

func (s *SituationServiceSuite) observed(at time.Time, subject rez.KnowledgeSubjectRef) rez.KnowledgeEvidenceRef {
	return rez.KnowledgeEvidenceRef{Authority: schematypes.KnowledgeAuthorityDeclared, Kind: knev.KindObserved, Assertion: "observed", EffectiveAt: at, Subject: subject}
}

// ingestRelationship records the relationship from source to target.
func (s *SituationServiceSuite) ingestRelationship(ctx context.Context, tdb rez.Database, h *situationServiceFixture, source rez.KnowledgeEntityRef, predicate knr.Predicate, target rez.KnowledgeEntityRef) {
	event := s.testEvent(ctx, tdb, "topology", situationTestStart)
	relationshipRef := rez.ProviderResourceRef{
		Provider:          "test",
		ProviderNamespace: "situations",
		ResourceRef:       source.ProviderResourceRef.ResourceRef + "/" + target.ProviderResourceRef.ResourceRef,
	}
	relationship := rez.KnowledgeRelationshipRef{
		Predicate:           predicate,
		ProviderResourceRef: relationshipRef,
		Source:              source,
		Target:              target,
	}
	evidence := []rez.KnowledgeEvidenceRef{
		s.observed(event.OccurredAt, rez.KnowledgeSubjectRef{Entity: &source}),
		s.observed(event.OccurredAt, rez.KnowledgeSubjectRef{Entity: &target}),
		s.observed(event.OccurredAt, rez.KnowledgeSubjectRef{Relationship: &relationship}),
	}
	s.Require().NoError(h.knowledge.IngestEvidence(ctx, event, evidence...))
}

// alertEpisode records a firing critical alert of its own definition, starting `start` minutes after
// situationTestStart, whose notification observed the entities. It returns the episode.
func (s *SituationServiceSuite) alertEpisode(ctx context.Context, tdb rez.Database, h *situationServiceFixture, definition string, start int, entities ...rez.KnowledgeEntityRef) uuid.UUID {
	return s.alertEpisodeWithSeverity(ctx, tdb, h, definition, schematypes.SignalSeverityCritical, start, entities...)
}

func (s *SituationServiceSuite) alertEpisodeWithSeverity(ctx context.Context, tdb rez.Database, h *situationServiceFixture, definition string, severity schematypes.SignalSeverity, start int, entities ...rez.KnowledgeEntityRef) uuid.UUID {
	startedAt := situationTestStart.Add(time.Duration(start) * time.Minute)
	event := s.testEvent(ctx, tdb, definition, startedAt)
	definitionRef := s.entityRef(kne.CategorySignal, definition)
	evidence := []rez.KnowledgeEvidenceRef{s.observed(startedAt, rez.KnowledgeSubjectRef{Entity: &definitionRef})}
	for _, entity := range entities {
		evidence = append(evidence, s.observed(startedAt, rez.KnowledgeSubjectRef{Entity: &entity}))
	}
	s.Require().NoError(h.knowledge.IngestEvidence(ctx, event, evidence...))
	definitionAlias, aliasErr := h.knowledge.ResolveInternalSubject(ctx, rez.KnowledgeSubjectRef{Entity: &definitionRef})
	s.Require().NoError(aliasErr)

	params := rez.RecordAlertInstanceParams{
		Event:      event,
		Definition: rez.AlertDefinitionValues{KnowledgeEntityID: *definitionAlias.EntityID, Title: definition},
		Instance: rez.AlertInstanceValues{
			InstanceID:           definition,
			EnvironmentID:        cmp.Or(h.environmentID, s.ProductionEnvironmentID(ctx, tdb)),
			EnvironmentSegmentID: h.segmentID,
			Severity:             severity,
			Firing:               true,
			StartedAt:            startedAt,
		},
	}
	_, recordErr := h.alerts.RecordAlertInstance(ctx, params)
	s.Require().NoError(recordErr)
	queryEpisode := tdb.Client(ctx).AlertEpisode.Query().
		Where(ale.HasInstancesWith(ali.HasEventsWith(aie.EventID(event.ID))))
	episode, episodeErr := queryEpisode.Only(ctx)
	s.Require().NoError(episodeErr)
	return episode.ID
}

// stagingEnvironment creates a staging environment.
func (s *SituationServiceSuite) stagingEnvironment(ctx context.Context, tdb rez.Database) uuid.UUID {
	createStaging := tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModePassive)
	staging, createErr := createStaging.Save(ctx)
	s.Require().NoError(createErr)
	return staging.ID
}

// storeEntities stores the episodes' entities, as processing does first, for tests that attach them by hand.
func (s *SituationServiceSuite) storeEntities(ctx context.Context, h *situationServiceFixture, episodeIDs ...uuid.UUID) {
	observations, loadErr := h.situations.LoadObservations(ctx, episodeRefs(episodeIDs...), rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	for _, observation := range observations {
		s.Require().NoError(h.situations.storeObservationScope(ctx, observation))
	}
}

// episodeRefs references the alert episodes.
func episodeRefs(ids ...uuid.UUID) []rez.SituationObservationRef {
	refs := make([]rez.SituationObservationRef, len(ids))
	for i, id := range ids {
		refs[i] = rez.SituationObservationRef{AlertEpisodeID: id}
	}
	return refs
}

// create creates a candidate with one group per title.
func (s *SituationServiceSuite) create(ctx context.Context, h *situationServiceFixture, groups map[string][]uuid.UUID) *ent.Situation {
	params := rez.CreateSituationParams{Title: "Checkout degradation"}
	for title, episodeIDs := range groups {
		s.storeEntities(ctx, h, episodeIDs...)
		group := rez.SituationObservationGroupParams{Title: title, Observations: episodeRefs(episodeIDs...)}
		params.ObservationGroups = append(params.ObservationGroups, group)
	}
	created, createErr := h.situations.CreateSituation(ctx, params)
	s.Require().NoError(createErr)
	return created
}

func (s *SituationServiceSuite) entities(ctx context.Context, h *situationServiceFixture, situation *ent.Situation) map[uuid.UUID]bool {
	refs := make([]rez.SituationObservationRef, len(situation.Edges.Observations))
	for i, member := range situation.Edges.Observations {
		refs[i] = member.Ref()
	}
	scopes, scopesErr := h.situations.LoadObservationScopes(ctx, refs)
	s.Require().NoError(scopesErr)
	matching := make(map[uuid.UUID]bool)
	for _, entity := range situations.RuntimeEntities(scopes) {
		matching[entity.Entity.ID] = entity.Matching
	}
	return matching
}

func (s *SituationServiceSuite) members(situation *ent.Situation) map[uuid.UUID]*ent.SituationObservation {
	members := make(map[uuid.UUID]*ent.SituationObservation)
	for _, member := range situation.Edges.Observations {
		members[*member.AlertEpisodeID] = member
	}
	return members
}

func (s *SituationServiceSuite) entityID(ctx context.Context, h *situationServiceFixture, ref rez.KnowledgeEntityRef) uuid.UUID {
	alias, aliasErr := h.knowledge.ResolveInternalSubject(ctx, rez.KnowledgeSubjectRef{Entity: &ref})
	s.Require().NoError(aliasErr)
	return *alias.EntityID
}

func (s *SituationServiceSuite) TestCreateAndAttach() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	checkout := s.entityRef(kne.CategoryContainer, "checkout")
	handler := s.entityRef(kne.CategoryComponent, "checkout-handler")
	s.ingestRelationship(ctx, tdb, h, checkout, knr.PredicateContains, handler)
	var fleet []rez.KnowledgeEntityRef
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		fleet = append(fleet, s.entityRef(kne.CategoryContainer, "fleet-"+name))
	}

	seed := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5, handler)
	broad := s.alertEpisode(ctx, tdb, h, "fleet-errors", 6, fleet...)
	created := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {seed}, "Fleet": {broad}})
	sourceOf := func(episodeID uuid.UUID) *uuid.UUID {
		queryEpisode := tdb.Client(ctx).AlertEpisode.Query().
			Where(ale.ID(episodeID)).
			WithAlertDefinition(func(q *ent.AlertDefinitionQuery) {
				q.WithObservationSource()
			})
		episode, episodeErr := queryEpisode.Only(ctx)
		s.Require().NoError(episodeErr)
		return &episode.Edges.AlertDefinition.Edges.ObservationSource.ID
	}

	s.Nil(created.RaisedAt, "a new situation is a candidate")
	s.Equal(sourceOf(seed), s.members(created)[seed].ObservationSourceID, "a grouped observation stores its source")
	s.True(situationTestStart.Add(5 * time.Minute).Equal(created.OpenedAt))
	s.True(h.clock.Now().Equal(created.CreatedAt))
	s.Len(s.members(created), 2)
	entities := s.entities(ctx, h, created)
	s.Len(entities, 6)
	s.True(entities[s.entityID(ctx, h, checkout)], "a component resolves to its container")
	s.False(entities[s.entityID(ctx, h, fleet[0])], "a broad observation's entities do not match")

	shared, sharedErr := h.situations.CreateSituation(ctx, rez.CreateSituationParams{
		Title:        "Shared",
		Observations: episodeRefs(seed),
	})
	s.Require().NoError(sharedErr, "another situation may observe the same episode")
	s.Empty(shared.Edges.ObservationGroups)
	s.Nil(shared.Edges.Observations[0].ObservationGroupID)
	_, unknownErr := h.situations.CreateSituation(ctx, rez.CreateSituationParams{
		Title:        "Not an episode",
		Observations: episodeRefs(s.entityID(ctx, h, checkout)),
	})
	s.ErrorIs(unknownErr, errs.ErrInvalidInput)

	earlier := s.alertEpisode(ctx, tdb, h, "checkout-latency", 1, checkout)
	groupID := created.Edges.ObservationGroups[0].ID
	foreignGroup := AttachSituationObservationsParams{
		SituationID:  shared.ID,
		GroupID:      &groupID,
		Observations: episodeRefs(earlier),
	}
	s.ErrorIs(h.situations.AttachSituationObservations(ctx, foreignGroup), errs.ErrInvalidInput, "a group must be the situation's own")
	attach := AttachSituationObservationsParams{
		SituationID:  created.ID,
		Observations: episodeRefs(earlier, seed),
	}
	s.Require().NoError(h.situations.AttachSituationObservations(ctx, attach))
	attached, getErr := h.situations.GetSituation(ctx, sit.ID(created.ID))
	s.Require().NoError(getErr)
	s.Len(s.members(attached), 3, "an episode already observed is skipped")
	s.Nil(s.members(attached)[earlier].ObservationGroupID)
	s.Equal(sourceOf(earlier), s.members(attached)[earlier].ObservationSourceID, "an attached observation stores its source")
	s.True(situationTestStart.Add(time.Minute).Equal(attached.OpenedAt), "an earlier observation lowers the opening")
	s.Len(s.entities(ctx, h, attached), 6)
}

func (s *SituationServiceSuite) TestMembershipStaysWithinAnEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	checkout := s.entityRef(kne.CategoryContainer, "checkout")
	production := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5, checkout)
	h.environmentID = s.stagingEnvironment(ctx, tdb)
	staging := s.alertEpisode(ctx, tdb, h, "checkout-latency", 6, checkout)
	s.storeEntities(ctx, h, production, staging)

	mixed := rez.CreateSituationParams{Title: "Checkout", Observations: episodeRefs(production, staging)}
	_, mixedErr := h.situations.CreateSituation(ctx, mixed)
	s.ErrorIs(mixedErr, errs.ErrInvalidInput, "one situation's observations are in one environment")
	productionSituation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {production}})
	stagingSituation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {staging}})
	s.Equal(h.environmentID, stagingSituation.EnvironmentID, "a situation is in its observations' environment")

	attach := AttachSituationObservationsParams{SituationID: productionSituation.ID, Observations: episodeRefs(staging)}
	s.ErrorIs(h.situations.AttachSituationObservations(ctx, attach), errs.ErrInvalidInput)
	merge := rez.MergeSituationsParams{SourceID: stagingSituation.ID, TargetID: productionSituation.ID}
	_, mergeErr := h.situations.MergeSituations(ctx, merge)
	s.ErrorIs(mergeErr, errs.ErrInvalidInput)

	listed, listErr := h.situations.ListSituations(ctx, rez.ListSituationsParams{EnvironmentID: &h.environmentID})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1, "the situations a merge can target are listed by environment")
	s.Equal(stagingSituation.ID, listed.Data[0].Situation.ID)
}

func (s *SituationServiceSuite) TestMerge() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	checkout := s.entityRef(kne.CategoryContainer, "checkout")
	payments := s.entityRef(kne.CategoryContainer, "payments")
	first := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5, checkout)
	second := s.alertEpisode(ctx, tdb, h, "checkout-latency", 2, checkout)
	third := s.alertEpisode(ctx, tdb, h, "payment-errors", 3, payments)
	target := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {first}})
	source := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {second}, "Payments": {third}})

	h.clock.Advance(time.Minute)
	params := rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID, Explanation: "same outage"}
	merged, mergeErr := h.situations.MergeSituations(ctx, params)
	s.Require().NoError(mergeErr)

	s.Len(merged.Edges.ObservationGroups, 2, "same-title groups join; others move")
	members := s.members(merged)
	s.Len(members, 3)
	s.Equal("same outage", members[third].MatchExplanation)
	s.True(h.clock.Now().Equal(members[second].AttachedAt), "a merge resets attachment time")
	s.True(situationTestStart.Add(2 * time.Minute).Equal(merged.OpenedAt))
	s.True(s.entities(ctx, h, merged)[s.entityID(ctx, h, payments)])

	closed, getErr := h.situations.GetSituation(ctx, sit.ID(source.ID))
	s.Require().NoError(getErr)
	s.Equal(sit.CloseReasonMerged, *closed.CloseReason)
	s.Equal(target.ID, closed.Edges.MergedInto.ID, "the source names its target")
	s.Empty(closed.Edges.Observations)
	s.Equal(sitact.ActionMerged, s.lastAction(closed).Action)
	s.Equal(identity.Session.UserID, *s.lastAction(closed).UserID, "the merge records the person")

	_, closedErr := h.situations.MergeSituations(ctx, params)
	s.ErrorIs(closedErr, errs.ErrConflict)

	s.Run("merging the target again moves its sources onto the new target", func() {
		later := s.alertEpisode(ctx, tdb, h, "checkout-saturation", 2, checkout)
		next := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {later}})
		onwardParams := rez.MergeSituationsParams{SourceID: target.ID, TargetID: next.ID}
		h.situationUpdates = nil
		_, onwardErr := h.situations.MergeSituations(ctx, onwardParams)
		s.Require().NoError(onwardErr)
		s.Contains(h.situationUpdates, rez.EventOnSituationUpdated{SituationID: source.ID}, "the redirected situation's notices refresh")

		earliest, earliestErr := h.situations.GetSituation(ctx, sit.ID(source.ID))
		s.Require().NoError(earliestErr)
		s.Equal(next.ID, *earliest.MergedIntoID)
	})
}

func (s *SituationServiceSuite) TestLifecycleVerbs() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	episode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	created := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {episode}})
	actionCount := func(situation *ent.Situation) int { return len(situation.Edges.Actions) }

	muted, muteErr := h.situations.SetSituationMute(ctx, created.ID, &rez.SituationMute{Reason: sit.MuteReasonNotNoteworthy})
	s.Require().NoError(muteErr)
	again, _ := h.situations.SetSituationMute(ctx, created.ID, &rez.SituationMute{Reason: sit.MuteReasonNotNoteworthy})
	s.Equal(actionCount(muted), actionCount(again), "the same reason is a no-op")
	h.clock.Advance(time.Minute)
	remuted, _ := h.situations.SetSituationMute(ctx, created.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Equal(actionCount(muted)+1, actionCount(remuted))
	s.True(muted.MutedAt.Equal(*remuted.MutedAt), "a new reason keeps the mute time")

	held, holdErr := h.situations.SetSituationHold(ctx, created.ID, &rez.SituationHold{})
	s.Require().NoError(holdErr)
	s.True(h.clock.Now().Add(situations.HoldDefault).Equal(*held.HoldUntil))
	_, pastErr := h.situations.SetSituationHold(ctx, created.ID, &rez.SituationHold{Until: new(situationTestStart)})
	s.ErrorIs(pastErr, errs.ErrInvalidInput)

	raised, raiseErr := h.situations.RaiseSituation(ctx, created.ID, rez.RaiseSituationParams{Reason: "looks real"})
	s.Require().NoError(raiseErr)
	s.Nil(raised.MutedAt, "raising clears a mute")
	s.Equal([]sitact.Action{sitact.ActionMuted, sitact.ActionMuted, sitact.ActionHeld, sitact.ActionUnmuted, sitact.ActionRaised}, s.actions(raised))
	s.Equal(identity.Session.UserID, *raised.Edges.Actions[0].UserID)
	reraised, _ := h.situations.RaiseSituation(ctx, created.ID, rez.RaiseSituationParams{})
	s.True(raised.RaisedAt.Equal(*reraised.RaisedAt))
	s.Equal(actionCount(raised), actionCount(reraised))

	_, closeErr := h.situations.CloseSituation(ctx, created.ID, rez.CloseSituationParams{Note: "recovered"})
	s.Require().NoError(closeErr)
	_, closedMuteErr := h.situations.SetSituationMute(ctx, created.ID, nil)
	s.ErrorIs(closedMuteErr, errs.ErrConflict)
}

// knownEntity records the entity as observed and returns its ID.
func (s *SituationServiceSuite) knownEntity(ctx context.Context, tdb rez.Database, h *situationServiceFixture, ref rez.KnowledgeEntityRef) uuid.UUID {
	event := s.testEvent(ctx, tdb, ref.ProviderResourceRef.ResourceRef, situationTestStart)
	s.Require().NoError(h.knowledge.IngestEvidence(ctx, event, s.observed(situationTestStart, rez.KnowledgeSubjectRef{Entity: &ref})))
	return s.entityID(ctx, h, ref)
}

// serviceRef references a service entity.
func (s *SituationServiceSuite) serviceRef(name string) rez.KnowledgeEntityRef {
	ref := s.entityRef(kne.CategoryContainer, name)
	ref.Kind = knowledgegraph.EntityKindService
	return ref
}

// report reports a situation about the service, if any, in the only production environment.
func (s *SituationServiceSuite) report(ctx context.Context, h *situationServiceFixture, title string, serviceID *uuid.UUID) *ent.Situation {
	reported, reportErr := h.situations.ReportSituation(ctx, rez.ReportSituationParams{Title: title, ServiceEntityID: serviceID})
	s.Require().NoError(reportErr)
	return reported
}

func (s *SituationServiceSuite) TestReportingASituationRaisesIt() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	checkoutID := s.knownEntity(ctx, tdb, h, s.serviceRef("checkout"))
	reference := "chat:message:1"
	params := rez.ReportSituationParams{
		Title:           "Checkout is slow",
		Description:     "Customers say checkout hangs\nsince noon",
		ServiceEntityID: &checkoutID,
		Reference:       &reference,
	}
	reported, reportErr := h.situations.ReportSituation(ctx, params)
	s.Require().NoError(reportErr)

	s.Equal(s.ProductionEnvironmentID(ctx, tdb), reported.EnvironmentID, "without an environment, the only production one")
	s.NotNil(reported.RaisedAt)
	s.NotNil(reported.InvestigationID, "its investigation starts")
	s.Equal(sitact.ActionRaised, s.lastAction(reported).Action)
	s.Equal(identity.Session.UserID, *s.lastAction(reported).UserID, "the reporter raised it")
	s.Require().Len(reported.Edges.Observations, 1)
	s.Nil(reported.Edges.Observations[0].ObservationSourceID, "a report has no observation source")
	s.True(s.entities(ctx, h, reported)[checkoutID], "a report is about its service")
	described, describeErr := h.situations.DescribeSituation(ctx, reported.ID)
	s.Require().NoError(describeErr)
	envelope := described.Observations[0].Envelope
	s.False(envelope.Active, "a report never holds correlation open")
	s.Nil(envelope.FinishedAt)
	s.Equal("Customers say checkout hangs", envelope.Summary)

	again, againErr := h.situations.ReportSituation(ctx, params)
	s.Require().NoError(againErr)
	s.Equal(reported.ID, again.ID, "a retry returns the first report's situation")
	reports, countErr := tdb.Client(ctx).HumanReport.Query().Where(hr.Reference(reference)).Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(1, reports)

	s.Run("any active environment may be picked", func() {
		stagingID := s.stagingEnvironment(ctx, tdb)
		staging, stagingErr := h.situations.ReportSituation(ctx, rez.ReportSituationParams{Title: "Staging is down", EnvironmentID: &stagingID})
		s.Require().NoError(stagingErr)
		s.Equal(stagingID, staging.EnvironmentID, "a passive environment is allowed")
	})

	s.Run("the place and service must be valid", func() {
		archive := tdb.Client(ctx).Environment.Create().
			SetDisplayName("Old").
			SetIsProduction(false).
			SetWatchMode(environment.WatchModeWatched).
			SetArchivedAt(h.clock.Now())
		archived, archiveErr := archive.Save(ctx)
		s.Require().NoError(archiveErr)
		queueID := s.knownEntity(ctx, tdb, h, s.entityRef(kne.CategoryContainer, "queue"))
		createProduction := tdb.Client(ctx).Environment.Create().
			SetDisplayName("Production EU").
			SetIsProduction(true).
			SetWatchMode(environment.WatchModeWatched)
		s.Require().NoError(createProduction.Exec(ctx))
		cases := map[string]rez.ReportSituationParams{
			"an archived environment":                {Title: "Old", EnvironmentID: &archived.ID},
			"an entity that is not a service":        {Title: "Queue", EnvironmentID: &reported.EnvironmentID, ServiceEntityID: &queueID},
			"no environment with several production": {Title: "Somewhere"},
		}
		for name, invalid := range cases {
			_, invalidErr := h.situations.ReportSituation(ctx, invalid)
			s.Equal(errs.CodeInvalidInput, errs.CodeOf(invalidErr), name)
			s.NotEmpty(errs.PublicMessage(invalidErr), name)
		}
	})
}

func (s *SituationServiceSuite) TestAReportedSituationClosesOnlyByAPerson() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	reported := s.report(ctx, h, "Checkout is slow", nil)

	h.clock.Advance(situations.CandidateMaxAge + time.Hour)
	open, deadline := s.evaluate(ctx, h, reported.ID)
	s.Nil(open.ClosedAt, "a report does not finish on its own")
	s.Nil(deadline)

	s.Run("a merge target keeps it open past its quiet period", func() {
		resolvedEpisode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
		s.resolve(ctx, tdb, h, "checkout-errors", 5, 10)
		raisedTarget := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {resolvedEpisode}})
		_, raiseErr := h.situations.RaiseSituation(ctx, raisedTarget.ID, rez.RaiseSituationParams{StartInvestigation: true})
		s.Require().NoError(raiseErr)
		s.evaluate(ctx, h, raisedTarget.ID)
		candidateTarget := s.create(ctx, h, map[string][]uuid.UUID{"Payments": {s.alertEpisode(ctx, tdb, h, "payment-errors", 5)}})
		second := s.report(ctx, h, "Payments are failing", nil)
		for sourceID, targetID := range map[uuid.UUID]uuid.UUID{reported.ID: raisedTarget.ID, second.ID: candidateTarget.ID} {
			_, mergeErr := h.situations.MergeSituations(ctx, rez.MergeSituationsParams{SourceID: sourceID, TargetID: targetID})
			s.Require().NoError(mergeErr)
		}

		h.clock.Advance(situations.CandidateMaxAge + time.Hour)
		for name, id := range map[string]uuid.UUID{"a raised target": raisedTarget.ID, "a candidate target": candidateTarget.ID} {
			target, _ := s.evaluate(ctx, h, id)
			s.Nil(target.ClosedAt, name)
		}
		queryMoved := tdb.Client(ctx).SituationObservation.Query().
			Where(sitobs.SituationID(raisedTarget.ID), sitobs.HumanReportIDNotNil())
		moved, movedErr := queryMoved.Only(ctx)
		s.Require().NoError(movedErr)
		s.NotZero(moved.ObservedRevision, "the target's investigation sees the moved report")

		closed, closeErr := h.situations.CloseSituation(ctx, raisedTarget.ID, rez.CloseSituationParams{})
		s.Require().NoError(closeErr)
		described, describeErr := h.situations.DescribeSituation(ctx, closed.ID)
		s.Require().NoError(describeErr)
		for _, observation := range described.Observations {
			s.Require().NotNil(observation.Envelope.FinishedAt)
		}
		reportRef := rez.SituationObservationRef{HumanReportID: *reported.Edges.Observations[0].HumanReportID}
		envelopes, loadErr := h.situations.LoadObservationEnvelopes(ctx, []rez.SituationObservationRef{reportRef})
		s.Require().NoError(loadErr)
		s.True(closed.ClosedAt.Equal(*envelopes[reportRef].FinishedAt), "a report finishes when a person closes its situation")
	})
}

func (s *SituationServiceSuite) TestAReportHoldsCorrelationOnlyWithinTheActivityWindow() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	checkout := s.serviceRef("checkout")
	payments := s.serviceRef("payments")
	checkoutReport := s.report(ctx, h, "Checkout is slow", new(s.knownEntity(ctx, tdb, h, checkout)))
	paymentsReport := s.report(ctx, h, "Payments are failing", new(s.knownEntity(ctx, tdb, h, payments)))

	joining := s.alertEpisode(ctx, tdb, h, "checkout-errors", 25, checkout)
	s.processNotified(ctx, h)
	s.Equal(checkoutReport.ID, s.placed(ctx, tdb, h, joining)[0].ID, "an alert on the reported service joins the report")

	h.clock.Advance(situations.SharedEntityWindow + time.Hour)
	late := s.alertEpisode(ctx, tdb, h, "payment-errors", 7*60+30, payments)
	s.processNotified(ctx, h)
	s.NotEqual(paymentsReport.ID, s.placed(ctx, tdb, h, late)[0].ID, "a report past the activity window pulls in nothing")
}

func (s *SituationServiceSuite) TestStartingAnInvestigationDoesNotRaise() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	episode := s.alertEpisodeWithSeverity(ctx, tdb, h, "checkout-errors", schematypes.SignalSeverityWarning, 25)
	candidate := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {episode}})

	started, startErr := h.situations.StartSituationInvestigation(ctx, candidate.ID)
	s.Require().NoError(startErr)
	s.Require().NotNil(started.InvestigationID)
	s.Nil(started.RaisedAt)
	again, againErr := h.situations.StartSituationInvestigation(ctx, candidate.ID)
	s.Require().NoError(againErr)
	s.Equal(started.InvestigationID, again.InvestigationID, "starting again changes nothing")

	muted := s.create(ctx, h, map[string][]uuid.UUID{"Cart": {s.alertEpisode(ctx, tdb, h, "cart-errors", 25)}})
	_, muteErr := h.situations.SetSituationMute(ctx, muted.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	_, mutedErr := h.situations.StartSituationInvestigation(ctx, muted.ID)
	s.ErrorIs(mutedErr, errs.ErrConflict)
	s.NotEmpty(errs.PublicMessage(mutedErr), "a person is told why")

	_, closeErr := h.situations.CloseSituation(ctx, muted.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	_, closedErr := h.situations.StartSituationInvestigation(ctx, muted.ID)
	s.ErrorIs(closedErr, errs.ErrConflict)
}

func (s *SituationServiceSuite) TestInvestigationNotStartedReasonLastsUntilOneStarts() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 25)}})
	_, raiseErr := h.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	// Evaluation records the reason when an automatic raise reaches the limit.
	recordReason := tdb.Client(ctx).Situation.UpdateOneID(situation.ID).
		SetInvestigationNotStartedReason(sit.InvestigationNotStartedReasonAutomaticLimit)
	s.Require().NoError(recordReason.Exec(ctx))

	_, muteErr := h.situations.SetSituationMute(ctx, situation.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	unmuted, unmuteErr := h.situations.SetSituationMute(ctx, situation.ID, nil)
	s.Require().NoError(unmuteErr)
	s.Equal(sit.InvestigationNotStartedReasonAutomaticLimit, *unmuted.InvestigationNotStartedReason, "muting keeps the reason")

	started, startErr := h.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(startErr)
	s.NotNil(started.InvestigationID)
	s.Nil(started.InvestigationNotStartedReason, "starting an investigation clears the reason")
}

func (s *SituationServiceSuite) TestPersonsRaiseOverBudgetStartsNoInvestigation() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	candidate := s.create(ctx, h, map[string][]uuid.UUID{"Payments": {s.alertEpisode(ctx, tdb, h, "payment-errors", 25)}})
	alreadyRaised := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 25)}})
	_, raiseErr := h.situations.RaiseSituation(ctx, alreadyRaised.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	recordTurnUsage(ctx, s.Require(), tdb, time.Now(), agentTokenBudget, 0, 0)

	raised, raiseErr := h.situations.RaiseSituation(ctx, candidate.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(raiseErr)
	s.NotNil(raised.RaisedAt, "a person's raise still applies")
	s.Nil(raised.InvestigationID)
	s.Equal(sit.InvestigationNotStartedReasonBudget, *raised.InvestigationNotStartedReason)

	_, startErr := h.situations.RaiseSituation(ctx, alreadyRaised.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.ErrorIs(startErr, errs.ErrAgentTokenBudgetUsed, "a raise that would only start the investigation is refused")
}

func (s *SituationServiceSuite) TestActionCaptureAndInvestigationShareTheSituationAnalysis() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 25)}})
	recordTurnUsage(ctx, s.Require(), tdb, time.Now(), agentTokenBudget, 0, 0)
	raised, raiseErr := h.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(raiseErr)
	s.Require().Nil(raised.InvestigationID, "the budget delays the investigation")

	// Action capture resolves the analysis through the same path, before the investigation starts.
	analysisID, analysisErr := h.situations.situationAnalysis(ctx, situation.ID)
	s.Require().NoError(analysisErr)
	again, againErr := h.situations.situationAnalysis(ctx, situation.ID)
	s.Require().NoError(againErr)
	s.Equal(analysisID, again, "a later capture uses the same analysis")

	clearUsage := tdb.Client(ctx).AgentTurn.Update().
		SetInputTokens(0)
	s.Require().NoError(clearUsage.Exec(ctx))
	started, startErr := h.situations.StartSituationInvestigation(ctx, situation.ID)
	s.Require().NoError(startErr)
	s.Require().NotNil(started.InvestigationID)
	s.Equal(&analysisID, started.SystemAnalysisID)
	investigation, investigationErr := tdb.Client(ctx).Investigation.Get(ctx, *started.InvestigationID)
	s.Require().NoError(investigationErr)
	s.Equal(analysisID, investigation.SystemAnalysisID, "the investigation uses the situation's analysis")
}

func (s *SituationServiceSuite) TestClosingRecordsAPersonsClose() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	_, _, declare := s.newIncidents(ctx, tdb, h)

	firing := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)}})
	_, raiseErr := h.situations.RaiseSituation(ctx, firing.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	muted := s.create(ctx, h, map[string][]uuid.UUID{"Payments": {s.alertEpisode(ctx, tdb, h, "payment-errors", 5)}})
	_, muteErr := h.situations.SetSituationMute(ctx, muted.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	withIncident := s.create(ctx, h, map[string][]uuid.UUID{"Cart": {s.alertEpisode(ctx, tdb, h, "cart-errors", 5)}})
	declare(withIncident.ID)

	cases := map[string]uuid.UUID{
		"a raised situation with a firing alert":  firing.ID,
		"a muted situation":                       muted.ID,
		"a situation with an unresolved incident": withIncident.ID,
	}
	for name, id := range cases {
		closed, closeErr := h.situations.CloseSituation(ctx, id, rez.CloseSituationParams{Note: "handled"})
		s.Require().NoError(closeErr, name)
		s.Equal(sit.CloseReasonClosed, *closed.CloseReason, name)
		s.Equal(identity.Session.UserID, *s.lastAction(closed).UserID, name)
	}

	s.Run("closing again keeps the original close", func() {
		before, getErr := h.situations.GetSituation(ctx, sit.ID(firing.ID))
		s.Require().NoError(getErr)
		h.clock.Advance(time.Minute)
		again, againErr := h.situations.CloseSituation(ctx, firing.ID, rez.CloseSituationParams{Note: "again"})
		s.Require().NoError(againErr)
		s.True(before.ClosedAt.Equal(*again.ClosedAt))
		s.Equal("handled", s.lastAction(again).Reason)
		s.Equal(len(before.Edges.Actions), len(again.Edges.Actions))
	})

	s.Run("closing a situation Rezible closed or a person merged is a conflict", func() {
		stabilizing := s.alertEpisode(ctx, tdb, h, "search-errors", 5)
		s.resolve(ctx, tdb, h, "search-errors", 5, 10)
		stabilized := s.create(ctx, h, map[string][]uuid.UUID{"Search": {stabilizing}})
		_, stabilizedRaiseErr := h.situations.RaiseSituation(ctx, stabilized.ID, rez.RaiseSituationParams{})
		s.Require().NoError(stabilizedRaiseErr)
		expired := s.create(ctx, h, map[string][]uuid.UUID{"Login": {s.alertEpisode(ctx, tdb, h, "login-errors", 5)}})
		dismissed := s.create(ctx, h, map[string][]uuid.UUID{"Email": {s.alertEpisode(ctx, tdb, h, "email-errors", 5)}})
		_, dismissedMuteErr := h.situations.SetSituationMute(ctx, dismissed.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
		s.Require().NoError(dismissedMuteErr)
		mergeSource := s.create(ctx, h, map[string][]uuid.UUID{"Queue": {s.alertEpisode(ctx, tdb, h, "queue-errors", 5)}})
		mergeTarget := s.create(ctx, h, map[string][]uuid.UUID{"Worker": {s.alertEpisode(ctx, tdb, h, "worker-errors", 5)}})
		merge := rez.MergeSituationsParams{SourceID: mergeSource.ID, TargetID: mergeTarget.ID}
		_, mergeErr := h.situations.MergeSituations(ctx, merge)
		s.Require().NoError(mergeErr)

		h.clock.Set(expired.CreatedAt.Add(situations.CandidateMaxAge))
		for _, id := range []uuid.UUID{stabilized.ID, expired.ID, dismissed.ID} {
			s.evaluate(ctx, h, id)
		}
		reasons := map[uuid.UUID]sit.CloseReason{
			stabilized.ID:  sit.CloseReasonStabilized,
			expired.ID:     sit.CloseReasonExpired,
			dismissed.ID:   sit.CloseReasonDismissed,
			mergeSource.ID: sit.CloseReasonMerged,
		}
		for id, reason := range reasons {
			before, getErr := h.situations.GetSituation(ctx, sit.ID(id))
			s.Require().NoError(getErr)
			s.Require().Equal(reason, *before.CloseReason)
			_, conflictErr := h.situations.CloseSituation(ctx, id, rez.CloseSituationParams{})
			s.ErrorIs(conflictErr, errs.ErrConflict, string(reason))
			s.Contains(errs.PublicMessage(conflictErr), string(reason), "the conflict tells the person the reason")
		}
	})
}

func (s *SituationServiceSuite) actions(situation *ent.Situation) []sitact.Action {
	actions := make([]sitact.Action, len(situation.Edges.Actions))
	for i, action := range situation.Edges.Actions {
		actions[i] = action.Action
	}
	return actions
}

// newIncidents returns the incident services over the fixture's situations, with incident management on, and a
// function that declares an incident linking the given situations.
func (s *SituationServiceSuite) newIncidents(ctx context.Context, tdb rez.Database, h *situationServiceFixture) (*IncidentDetailsService, *IncidentManagementService, func(...uuid.UUID) *ent.Incident) {
	msgs := mocks.NewMockMessageQueue(s.T())
	msgs.EXPECT().
		Publish(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, msg any) error {
			if update, isUpdate := msg.(rez.EventOnSituationUpdated); isUpdate {
				h.situationUpdates = append(h.situationUpdates, update)
			}
			return nil
		}).
		Maybe()
	retrospectives, retrospectivesErr := NewRetrospectiveService(tdb, nil)
	s.Require().NoError(retrospectivesErr)
	details, detailsErr := NewIncidentDetailsService(tdb, msgs, h.jobs, h.situations)
	s.Require().NoError(detailsErr)
	orgs, orgsErr := NewOrganizationService(tdb, nil)
	s.Require().NoError(orgsErr)
	management, managementErr := NewIncidentManagementService(tdb, msgs, orgs, h.situations, retrospectives, details, h.analyses)
	s.Require().NoError(managementErr)

	client := tdb.Client(ctx)
	organizationID, organizationErr := client.Organization.Query().OnlyID(ctx)
	s.Require().NoError(organizationErr)
	_, enableErr := orgs.SetPreferences(ctx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(true)
	})
	s.Require().NoError(enableErr)
	declarerCtx, declarerID := s.declarer(ctx, tdb)

	declare := func(situationIDs ...uuid.UUID) *ent.Incident {
		params := rez.DeclareIncidentParams{
			Title:        "Checkout outage",
			SituationIDs: situationIDs,
			DeclaredByID: declarerID,
		}
		// Linking existing situations runs without a user, as a link from a system flow does; reporting the
		// incident's own situation needs the declarer.
		declareCtx := ctx
		if len(situationIDs) == 0 {
			declareCtx = declarerCtx
		}
		declared, declareErr := management.Declare(declareCtx, params)
		s.Require().NoError(declareErr)
		return declared
	}
	return details, management, declare
}

// declarer acts as the tenant's first user, who declares the helpers' incidents.
func (s *SituationServiceSuite) declarer(ctx context.Context, tdb rez.Database) (context.Context, uuid.UUID) {
	declarerID, declarerErr := tdb.Client(ctx).User.Query().FirstID(ctx)
	s.Require().NoError(declarerErr)
	tenantID, _ := execution.GetContext(ctx).TenantID()
	session := &ent.UserAuthSession{UserID: declarerID, TenantID: tenantID, Role: userauthsession.RoleMember}
	return execution.NewUserContext(ctx, session), declarerID
}

func (s *SituationServiceSuite) TestIncidentLinks() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	incidents, _, declare := s.newIncidents(ctx, tdb, h)

	episode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	candidate := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {episode}})
	linked := declare(candidate.ID)
	raised, getErr := h.situations.GetSituation(ctx, sit.ID(candidate.ID))
	s.Require().NoError(getErr)
	s.NotNil(raised.RaisedAt)
	s.NotNil(raised.InvestigationID, "linking an incident starts the investigation")
	s.Equal(linked.ID, raised.Edges.Incidents[0].ID)

	listed, listErr := h.situations.ListSituations(ctx, rez.ListSituationsParams{})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Require().Len(listed.Data[0].Situation.Edges.Incidents, 1)
	s.Equal(linked.ID, listed.Data[0].Situation.Edges.Incidents[0].ID)

	onlyErr := incidents.UnlinkSituation(ctx, linked.ID, candidate.ID)
	s.Equal(errs.CodeConflict, errs.CodeOf(onlyErr), "a declared incident keeps a situation")
	other := s.create(ctx, h, map[string][]uuid.UUID{"Payments": {s.alertEpisode(ctx, tdb, h, "payment-errors", 5)}})
	s.Require().NoError(incidents.LinkSituation(ctx, linked.ID, other.ID))
	s.Require().NoError(incidents.UnlinkSituation(ctx, linked.ID, candidate.ID))
	unlinked, unlinkedErr := h.situations.GetSituation(ctx, sit.ID(candidate.ID))
	s.Require().NoError(unlinkedErr)
	s.Empty(unlinked.Edges.Incidents)
	s.NotNil(unlinked.RaisedAt, "unlinking changes no stage")
}

func (s *SituationServiceSuite) TestLinkingAClosedSituationRecordsTheLinkOnly() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	incidents, _, declare := s.newIncidents(ctx, tdb, h)

	episode := s.alertEpisode(ctx, tdb, h, "payment-errors", 5)
	closed := s.create(ctx, h, map[string][]uuid.UUID{"Payments": {episode}})
	before, closeErr := h.situations.CloseSituation(ctx, closed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	linked := declare()

	s.Require().NoError(incidents.LinkSituation(ctx, linked.ID, closed.ID))
	after, getErr := h.situations.GetSituation(ctx, sit.ID(closed.ID))
	s.Require().NoError(getErr)
	s.Require().Len(after.Edges.Incidents, 1)
	s.Equal(linked.ID, after.Edges.Incidents[0].ID)
	s.Nil(after.RaisedAt)
	s.Equal(before.CloseReason, after.CloseReason)
	s.True(before.ClosedAt.Equal(*after.ClosedAt))
	s.Nil(after.InvestigationID)
	s.Nil(after.InvestigationNotStartedReason)
	s.Equal(s.actions(before), s.actions(after))
}

func (s *SituationServiceSuite) TestArchivingAnIncidentUnlinksItsSituations() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	incidents, _, declare := s.newIncidents(ctx, tdb, h)

	episode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {episode}})
	archived := declare(situation.ID)
	kept := declare()

	h.evaluations = nil
	s.Require().NoError(incidents.ArchiveIncident(ctx, archived.ID))
	s.Contains(h.evaluations, jobs.EvaluateSituation{SituationID: situation.ID}, "its situations re-evaluate")
	unlinked, getErr := h.situations.GetSituation(ctx, sit.ID(situation.ID))
	s.Require().NoError(getErr)
	s.Empty(unlinked.Edges.Incidents)
	listed, listErr := incidents.ListIncidents(ctx, rez.ListIncidentsParams{})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Equal(kept.ID, listed.Data[0].ID)
}

func (s *SituationServiceSuite) TestIncidentChangesRefreshSituationNotices() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	incidents, management, declare := s.newIncidents(ctx, tdb, h)
	raised := func(name string) *ent.Situation {
		situation := s.create(ctx, h, map[string][]uuid.UUID{name: {s.alertEpisode(ctx, tdb, h, name, 5)}})
		_, raiseErr := h.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
		s.Require().NoError(raiseErr)
		return situation
	}

	s.Run("linking a raised situation", func() {
		situation := raised("checkout-errors")
		incident := declare()
		h.situationUpdates = nil

		s.Require().NoError(incidents.LinkSituation(ctx, incident.ID, situation.ID))

		s.Contains(h.situationUpdates, rez.EventOnSituationUpdated{SituationID: situation.ID})
	})

	s.Run("resolving an incident linked to a closed situation", func() {
		situation := raised("payment-errors")
		_, closeErr := h.situations.CloseSituation(ctx, situation.ID, rez.CloseSituationParams{})
		s.Require().NoError(closeErr)
		incident := declare(situation.ID)
		h.situationUpdates = nil

		resolution := rez.AddIncidentMilestoneParams{IncidentID: incident.ID, Kind: im.KindResolution, Source: "web"}
		_, resolveErr := management.AddMilestone(ctx, resolution)
		s.Require().NoError(resolveErr)

		s.Contains(h.situationUpdates, rez.EventOnSituationUpdated{SituationID: situation.ID})
	})
}

func (s *SituationServiceSuite) TestEvidenceChangesRefreshSituationNotices() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	episode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {episode}})
	_, raiseErr := h.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	h.situationUpdates = nil

	joined := s.alertEpisode(ctx, tdb, h, "checkout-latency", 6)
	s.storeEntities(ctx, h, joined)
	attach := AttachSituationObservationsParams{SituationID: situation.ID, Observations: episodeRefs(joined)}
	s.Require().NoError(h.situations.AttachSituationObservations(ctx, attach))
	s.Require().NoError(h.situations.EvaluateSituation(ctx, situation.ID))

	s.Contains(h.situationUpdates, rez.EventOnSituationUpdated{SituationID: situation.ID}, "a signal joining a raised situation refreshes its notice")
}

func (s *SituationServiceSuite) TestInvestigationChangesRefreshSituationNotices() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	episode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {episode}})
	_, raiseErr := h.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	refreshed := rez.EventOnSituationUpdated{SituationID: situation.ID}

	h.situationUpdates = nil
	started, startErr := h.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(startErr)
	s.Require().NotNil(started.InvestigationID)
	s.Contains(h.situationUpdates, refreshed, "an investigation started on a raised situation refreshes its notice")
	investigation, getErr := tdb.Client(ctx).Investigation.Get(ctx, *started.InvestigationID)
	s.Require().NoError(getErr)
	firstTurn, turnErr := tdb.Client(ctx).AgentTurn.Query().
		Where(agentturn.AgentSessionID(investigation.AgentSessionID)).
		Only(ctx)
	s.Require().NoError(turnErr)

	for _, status := range []agentturn.Status{agentturn.StatusFailed, agentturn.StatusAborted, agentturn.StatusQueued} {
		h.situationUpdates = nil
		event := &rezai.AgentTurnUpdated{AgentSessionId: investigation.AgentSessionID, AgentTurnId: firstTurn.ID, Status: status}
		s.Require().NoError(h.investigations.onAgentTurnUpdated(ctx, event))
		s.Contains(h.situationUpdates, refreshed, "a turn update to %s refreshes the notice", status)
	}

	// deliverTurnUpdates delivers the published turn updates to the investigation, as the message queue would.
	deliverTurnUpdates := func() {
		for _, update := range h.turnUpdates {
			s.Require().NoError(h.investigations.onAgentTurnUpdated(ctx, &update))
		}
		h.turnUpdates = nil
	}

	s.Run("a requested turn refreshes the notice", func() {
		s.Require().NoError(firstTurn.Update().SetStatus(agentturn.StatusCompleted).Exec(ctx))
		revision := rez.RecordInvestigationEvidenceRevisionParams{
			InvestigationID: investigation.ID,
			Explanation:     "A new alert joined.",
			CallerKey:       "refresh-test",
		}
		_, recordErr := h.investigations.RecordInvestigationEvidenceRevision(ctx, revision)
		s.Require().NoError(recordErr)
		h.situationUpdates = nil
		h.turnUpdates = nil
		s.Require().NoError(h.investigations.UpdateInvestigation(ctx, investigation.ID))
		deliverTurnUpdates()
		s.Contains(h.situationUpdates, refreshed)
	})

	s.Run("a person's retry refreshes the notice", func() {
		queryLatest := tdb.Client(ctx).AgentTurn.Query().
			Where(agentturn.AgentSessionID(investigation.AgentSessionID), agentturn.StatusEQ(agentturn.StatusQueued))
		requested, latestErr := queryLatest.Only(ctx)
		s.Require().NoError(latestErr)
		s.Require().NoError(requested.Update().SetStatus(agentturn.StatusFailed).Exec(ctx))
		h.situationUpdates = nil
		h.turnUpdates = nil
		_, retryErr := h.agents.RetryAgentTurn(ctx, requested.ID)
		s.Require().NoError(retryErr)
		deliverTurnUpdates()
		s.Contains(h.situationUpdates, refreshed)
	})
}

// observationSourceID is the ID of the observation source of the episode's definition.
func (s *SituationServiceSuite) observationSourceID(ctx context.Context, tdb rez.Database, episodeID uuid.UUID) uuid.UUID {
	queryEpisode := tdb.Client(ctx).AlertEpisode.Query().
		Where(ale.ID(episodeID)).
		WithAlertDefinition(func(q *ent.AlertDefinitionQuery) {
			q.WithObservationSource()
		})
	episode, episodeErr := queryEpisode.Only(ctx)
	s.Require().NoError(episodeErr)
	return episode.Edges.AlertDefinition.Edges.ObservationSource.ID
}

func (s *SituationServiceSuite) TestSetObservationSourceAttention() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	h := s.newFixture(tdb)
	episodeID := s.alertEpisode(ctx, tdb, h, "checkout-errors", 0)
	sourceID := s.observationSourceID(ctx, tdb, episodeID)
	notified := len(h.notified)

	unchanged, defaultErr := h.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelDefault)
	s.Require().NoError(defaultErr)
	s.Nil(unchanged.AttentionSetAt, "setting the current level changes nothing")
	s.Nil(unchanged.AttentionSetByUserID)
	s.Len(h.notified, notified, "setting the current level does not notify")

	watched, watchErr := h.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(watchErr)
	s.Equal(obsrc.AttentionLevelWatchOnly, watched.AttentionLevel)
	s.Require().NotNil(watched.AttentionSetAt)
	s.NotNil(watched.AttentionSetByUserID)
	s.Equal(append(h.notified[:notified:notified], episodeID), h.notified, "a change notifies the source's unclosed episode")

	h.clock.Advance(time.Hour)
	again, againErr := h.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(againErr)
	s.Require().NotNil(again.AttentionSetAt)
	s.True(watched.AttentionSetAt.Equal(*again.AttentionSetAt), "setting the current level keeps when it was set")
	s.Len(h.notified, notified+1)

	closeEpisode := tdb.Client(ctx).AlertEpisode.UpdateOneID(episodeID).SetClosedAt(h.clock.Now())
	s.Require().NoError(closeEpisode.Exec(ctx))
	_, joinErr := h.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelJoinOnly)
	s.Require().NoError(joinErr)
	s.Len(h.notified, notified+1, "a closed episode is not notified of attention changes")
}

func (s *SituationServiceSuite) TestDescribeSituation() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	checkoutErrors := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	latency := s.alertEpisode(ctx, tdb, h, "checkout-latency", 6)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {checkoutErrors, latency}})

	detail, describeErr := h.situations.DescribeSituation(ctx, situation.ID)
	s.Require().NoError(describeErr)
	s.Require().Len(detail.Observations, 2)
	titles := map[uuid.UUID]string{checkoutErrors: "checkout-errors", latency: "checkout-latency"}
	for i, described := range detail.Observations {
		s.Equal(detail.Situation.Edges.Observations[i].ID, described.Observation.ID, "observations keep their loaded order")
		s.Equal(described.Observation.Ref(), described.Envelope.Ref, "each observation is paired with its own envelope")
		s.Equal(titles[*described.Observation.AlertEpisodeID], described.Envelope.Title)
	}
}

func (s *SituationServiceSuite) TestListSituationsByStageAndMute() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	ids := make(map[string]uuid.UUID)
	for _, name := range []string{"candidate", "raised", "muted", "closed"} {
		episode := s.alertEpisode(ctx, tdb, h, name, 5)
		ids[name] = s.create(ctx, h, map[string][]uuid.UUID{name: {episode}}).ID
	}
	_, raiseErr := h.situations.RaiseSituation(ctx, ids["raised"], rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	_, muteErr := h.situations.SetSituationMute(ctx, ids["muted"], &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	_, closeErr := h.situations.CloseSituation(ctx, ids["closed"], rez.CloseSituationParams{})
	s.Require().NoError(closeErr)

	list := func(params rez.ListSituationsParams) []uuid.UUID {
		listed, listErr := h.situations.ListSituations(ctx, params)
		s.Require().NoError(listErr)
		var listedIDs []uuid.UUID
		for _, listedSituation := range listed.Data {
			listedIDs = append(listedIDs, listedSituation.Situation.ID)
		}
		return listedIDs
	}
	candidates := rez.ListSituationsParams{Stages: []rez.SituationStage{rez.SituationStageCandidate}, Muted: new(false)}
	s.ElementsMatch([]uuid.UUID{ids["candidate"]}, list(candidates))
	open := rez.ListSituationsParams{Stages: []rez.SituationStage{rez.SituationStageRaised, rez.SituationStageClosed}}
	s.ElementsMatch([]uuid.UUID{ids["raised"], ids["closed"]}, list(open))
	s.ElementsMatch([]uuid.UUID{ids["muted"]}, list(rez.ListSituationsParams{Muted: new(true)}))
}

func (s *SituationServiceSuite) TestSituationsAreNumberedAndSearchableByReference() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	firstEpisode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	secondEpisode := s.alertEpisode(ctx, tdb, h, "payment-errors", 5)
	first := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {firstEpisode}})
	second := s.create(ctx, h, map[string][]uuid.UUID{"Payments": {secondEpisode}})
	s.Equal("SIT-1", first.Reference())
	s.Equal("SIT-2", second.Reference())

	listed, listErr := h.situations.ListSituations(ctx, rez.ListSituationsParams{Search: "SIT-2"})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Equal(second.ID, listed.Data[0].Situation.ID)
}

func (s *SituationServiceSuite) TestListSituationsCountsObservations() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	checkout := s.create(ctx, h, map[string][]uuid.UUID{
		"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 5), s.alertEpisode(ctx, tdb, h, "checkout-latency", 5)},
	})
	payments := s.create(ctx, h, map[string][]uuid.UUID{
		"Payments": {s.alertEpisode(ctx, tdb, h, "payment-errors", 5)},
	})

	listed, listErr := h.situations.ListSituations(ctx, rez.ListSituationsParams{})
	s.Require().NoError(listErr)
	counts := make(map[uuid.UUID]int)
	for _, listedSituation := range listed.Data {
		s.Empty(listedSituation.Situation.Edges.Observations, "listing does not load observations")
		counts[listedSituation.Situation.ID] = listedSituation.ObservationCount
	}
	s.Equal(map[uuid.UUID]int{checkout.ID: 2, payments.ID: 1}, counts)
}

func (s *SituationServiceSuite) TestInvestigationReadsItsSituation() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	first := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)
	second := s.alertEpisode(ctx, tdb, h, "checkout-latency", 6)
	other := s.alertEpisode(ctx, tdb, h, "payment-errors", 5)
	s.create(ctx, h, map[string][]uuid.UUID{"Payments": {other}})
	params := rez.CreateSituationParams{
		Title:        "Checkout degradation",
		Observations: episodeRefs(first, second),
		Raise:        &rez.RaiseSituationParams{StartInvestigation: true},
	}
	created, createErr := h.situations.CreateSituation(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(created.InvestigationID)

	investigated, getErr := h.situations.GetInvestigationSituation(ctx, *created.InvestigationID)
	s.Require().NoError(getErr)
	s.Equal(created.ID, investigated.ID)
	var members []rez.SituationObservationRef
	for _, member := range investigated.Edges.Observations {
		members = append(members, member.Ref())
	}
	s.ElementsMatch(episodeRefs(first, second), members, "the investigation reads every observation")
}

func (s *SituationServiceSuite) TestInvestigationAnalysisDeduplicatesSubjects() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	episode := s.alertEpisode(ctx, tdb, h, "checkout-errors", 5, s.entityRef(kne.CategoryContainer, "checkout"))
	params := rez.CreateSituationParams{
		Title:        "Checkout degradation",
		Observations: episodeRefs(episode),
		Raise:        &rez.RaiseSituationParams{StartInvestigation: true},
	}
	created, createErr := h.situations.CreateSituation(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(created.InvestigationID)
	queryInvestigation := tdb.Client(ctx).Investigation.Query()
	investigation, investigationErr := queryInvestigation.Only(ctx)
	s.Require().NoError(investigationErr)
	eventIDs, eventsErr := h.situations.ListSituationEventIDs(ctx, created.ID)
	s.Require().NoError(eventsErr)
	s.Require().Len(eventIDs, 1)

	countSubjects := func() int {
		queryEntries := tdb.Client(ctx).SystemAnalysisEntry.Query().
			Where(sae.AnalysisID(investigation.SystemAnalysisID))
		entries, entriesErr := queryEntries.All(ctx)
		s.Require().NoError(entriesErr)
		s.Require().Len(entries, 1)
		s.Equal("normalized_event:"+eventIDs[0].String(), *entries[0].Reference)
		querySubjects := tdb.Client(ctx).SystemAnalysisEntrySubject.Query().
			Where(saes.EntryID(entries[0].ID))
		subjects, subjectsErr := querySubjects.Count(ctx)
		s.Require().NoError(subjectsErr)
		return subjects
	}
	subjects := countSubjects()
	s.Positive(subjects)
	s.Require().NoError(h.situations.prepareOrRefreshSituationAnalysis(ctx, investigation.SystemAnalysisID, eventIDs))
	s.Equal(subjects, countSubjects(), "refreshing adds no duplicate subjects")
}

func (s *SituationServiceSuite) TestSystemHazardRetirementAndRiskAssessmentRevisions() {
	ctx, tdb := s.SetupTestDatabase()

	knowledge, knowledgeServiceErr := NewKnowledgeGraphIngestionService(tdb, discardedObservationNotices{}, mergingChangePoints(tdb))
	s.Require().NoError(knowledgeServiceErr)

	hazards, hazardServiceErr := NewSystemHazardService(tdb, knowledge)
	s.Require().NoError(hazardServiceErr)

	hazardParams := rez.CreateSystemHazardParams{
		Title:                 "Database unavailable",
		Description:           "A required datastore cannot serve requests.",
		PotentialConsequences: "Requests fail or become unavailable.",
	}

	hazard, createErr := hazards.CreateSystemHazard(ctx, hazardParams)
	s.Require().NoError(createErr)

	firstParams := rez.AddSystemHazardRiskAssessmentParams{
		SystemHazardID: hazard.ID,
		Likelihood:     "possible",
		Consequence:    "major",
		RiskLevel:      "high",
		AssessedAt:     time.Now().UTC(),
	}

	first, firstErr := hazards.AddSystemHazardRiskAssessment(ctx, firstParams)
	s.Require().NoError(firstErr)

	secondParams := rez.AddSystemHazardRiskAssessmentParams{
		SystemHazardID: hazard.ID,
		Likelihood:     "likely",
		Consequence:    "major",
		RiskLevel:      "critical",
		Rationale:      "Recent capacity data increased confidence.",
		AssessedAt:     time.Now().UTC().Add(time.Minute),
	}

	second, secondErr := hazards.AddSystemHazardRiskAssessment(ctx, secondParams)
	s.Require().NoError(secondErr)
	s.Equal(1, first.Revision)
	s.Equal(2, second.Revision)

	latest, latestErr := hazards.GetLatestSystemHazardRiskAssessment(ctx, hazard.ID)
	s.Require().NoError(latestErr)
	s.Equal(second.ID, latest.ID)

	retired, retireErr := hazards.RetireSystemHazard(ctx, hazard.ID)
	s.Require().NoError(retireErr)
	s.Equal("retired", string(retired.Status))
}
