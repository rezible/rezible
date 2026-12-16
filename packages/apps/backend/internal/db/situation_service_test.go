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

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	ale "github.com/rezible/rezible/ent/alertepisode"
	ali "github.com/rezible/rezible/ent/alertinstance"
	aie "github.com/rezible/rezible/ent/alertinstanceevent"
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
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/situations"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
	aimocks "github.com/rezible/rezible/test/mocks/pkg/ai"
)

type SituationServiceSuite struct {
	dbTestSuite
}

func TestSituationServiceSuite(t *testing.T) {
	suite.Run(t, &SituationServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

var situationTestStart = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

type situationServiceFixture struct {
	s          *dbTestSuite
	tdb        rez.Database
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

// newSituationServiceFixture is the situation service fixture over the database.
func (s *dbTestSuite) newSituationServiceFixture(ctx context.Context, tdb rez.Database) *situationServiceFixture {
	f := &situationServiceFixture{s: s, tdb: tdb, clock: test.NewClock(situationTestStart.Add(30 * time.Minute))}
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			switch args := args.(type) {
			case jobs.ProcessSituationObservation:
				f.notified = append(f.notified, args.Ref.AlertEpisodeID)
			case jobs.EvaluateSituation:
				if args.DueAt != nil {
					s.True(args.DueAt.Equal(opts.ScheduledAt), "an evaluation is scheduled at its due time")
				}
				f.evaluations = append(f.evaluations, args)
			case *jobs.RefreshObservationScopes:
				s.True(args.DueAt.Equal(opts.ScheduledAt), "a scope refresh is scheduled at its due time")
				f.scopeRefreshes++
			}
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
		}).
		Maybe()
	jobService.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
			for _, param := range params {
				if args, isObservation := param.Args.(jobs.ProcessSituationObservation); isObservation {
					f.notified = append(f.notified, args.Ref.AlertEpisodeID)
				}
			}
			return make([]*rivertype.JobInsertResult, len(params)), nil
		}).
		Maybe()
	knowledgeQuery, queryServiceErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(queryServiceErr)
	knowledge, knowledgeErr := NewKnowledgeGraphIngestionService(tdb, NewSituationObservationService(f.clock, jobService), f.s.mergingChangePoints(f.tdb))
	s.Require().NoError(knowledgeErr)
	analysisService, analysisServiceErr := NewSystemAnalysisService(tdb)
	s.Require().NoError(analysisServiceErr)

	f.knowledge = knowledge
	f.jobs = jobService
	f.analyses = analysisService
	alerts, alertsErr := NewAlertService(rez.DefaultConfig().Alerts, f.clock, tdb, jobService, NewSituationObservationService(f.clock, jobService))
	s.Require().NoError(alertsErr)
	messageQueue := mocks.NewMockMessageQueue(s.T())
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, msg any) error {
			switch update := msg.(type) {
			case rez.EventOnSituationUpdated:
				f.situationUpdates = append(f.situationUpdates, update)
			case rezai.AgentTurnUpdated:
				f.turnUpdates = append(f.turnUpdates, update)
			case rez.EventOnIncidentUpdated:
				f.incidentUpdates = append(f.incidentUpdates, update.IncidentId)
			}
			return nil
		}).
		Maybe()
	agentService, agentServiceErr := NewAiAgentSessionService(tdb, jobService, messageQueue)
	s.Require().NoError(agentServiceErr)
	investigations := NewInvestigationService(tdb, agentService, jobService, messageQueue, analysisService)
	f.agents = agentService
	// The model judge is off, so its workflow never runs.
	offJudge := aimocks.NewMockAiWorkflow[rezai.SituationJudgeInput, rezai.SituationJudgeOutput](s.T())
	situationService, situationServiceErr := NewSituationService(rez.SituationsConfig{}, tdb, f.clock, jobService, messageQueue, investigations, agentService, analysisService, knowledgeQuery, offJudge, []rez.SituationObservationSource{NewAlertEpisodeObservationSource(tdb, f.clock), NewWatchFindingObservationSource(tdb), NewHumanReportObservationSource(tdb)})
	s.Require().NoError(situationServiceErr)
	f.alerts = alerts
	f.situations = situationService
	f.investigations = investigations
	return f
}

func (f *situationServiceFixture) entityRef(category kne.Category, name string) rez.KnowledgeEntityRef {
	resourceRef := rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "situations", ResourceRef: name}
	return rez.KnowledgeEntityRef{Category: category, Kind: string(category), ProviderResourceRef: resourceRef}
}

func (f *situationServiceFixture) testEvent(ctx context.Context, resourceRef string, at time.Time) *ent.NormalizedEvent {
	createEvent := f.tdb.Client(ctx).NormalizedEvent.Create().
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
	f.s.Require().NoError(eventErr)
	return event
}

func (f *situationServiceFixture) observed(at time.Time, subject rez.KnowledgeSubjectRef) rez.KnowledgeEvidenceRef {
	return rez.KnowledgeEvidenceRef{Authority: schematypes.KnowledgeAuthorityDeclared, Kind: knev.KindObserved, Assertion: "observed", EffectiveAt: at, Subject: subject}
}

// ingestRelationship records the relationship from source to target.
func (f *situationServiceFixture) ingestRelationship(ctx context.Context, source rez.KnowledgeEntityRef, predicate knr.Predicate, target rez.KnowledgeEntityRef) {
	event := f.testEvent(ctx, "topology", situationTestStart)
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
		f.observed(event.OccurredAt, rez.KnowledgeSubjectRef{Entity: &source}),
		f.observed(event.OccurredAt, rez.KnowledgeSubjectRef{Entity: &target}),
		f.observed(event.OccurredAt, rez.KnowledgeSubjectRef{Relationship: &relationship}),
	}
	f.s.Require().NoError(f.knowledge.IngestEvidence(ctx, event, evidence...))
}

// alertEpisode records a firing critical alert of its own definition, starting `start` minutes after
// situationTestStart, whose notification observed the entities. It returns the episode.
func (f *situationServiceFixture) alertEpisode(ctx context.Context, definition string, start int, entities ...rez.KnowledgeEntityRef) uuid.UUID {
	return f.alertEpisodeWithSeverity(ctx, definition, schematypes.SignalSeverityCritical, start, entities...)
}

func (f *situationServiceFixture) alertEpisodeWithSeverity(ctx context.Context, definition string, severity schematypes.SignalSeverity, start int, entities ...rez.KnowledgeEntityRef) uuid.UUID {
	tdb := f.tdb
	startedAt := situationTestStart.Add(time.Duration(start) * time.Minute)
	event := f.testEvent(ctx, definition, startedAt)
	definitionRef := f.entityRef(kne.CategorySignal, definition)
	evidence := []rez.KnowledgeEvidenceRef{f.observed(startedAt, rez.KnowledgeSubjectRef{Entity: &definitionRef})}
	for _, entity := range entities {
		evidence = append(evidence, f.observed(startedAt, rez.KnowledgeSubjectRef{Entity: &entity}))
	}
	f.s.Require().NoError(f.knowledge.IngestEvidence(ctx, event, evidence...))
	definitionAlias, aliasErr := f.knowledge.ResolveInternalSubject(ctx, rez.KnowledgeSubjectRef{Entity: &definitionRef})
	f.s.Require().NoError(aliasErr)

	params := rez.RecordAlertInstanceParams{
		Event:      event,
		Definition: rez.AlertDefinitionValues{KnowledgeEntityID: *definitionAlias.EntityID, Title: definition},
		Instance: rez.AlertInstanceValues{
			InstanceID:           definition,
			EnvironmentID:        cmp.Or(f.environmentID, f.s.ProductionEnvironmentID(ctx, tdb)),
			EnvironmentSegmentID: f.segmentID,
			Severity:             severity,
			Firing:               true,
			StartedAt:            startedAt,
		},
	}
	_, recordErr := f.alerts.RecordAlertInstance(ctx, params)
	f.s.Require().NoError(recordErr)
	queryEpisode := tdb.Client(ctx).AlertEpisode.Query().
		Where(ale.HasInstancesWith(ali.HasEventsWith(aie.EventID(event.ID))))
	episode, episodeErr := queryEpisode.Only(ctx)
	f.s.Require().NoError(episodeErr)
	return episode.ID
}

// stagingEnvironment creates a staging environment.
func (f *situationServiceFixture) stagingEnvironment(ctx context.Context) uuid.UUID {
	createStaging := f.tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModePassive)
	staging, createErr := createStaging.Save(ctx)
	f.s.Require().NoError(createErr)
	return staging.ID
}

// storeEntities stores the episodes' entities, as processing does first, for tests that attach them by hand.
func (f *situationServiceFixture) storeEntities(ctx context.Context, episodeIDs ...uuid.UUID) {
	observations, loadErr := f.situations.LoadObservations(ctx, f.s.episodeRefs(episodeIDs...), rez.LoadSituationObservationsOptions{})
	f.s.Require().NoError(loadErr)
	for _, observation := range observations {
		f.s.Require().NoError(f.situations.storeObservationScope(ctx, observation))
	}
}

// episodeRefs references the alert episodes.
func (s *dbTestSuite) episodeRefs(ids ...uuid.UUID) []rez.SituationObservationRef {
	refs := make([]rez.SituationObservationRef, len(ids))
	for i, id := range ids {
		refs[i] = rez.SituationObservationRef{AlertEpisodeID: id}
	}
	return refs
}

// create creates a candidate with one group per title.
func (f *situationServiceFixture) create(ctx context.Context, groups map[string][]uuid.UUID) *ent.Situation {
	params := rez.CreateSituationParams{Title: "Checkout degradation"}
	for title, episodeIDs := range groups {
		f.storeEntities(ctx, episodeIDs...)
		group := rez.SituationObservationGroupParams{Title: title, Observations: f.s.episodeRefs(episodeIDs...)}
		params.ObservationGroups = append(params.ObservationGroups, group)
	}
	created, createErr := f.situations.CreateSituation(ctx, params)
	f.s.Require().NoError(createErr)
	return created
}

func (f *situationServiceFixture) entities(ctx context.Context, situation *ent.Situation) map[uuid.UUID]bool {
	refs := make([]rez.SituationObservationRef, len(situation.Edges.Observations))
	for i, member := range situation.Edges.Observations {
		refs[i] = member.Ref()
	}
	scopes, scopesErr := f.situations.LoadObservationScopes(ctx, refs)
	f.s.Require().NoError(scopesErr)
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

func (f *situationServiceFixture) entityID(ctx context.Context, ref rez.KnowledgeEntityRef) uuid.UUID {
	alias, aliasErr := f.knowledge.ResolveInternalSubject(ctx, rez.KnowledgeSubjectRef{Entity: &ref})
	f.s.Require().NoError(aliasErr)
	return *alias.EntityID
}

func (s *SituationServiceSuite) TestCreateAndAttach() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	handler := f.entityRef(kne.CategoryComponent, "checkout-handler")
	f.ingestRelationship(ctx, checkout, knr.PredicateContains, handler)
	var fleet []rez.KnowledgeEntityRef
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		fleet = append(fleet, f.entityRef(kne.CategoryContainer, "fleet-"+name))
	}

	seed := f.alertEpisode(ctx, "checkout-errors", 5, handler)
	broad := f.alertEpisode(ctx, "fleet-errors", 6, fleet...)
	created := f.create(ctx, map[string][]uuid.UUID{"Checkout": {seed}, "Fleet": {broad}})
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
	s.True(f.clock.Now().Equal(created.CreatedAt))
	s.Len(s.members(created), 2)
	entities := f.entities(ctx, created)
	s.Len(entities, 6)
	s.True(entities[f.entityID(ctx, checkout)], "a component resolves to its container")
	s.False(entities[f.entityID(ctx, fleet[0])], "a broad observation's entities do not match")

	shared, sharedErr := f.situations.CreateSituation(ctx, rez.CreateSituationParams{
		Title:        "Shared",
		Observations: s.episodeRefs(seed),
	})
	s.Require().NoError(sharedErr, "another situation may observe the same episode")
	s.Empty(shared.Edges.ObservationGroups)
	s.Nil(shared.Edges.Observations[0].ObservationGroupID)
	_, unknownErr := f.situations.CreateSituation(ctx, rez.CreateSituationParams{
		Title:        "Not an episode",
		Observations: s.episodeRefs(f.entityID(ctx, checkout)),
	})
	s.ErrorIs(unknownErr, errs.ErrInvalidInput)

	earlier := f.alertEpisode(ctx, "checkout-latency", 1, checkout)
	groupID := created.Edges.ObservationGroups[0].ID
	foreignGroup := AttachSituationObservationsParams{
		SituationID:  shared.ID,
		GroupID:      &groupID,
		Observations: s.episodeRefs(earlier),
	}
	s.ErrorIs(f.situations.AttachSituationObservations(ctx, foreignGroup), errs.ErrInvalidInput, "a group must be the situation's own")
	attach := AttachSituationObservationsParams{
		SituationID:  created.ID,
		Observations: s.episodeRefs(earlier, seed),
	}
	s.Require().NoError(f.situations.AttachSituationObservations(ctx, attach))
	attached, getErr := f.situations.GetSituation(ctx, sit.ID(created.ID))
	s.Require().NoError(getErr)
	s.Len(s.members(attached), 3, "an episode already observed is skipped")
	s.Nil(s.members(attached)[earlier].ObservationGroupID)
	s.Equal(sourceOf(earlier), s.members(attached)[earlier].ObservationSourceID, "an attached observation stores its source")
	s.True(situationTestStart.Add(time.Minute).Equal(attached.OpenedAt), "an earlier observation lowers the opening")
	s.Len(f.entities(ctx, attached), 6)
}

func (s *SituationServiceSuite) TestMembershipStaysWithinAnEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	production := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	f.environmentID = f.stagingEnvironment(ctx)
	staging := f.alertEpisode(ctx, "checkout-latency", 6, checkout)
	f.storeEntities(ctx, production, staging)

	mixed := rez.CreateSituationParams{Title: "Checkout", Observations: s.episodeRefs(production, staging)}
	_, mixedErr := f.situations.CreateSituation(ctx, mixed)
	s.ErrorIs(mixedErr, errs.ErrInvalidInput, "one situation's observations are in one environment")
	productionSituation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {production}})
	stagingSituation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {staging}})
	s.Equal(f.environmentID, stagingSituation.EnvironmentID, "a situation is in its observations' environment")

	attach := AttachSituationObservationsParams{SituationID: productionSituation.ID, Observations: s.episodeRefs(staging)}
	s.ErrorIs(f.situations.AttachSituationObservations(ctx, attach), errs.ErrInvalidInput)
	merge := rez.MergeSituationsParams{SourceID: stagingSituation.ID, TargetID: productionSituation.ID}
	_, mergeErr := f.situations.MergeSituations(ctx, merge)
	s.ErrorIs(mergeErr, errs.ErrInvalidInput)

	listed, listErr := f.situations.ListSituations(ctx, rez.ListSituationsParams{EnvironmentID: &f.environmentID})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1, "the situations a merge can target are listed by environment")
	s.Equal(stagingSituation.ID, listed.Data[0].Situation.ID)
}

func (s *SituationServiceSuite) TestMerge() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "responder")
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	payments := f.entityRef(kne.CategoryContainer, "payments")
	first := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	second := f.alertEpisode(ctx, "checkout-latency", 2, checkout)
	third := f.alertEpisode(ctx, "payment-errors", 3, payments)
	target := f.create(ctx, map[string][]uuid.UUID{"Checkout": {first}})
	source := f.create(ctx, map[string][]uuid.UUID{"Checkout": {second}, "Payments": {third}})

	f.clock.Advance(time.Minute)
	params := rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID, Explanation: "same outage"}
	merged, mergeErr := f.situations.MergeSituations(ctx, params)
	s.Require().NoError(mergeErr)

	s.Len(merged.Edges.ObservationGroups, 2, "same-title groups join; others move")
	members := s.members(merged)
	s.Len(members, 3)
	s.Equal("same outage", members[third].MatchExplanation)
	s.True(f.clock.Now().Equal(members[second].AttachedAt), "a merge resets attachment time")
	s.True(situationTestStart.Add(2 * time.Minute).Equal(merged.OpenedAt))
	s.True(f.entities(ctx, merged)[f.entityID(ctx, payments)])

	closed, getErr := f.situations.GetSituation(ctx, sit.ID(source.ID))
	s.Require().NoError(getErr)
	s.Equal(sit.CloseReasonMerged, *closed.CloseReason)
	s.Equal(target.ID, closed.Edges.MergedInto.ID, "the source names its target")
	s.Empty(closed.Edges.Observations)
	s.Equal(sitact.ActionMerged, s.lastAction(closed).Action)
	s.Equal(identity.Session.UserID, *s.lastAction(closed).UserID, "the merge records the person")

	_, closedErr := f.situations.MergeSituations(ctx, params)
	s.ErrorIs(closedErr, errs.ErrConflict)

	s.Run("merging the target again moves its sources onto the new target", func() {
		later := f.alertEpisode(ctx, "checkout-saturation", 2, checkout)
		next := f.create(ctx, map[string][]uuid.UUID{"Checkout": {later}})
		onwardParams := rez.MergeSituationsParams{SourceID: target.ID, TargetID: next.ID}
		f.situationUpdates = nil
		_, onwardErr := f.situations.MergeSituations(ctx, onwardParams)
		s.Require().NoError(onwardErr)
		s.Contains(f.situationUpdates, rez.EventOnSituationUpdated{SituationID: source.ID}, "the redirected situation's notices refresh")

		earliest, earliestErr := f.situations.GetSituation(ctx, sit.ID(source.ID))
		s.Require().NoError(earliestErr)
		s.Equal(next.ID, *earliest.MergedIntoID)
	})
}

func (s *SituationServiceSuite) TestLifecycleVerbs() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "responder")
	f := s.newSituationServiceFixture(ctx, tdb)
	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	created := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	actionCount := func(situation *ent.Situation) int { return len(situation.Edges.Actions) }

	muted, muteErr := f.situations.SetSituationMute(ctx, created.ID, &rez.SituationMute{Reason: sit.MuteReasonNotNoteworthy})
	s.Require().NoError(muteErr)
	again, _ := f.situations.SetSituationMute(ctx, created.ID, &rez.SituationMute{Reason: sit.MuteReasonNotNoteworthy})
	s.Equal(actionCount(muted), actionCount(again), "the same reason is a no-op")
	f.clock.Advance(time.Minute)
	remuted, _ := f.situations.SetSituationMute(ctx, created.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Equal(actionCount(muted)+1, actionCount(remuted))
	s.True(muted.MutedAt.Equal(*remuted.MutedAt), "a new reason keeps the mute time")

	held, holdErr := f.situations.SetSituationHold(ctx, created.ID, &rez.SituationHold{})
	s.Require().NoError(holdErr)
	s.True(f.clock.Now().Add(situations.HoldDefault).Equal(*held.HoldUntil))
	_, pastErr := f.situations.SetSituationHold(ctx, created.ID, &rez.SituationHold{Until: new(situationTestStart)})
	s.ErrorIs(pastErr, errs.ErrInvalidInput)

	raised, raiseErr := f.situations.RaiseSituation(ctx, created.ID, rez.RaiseSituationParams{Reason: "looks real"})
	s.Require().NoError(raiseErr)
	s.Nil(raised.MutedAt, "raising clears a mute")
	s.Equal([]sitact.Action{sitact.ActionMuted, sitact.ActionMuted, sitact.ActionHeld, sitact.ActionUnmuted, sitact.ActionRaised}, s.actions(raised))
	s.Equal(identity.Session.UserID, *raised.Edges.Actions[0].UserID)
	reraised, _ := f.situations.RaiseSituation(ctx, created.ID, rez.RaiseSituationParams{})
	s.True(raised.RaisedAt.Equal(*reraised.RaisedAt))
	s.Equal(actionCount(raised), actionCount(reraised))

	_, closeErr := f.situations.CloseSituation(ctx, created.ID, rez.CloseSituationParams{Note: "recovered"})
	s.Require().NoError(closeErr)
	_, closedMuteErr := f.situations.SetSituationMute(ctx, created.ID, nil)
	s.ErrorIs(closedMuteErr, errs.ErrConflict)
}

// knownEntity records the entity as observed and returns its ID.
func (f *situationServiceFixture) knownEntity(ctx context.Context, ref rez.KnowledgeEntityRef) uuid.UUID {
	event := f.testEvent(ctx, ref.ProviderResourceRef.ResourceRef, situationTestStart)
	f.s.Require().NoError(f.knowledge.IngestEvidence(ctx, event, f.observed(situationTestStart, rez.KnowledgeSubjectRef{Entity: &ref})))
	return f.entityID(ctx, ref)
}

// serviceRef references a service entity.
func (f *situationServiceFixture) serviceRef(name string) rez.KnowledgeEntityRef {
	ref := f.entityRef(kne.CategoryContainer, name)
	ref.Kind = knowledgegraph.EntityKindService
	return ref
}

// report reports a situation about the service, if any, in the only production environment.
func (f *situationServiceFixture) report(ctx context.Context, title string, serviceID *uuid.UUID) *ent.Situation {
	reported, reportErr := f.situations.ReportSituation(ctx, rez.ReportSituationParams{Title: title, ServiceEntityID: serviceID})
	f.s.Require().NoError(reportErr)
	return reported
}

func (s *SituationServiceSuite) TestReportingASituationRaisesIt() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "responder")
	f := s.newSituationServiceFixture(ctx, tdb)
	checkoutID := f.knownEntity(ctx, f.serviceRef("checkout"))
	reference := "chat:message:1"
	params := rez.ReportSituationParams{
		Title:           "Checkout is slow",
		Description:     "Customers say checkout hangs\nsince noon",
		ServiceEntityID: &checkoutID,
		Reference:       &reference,
	}
	reported, reportErr := f.situations.ReportSituation(ctx, params)
	s.Require().NoError(reportErr)

	s.Equal(s.ProductionEnvironmentID(ctx, tdb), reported.EnvironmentID, "without an environment, the only production one")
	s.NotNil(reported.RaisedAt)
	s.NotNil(reported.InvestigationID, "its investigation starts")
	s.Equal(sitact.ActionRaised, s.lastAction(reported).Action)
	s.Equal(identity.Session.UserID, *s.lastAction(reported).UserID, "the reporter raised it")
	s.Require().Len(reported.Edges.Observations, 1)
	s.Nil(reported.Edges.Observations[0].ObservationSourceID, "a report has no observation source")
	s.True(f.entities(ctx, reported)[checkoutID], "a report is about its service")
	described, describeErr := f.situations.DescribeSituation(ctx, reported.ID)
	s.Require().NoError(describeErr)
	envelope := described.Observations[0].Envelope
	s.False(envelope.Active, "a report never holds correlation open")
	s.Nil(envelope.FinishedAt)
	s.Equal("Customers say checkout hangs", envelope.Summary)

	again, againErr := f.situations.ReportSituation(ctx, params)
	s.Require().NoError(againErr)
	s.Equal(reported.ID, again.ID, "a retry returns the first report's situation")
	reports, countErr := tdb.Client(ctx).HumanReport.Query().Where(hr.Reference(reference)).Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(1, reports)

	s.Run("any active environment may be picked", func() {
		stagingID := f.stagingEnvironment(ctx)
		staging, stagingErr := f.situations.ReportSituation(ctx, rez.ReportSituationParams{Title: "Staging is down", EnvironmentID: &stagingID})
		s.Require().NoError(stagingErr)
		s.Equal(stagingID, staging.EnvironmentID, "a passive environment is allowed")
	})

	s.Run("the place and service must be valid", func() {
		archive := tdb.Client(ctx).Environment.Create().
			SetDisplayName("Old").
			SetIsProduction(false).
			SetWatchMode(environment.WatchModeWatched).
			SetArchivedAt(f.clock.Now())
		archived, archiveErr := archive.Save(ctx)
		s.Require().NoError(archiveErr)
		queueID := f.knownEntity(ctx, f.entityRef(kne.CategoryContainer, "queue"))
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
			_, invalidErr := f.situations.ReportSituation(ctx, invalid)
			s.Equal(errs.CodeInvalidInput, errs.CodeOf(invalidErr), name)
			s.NotEmpty(errs.PublicMessage(invalidErr), name)
		}
	})
}

func (s *SituationServiceSuite) TestAReportedSituationClosesOnlyByAPerson() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "responder")
	f := s.newSituationServiceFixture(ctx, tdb)
	reported := f.report(ctx, "Checkout is slow", nil)

	f.clock.Advance(situations.CandidateMaxAge + time.Hour)
	open, deadline := f.evaluate(ctx, reported.ID)
	s.Nil(open.ClosedAt, "a report does not finish on its own")
	s.Nil(deadline)

	s.Run("a merge target keeps it open past its quiet period", func() {
		resolvedEpisode := f.alertEpisode(ctx, "checkout-errors", 5)
		f.resolve(ctx, "checkout-errors", 5, 10)
		raisedTarget := f.create(ctx, map[string][]uuid.UUID{"Checkout": {resolvedEpisode}})
		_, raiseErr := f.situations.RaiseSituation(ctx, raisedTarget.ID, rez.RaiseSituationParams{StartInvestigation: true})
		s.Require().NoError(raiseErr)
		f.evaluate(ctx, raisedTarget.ID)
		candidateTarget := f.create(ctx, map[string][]uuid.UUID{"Payments": {f.alertEpisode(ctx, "payment-errors", 5)}})
		second := f.report(ctx, "Payments are failing", nil)
		for sourceID, targetID := range map[uuid.UUID]uuid.UUID{reported.ID: raisedTarget.ID, second.ID: candidateTarget.ID} {
			_, mergeErr := f.situations.MergeSituations(ctx, rez.MergeSituationsParams{SourceID: sourceID, TargetID: targetID})
			s.Require().NoError(mergeErr)
		}

		f.clock.Advance(situations.CandidateMaxAge + time.Hour)
		for name, id := range map[string]uuid.UUID{"a raised target": raisedTarget.ID, "a candidate target": candidateTarget.ID} {
			target, _ := f.evaluate(ctx, id)
			s.Nil(target.ClosedAt, name)
		}
		queryMoved := tdb.Client(ctx).SituationObservation.Query().
			Where(sitobs.SituationID(raisedTarget.ID), sitobs.HumanReportIDNotNil())
		moved, movedErr := queryMoved.Only(ctx)
		s.Require().NoError(movedErr)
		s.NotZero(moved.ObservedRevision, "the target's investigation sees the moved report")

		closed, closeErr := f.situations.CloseSituation(ctx, raisedTarget.ID, rez.CloseSituationParams{})
		s.Require().NoError(closeErr)
		described, describeErr := f.situations.DescribeSituation(ctx, closed.ID)
		s.Require().NoError(describeErr)
		for _, observation := range described.Observations {
			s.Require().NotNil(observation.Envelope.FinishedAt)
		}
		reportRef := rez.SituationObservationRef{HumanReportID: *reported.Edges.Observations[0].HumanReportID}
		envelopes, loadErr := f.situations.LoadObservationEnvelopes(ctx, []rez.SituationObservationRef{reportRef})
		s.Require().NoError(loadErr)
		s.True(closed.ClosedAt.Equal(*envelopes[reportRef].FinishedAt), "a report finishes when a person closes its situation")
	})
}

func (s *SituationServiceSuite) TestAReportHoldsCorrelationOnlyWithinTheActivityWindow() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "responder")
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.serviceRef("checkout")
	payments := f.serviceRef("payments")
	checkoutReport := f.report(ctx, "Checkout is slow", new(f.knownEntity(ctx, checkout)))
	paymentsReport := f.report(ctx, "Payments are failing", new(f.knownEntity(ctx, payments)))

	joining := f.alertEpisode(ctx, "checkout-errors", 25, checkout)
	f.processNotified(ctx)
	s.Equal(checkoutReport.ID, f.placed(ctx, joining)[0].ID, "an alert on the reported service joins the report")

	f.clock.Advance(situations.SharedEntityWindow + time.Hour)
	late := f.alertEpisode(ctx, "payment-errors", 7*60+30, payments)
	f.processNotified(ctx)
	s.NotEqual(paymentsReport.ID, f.placed(ctx, late)[0].ID, "a report past the activity window pulls in nothing")
}

func (s *SituationServiceSuite) TestStartingAnInvestigationDoesNotRaise() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	episode := f.alertEpisodeWithSeverity(ctx, "checkout-errors", schematypes.SignalSeverityWarning, 25)
	candidate := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})

	started, startErr := f.situations.StartSituationInvestigation(ctx, candidate.ID)
	s.Require().NoError(startErr)
	s.Require().NotNil(started.InvestigationID)
	s.Nil(started.RaisedAt)
	again, againErr := f.situations.StartSituationInvestigation(ctx, candidate.ID)
	s.Require().NoError(againErr)
	s.Equal(started.InvestigationID, again.InvestigationID, "starting again changes nothing")

	muted := f.create(ctx, map[string][]uuid.UUID{"Cart": {f.alertEpisode(ctx, "cart-errors", 25)}})
	_, muteErr := f.situations.SetSituationMute(ctx, muted.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	_, mutedErr := f.situations.StartSituationInvestigation(ctx, muted.ID)
	s.ErrorIs(mutedErr, errs.ErrConflict)
	s.NotEmpty(errs.PublicMessage(mutedErr), "a person is told why")

	_, closeErr := f.situations.CloseSituation(ctx, muted.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	_, closedErr := f.situations.StartSituationInvestigation(ctx, muted.ID)
	s.ErrorIs(closedErr, errs.ErrConflict)
}

func (s *SituationServiceSuite) TestInvestigationNotStartedReasonLastsUntilOneStarts() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 25)}})
	_, raiseErr := f.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	// Evaluation records the reason when an automatic raise reaches the limit.
	recordReason := tdb.Client(ctx).Situation.UpdateOneID(situation.ID).
		SetInvestigationNotStartedReason(sit.InvestigationNotStartedReasonAutomaticLimit)
	s.Require().NoError(recordReason.Exec(ctx))

	_, muteErr := f.situations.SetSituationMute(ctx, situation.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	unmuted, unmuteErr := f.situations.SetSituationMute(ctx, situation.ID, nil)
	s.Require().NoError(unmuteErr)
	s.Equal(sit.InvestigationNotStartedReasonAutomaticLimit, *unmuted.InvestigationNotStartedReason, "muting keeps the reason")

	started, startErr := f.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(startErr)
	s.NotNil(started.InvestigationID)
	s.Nil(started.InvestigationNotStartedReason, "starting an investigation clears the reason")
}

func (s *SituationServiceSuite) TestPersonsRaiseOverBudgetStartsNoInvestigation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	candidate := f.create(ctx, map[string][]uuid.UUID{"Payments": {f.alertEpisode(ctx, "payment-errors", 25)}})
	alreadyRaised := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 25)}})
	_, raiseErr := f.situations.RaiseSituation(ctx, alreadyRaised.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	f.s.recordTurnUsage(ctx, f.tdb, time.Now(), agentTokenBudget, 0, 0)

	raised, raiseErr := f.situations.RaiseSituation(ctx, candidate.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(raiseErr)
	s.NotNil(raised.RaisedAt, "a person's raise still applies")
	s.Nil(raised.InvestigationID)
	s.Equal(sit.InvestigationNotStartedReasonBudget, *raised.InvestigationNotStartedReason)

	_, startErr := f.situations.RaiseSituation(ctx, alreadyRaised.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.ErrorIs(startErr, errs.ErrAgentTokenBudgetUsed, "a raise that would only start the investigation is refused")
}

func (s *SituationServiceSuite) TestActionCaptureAndInvestigationShareTheSituationAnalysis() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 25)}})
	f.s.recordTurnUsage(ctx, f.tdb, time.Now(), agentTokenBudget, 0, 0)
	raised, raiseErr := f.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(raiseErr)
	s.Require().Nil(raised.InvestigationID, "the budget delays the investigation")

	// Action capture resolves the analysis through the same path, before the investigation starts.
	analysisID, analysisErr := f.situations.situationAnalysis(ctx, situation.ID)
	s.Require().NoError(analysisErr)
	again, againErr := f.situations.situationAnalysis(ctx, situation.ID)
	s.Require().NoError(againErr)
	s.Equal(analysisID, again, "a later capture uses the same analysis")

	clearUsage := tdb.Client(ctx).AgentTurn.Update().
		SetInputTokens(0)
	s.Require().NoError(clearUsage.Exec(ctx))
	started, startErr := f.situations.StartSituationInvestigation(ctx, situation.ID)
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
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)

	firing := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5)}})
	_, raiseErr := f.situations.RaiseSituation(ctx, firing.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	muted := f.create(ctx, map[string][]uuid.UUID{"Payments": {f.alertEpisode(ctx, "payment-errors", 5)}})
	_, muteErr := f.situations.SetSituationMute(ctx, muted.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	withIncident := f.create(ctx, map[string][]uuid.UUID{"Cart": {f.alertEpisode(ctx, "cart-errors", 5)}})
	incs.declare(ctx, withIncident.ID)

	cases := map[string]uuid.UUID{
		"a raised situation with a firing alert":  firing.ID,
		"a muted situation":                       muted.ID,
		"a situation with an unresolved incident": withIncident.ID,
	}
	for name, id := range cases {
		closed, closeErr := f.situations.CloseSituation(ctx, id, rez.CloseSituationParams{Note: "handled"})
		s.Require().NoError(closeErr, name)
		s.Equal(sit.CloseReasonClosed, *closed.CloseReason, name)
		s.Equal(identity.Session.UserID, *s.lastAction(closed).UserID, name)
	}

	s.Run("closing again keeps the original close", func() {
		before, getErr := f.situations.GetSituation(ctx, sit.ID(firing.ID))
		s.Require().NoError(getErr)
		f.clock.Advance(time.Minute)
		again, againErr := f.situations.CloseSituation(ctx, firing.ID, rez.CloseSituationParams{Note: "again"})
		s.Require().NoError(againErr)
		s.True(before.ClosedAt.Equal(*again.ClosedAt))
		s.Equal("handled", s.lastAction(again).Reason)
		s.Equal(len(before.Edges.Actions), len(again.Edges.Actions))
	})

	s.Run("closing a situation Rezible closed or a person merged is a conflict", func() {
		stabilizing := f.alertEpisode(ctx, "search-errors", 5)
		f.resolve(ctx, "search-errors", 5, 10)
		stabilized := f.create(ctx, map[string][]uuid.UUID{"Search": {stabilizing}})
		_, stabilizedRaiseErr := f.situations.RaiseSituation(ctx, stabilized.ID, rez.RaiseSituationParams{})
		s.Require().NoError(stabilizedRaiseErr)
		expired := f.create(ctx, map[string][]uuid.UUID{"Login": {f.alertEpisode(ctx, "login-errors", 5)}})
		dismissed := f.create(ctx, map[string][]uuid.UUID{"Email": {f.alertEpisode(ctx, "email-errors", 5)}})
		_, dismissedMuteErr := f.situations.SetSituationMute(ctx, dismissed.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
		s.Require().NoError(dismissedMuteErr)
		mergeSource := f.create(ctx, map[string][]uuid.UUID{"Queue": {f.alertEpisode(ctx, "queue-errors", 5)}})
		mergeTarget := f.create(ctx, map[string][]uuid.UUID{"Worker": {f.alertEpisode(ctx, "worker-errors", 5)}})
		merge := rez.MergeSituationsParams{SourceID: mergeSource.ID, TargetID: mergeTarget.ID}
		_, mergeErr := f.situations.MergeSituations(ctx, merge)
		s.Require().NoError(mergeErr)

		f.clock.Set(expired.CreatedAt.Add(situations.CandidateMaxAge))
		for _, id := range []uuid.UUID{stabilized.ID, expired.ID, dismissed.ID} {
			f.evaluate(ctx, id)
		}
		reasons := map[uuid.UUID]sit.CloseReason{
			stabilized.ID:  sit.CloseReasonStabilized,
			expired.ID:     sit.CloseReasonExpired,
			dismissed.ID:   sit.CloseReasonDismissed,
			mergeSource.ID: sit.CloseReasonMerged,
		}
		for id, reason := range reasons {
			before, getErr := f.situations.GetSituation(ctx, sit.ID(id))
			s.Require().NoError(getErr)
			s.Require().Equal(reason, *before.CloseReason)
			_, conflictErr := f.situations.CloseSituation(ctx, id, rez.CloseSituationParams{})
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

// incidentsFixture is the incident services over a situation fixture's situations, with incident management on.
type incidentsFixture struct {
	situations *situationServiceFixture
	details    *IncidentDetailsService
	management *IncidentManagementService
	// declarerID is the tenant's first user, who declares and resolves the incidents.
	declarerID uuid.UUID
}

// newIncidentsFixture returns the incident services over the fixture's situations, with incident management on.
func (f *situationServiceFixture) newIncidentsFixture(ctx context.Context) *incidentsFixture {
	tdb := f.tdb
	msgs := mocks.NewMockMessageQueue(f.s.T())
	msgs.EXPECT().
		Publish(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, msg any) error {
			if update, isUpdate := msg.(rez.EventOnSituationUpdated); isUpdate {
				f.situationUpdates = append(f.situationUpdates, update)
			}
			return nil
		}).
		Maybe()
	retrospectives, retrospectivesErr := NewRetrospectiveService(tdb, nil)
	f.s.Require().NoError(retrospectivesErr)
	details, detailsErr := NewIncidentDetailsService(tdb, msgs, f.situations, retrospectives)
	f.s.Require().NoError(detailsErr)
	orgs, orgsErr := NewOrganizationService(tdb, nil)
	f.s.Require().NoError(orgsErr)
	management, managementErr := NewIncidentManagementService(tdb, msgs, orgs, f.situations, retrospectives, details, f.analyses)
	f.s.Require().NoError(managementErr)

	client := tdb.Client(ctx)
	organizationID, organizationErr := client.Organization.Query().OnlyID(ctx)
	f.s.Require().NoError(organizationErr)
	_, enableErr := orgs.SetPreferences(ctx, organizationID, func(m *ent.OrganizationPreferencesMutation) {
		m.SetEnableIncidentManagement(true)
	})
	f.s.Require().NoError(enableErr)
	_, declarerID := f.declarer(ctx)
	return &incidentsFixture{situations: f, details: details, management: management, declarerID: declarerID}
}

// declare declares an incident linking the given situations.
func (i *incidentsFixture) declare(ctx context.Context, situationIDs ...uuid.UUID) *ent.Incident {
	params := rez.DeclareIncidentParams{
		Title:        "Checkout outage",
		SituationIDs: situationIDs,
		DeclaredByID: i.declarerID,
	}
	// Linking existing situations runs without a user, as a link from a system flow does; reporting the
	// incident's own situation needs the declarer.
	declareCtx := ctx
	if len(situationIDs) == 0 {
		declareCtx, _ = i.situations.declarer(ctx)
	}
	declared, declareErr := i.management.Declare(declareCtx, params)
	i.situations.s.Require().NoError(declareErr)
	return declared
}

// resolve resolves the incident as its declarer.
func (i *incidentsFixture) resolve(ctx context.Context, incidentID uuid.UUID) {
	declarerCtx, _ := i.situations.declarer(ctx)
	resolution := rez.AddIncidentMilestoneParams{IncidentID: incidentID, Kind: im.KindResolution, Source: "web"}
	_, resolveErr := i.management.AddMilestone(declarerCtx, resolution)
	i.situations.s.Require().NoError(resolveErr)
}

// declarer acts as the tenant's first user, who declares the helpers' incidents.
func (f *situationServiceFixture) declarer(ctx context.Context) (context.Context, uuid.UUID) {
	declarerID, declarerErr := f.tdb.Client(ctx).User.Query().FirstID(ctx)
	f.s.Require().NoError(declarerErr)
	tenantID, _ := execution.GetContext(ctx).TenantID()
	session := &ent.UserAuthSession{UserID: declarerID, TenantID: tenantID, Role: userauthsession.RoleMember}
	return execution.NewUserContext(ctx, session), declarerID
}

func (s *SituationServiceSuite) TestIncidentLinks() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents := incs.details

	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	candidate := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	linked := incs.declare(ctx, candidate.ID)
	raised, getErr := f.situations.GetSituation(ctx, sit.ID(candidate.ID))
	s.Require().NoError(getErr)
	s.NotNil(raised.RaisedAt)
	s.NotNil(raised.InvestigationID, "linking an incident starts the investigation")
	s.Equal(linked.ID, raised.Edges.Incidents[0].ID)

	listed, listErr := f.situations.ListSituations(ctx, rez.ListSituationsParams{})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Require().Len(listed.Data[0].Situation.Edges.Incidents, 1)
	s.Equal(linked.ID, listed.Data[0].Situation.Edges.Incidents[0].ID)

	onlyErr := incidents.UnlinkSituation(ctx, linked.ID, candidate.ID)
	s.Equal(errs.CodeConflict, errs.CodeOf(onlyErr), "a declared incident keeps a situation")
	other := f.create(ctx, map[string][]uuid.UUID{"Payments": {f.alertEpisode(ctx, "payment-errors", 5)}})
	s.Require().NoError(incidents.LinkSituation(ctx, linked.ID, other.ID))
	s.Require().NoError(incidents.UnlinkSituation(ctx, linked.ID, candidate.ID))
	unlinked, unlinkedErr := f.situations.GetSituation(ctx, sit.ID(candidate.ID))
	s.Require().NoError(unlinkedErr)
	s.Empty(unlinked.Edges.Incidents)
	s.NotNil(unlinked.RaisedAt, "unlinking changes no stage")
}

func (s *SituationServiceSuite) TestLinkingAClosedSituationRecordsTheLinkOnly() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents := incs.details

	episode := f.alertEpisode(ctx, "payment-errors", 5)
	closed := f.create(ctx, map[string][]uuid.UUID{"Payments": {episode}})
	before, closeErr := f.situations.CloseSituation(ctx, closed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)
	linked := incs.declare(ctx)

	s.Require().NoError(incidents.LinkSituation(ctx, linked.ID, closed.ID))
	after, getErr := f.situations.GetSituation(ctx, sit.ID(closed.ID))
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
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents := incs.details

	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	archived := incs.declare(ctx, situation.ID)
	kept := incs.declare(ctx)

	f.evaluations = nil
	s.Require().NoError(incidents.ArchiveIncident(ctx, archived.ID))
	s.Contains(f.evaluations, jobs.EvaluateSituation{SituationID: situation.ID}, "its situations re-evaluate")
	unlinked, getErr := f.situations.GetSituation(ctx, sit.ID(situation.ID))
	s.Require().NoError(getErr)
	s.Empty(unlinked.Edges.Incidents)
	listed, listErr := incidents.ListIncidents(ctx, rez.ListIncidentsParams{})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Equal(kept.ID, listed.Data[0].ID)
}

func (s *SituationServiceSuite) TestIncidentChangesRefreshSituationNotices() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents, management := incs.details, incs.management
	raised := func(name string) *ent.Situation {
		situation := f.create(ctx, map[string][]uuid.UUID{name: {f.alertEpisode(ctx, name, 5)}})
		_, raiseErr := f.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
		s.Require().NoError(raiseErr)
		return situation
	}

	s.Run("linking a raised situation", func() {
		situation := raised("checkout-errors")
		incident := incs.declare(ctx)
		f.situationUpdates = nil

		s.Require().NoError(incidents.LinkSituation(ctx, incident.ID, situation.ID))

		s.Contains(f.situationUpdates, rez.EventOnSituationUpdated{SituationID: situation.ID})
	})

	s.Run("resolving an incident linked to a closed situation", func() {
		situation := raised("payment-errors")
		_, closeErr := f.situations.CloseSituation(ctx, situation.ID, rez.CloseSituationParams{})
		s.Require().NoError(closeErr)
		incident := incs.declare(ctx, situation.ID)
		f.situationUpdates = nil

		resolution := rez.AddIncidentMilestoneParams{IncidentID: incident.ID, Kind: im.KindResolution, Source: "web"}
		_, resolveErr := management.AddMilestone(ctx, resolution)
		s.Require().NoError(resolveErr)

		s.Contains(f.situationUpdates, rez.EventOnSituationUpdated{SituationID: situation.ID})
	})
}

func (s *SituationServiceSuite) TestEvidenceChangesRefreshSituationNotices() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	_, raiseErr := f.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	f.situationUpdates = nil

	joined := f.alertEpisode(ctx, "checkout-latency", 6)
	f.storeEntities(ctx, joined)
	attach := AttachSituationObservationsParams{SituationID: situation.ID, Observations: s.episodeRefs(joined)}
	s.Require().NoError(f.situations.AttachSituationObservations(ctx, attach))
	s.Require().NoError(f.situations.EvaluateSituation(ctx, situation.ID))

	s.Contains(f.situationUpdates, rez.EventOnSituationUpdated{SituationID: situation.ID}, "a signal joining a raised situation refreshes its notice")
}

func (s *SituationServiceSuite) TestInvestigationChangesRefreshSituationNotices() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	_, raiseErr := f.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	refreshed := rez.EventOnSituationUpdated{SituationID: situation.ID}

	f.situationUpdates = nil
	started, startErr := f.situations.RaiseSituation(ctx, situation.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(startErr)
	s.Require().NotNil(started.InvestigationID)
	s.Contains(f.situationUpdates, refreshed, "an investigation started on a raised situation refreshes its notice")
	investigation, getErr := tdb.Client(ctx).Investigation.Get(ctx, *started.InvestigationID)
	s.Require().NoError(getErr)
	firstTurn, turnErr := tdb.Client(ctx).AgentTurn.Query().
		Where(agentturn.AgentSessionID(investigation.AgentSessionID)).
		Only(ctx)
	s.Require().NoError(turnErr)

	for _, status := range []agentturn.Status{agentturn.StatusFailed, agentturn.StatusAborted, agentturn.StatusQueued} {
		f.situationUpdates = nil
		event := &rezai.AgentTurnUpdated{AgentSessionId: investigation.AgentSessionID, AgentTurnId: firstTurn.ID, Status: status}
		s.Require().NoError(f.investigations.onAgentTurnUpdated(ctx, event))
		s.Contains(f.situationUpdates, refreshed, "a turn update to %s refreshes the notice", status)
	}

	// deliverTurnUpdates delivers the published turn updates to the investigation, as the message queue would.
	deliverTurnUpdates := func() {
		for _, update := range f.turnUpdates {
			s.Require().NoError(f.investigations.onAgentTurnUpdated(ctx, &update))
		}
		f.turnUpdates = nil
	}

	s.Run("a requested turn refreshes the notice", func() {
		s.Require().NoError(firstTurn.Update().SetStatus(agentturn.StatusCompleted).Exec(ctx))
		revision := rez.RecordInvestigationEvidenceRevisionParams{
			InvestigationID: investigation.ID,
			Explanation:     "A new alert joined.",
			CallerKey:       "refresh-test",
		}
		_, recordErr := f.investigations.RecordInvestigationEvidenceRevision(ctx, revision)
		s.Require().NoError(recordErr)
		f.situationUpdates = nil
		f.turnUpdates = nil
		s.Require().NoError(f.investigations.UpdateInvestigation(ctx, investigation.ID))
		deliverTurnUpdates()
		s.Contains(f.situationUpdates, refreshed)
	})

	s.Run("a person's retry refreshes the notice", func() {
		queryLatest := tdb.Client(ctx).AgentTurn.Query().
			Where(agentturn.AgentSessionID(investigation.AgentSessionID), agentturn.StatusEQ(agentturn.StatusQueued))
		requested, latestErr := queryLatest.Only(ctx)
		s.Require().NoError(latestErr)
		s.Require().NoError(requested.Update().SetStatus(agentturn.StatusFailed).Exec(ctx))
		f.situationUpdates = nil
		f.turnUpdates = nil
		_, retryErr := f.agents.RetryAgentTurn(ctx, requested.ID)
		s.Require().NoError(retryErr)
		deliverTurnUpdates()
		s.Contains(f.situationUpdates, refreshed)
	})
}

// observationSourceID is the ID of the observation source of the episode's definition.
func (f *situationServiceFixture) observationSourceID(ctx context.Context, episodeID uuid.UUID) uuid.UUID {
	queryEpisode := f.tdb.Client(ctx).AlertEpisode.Query().
		Where(ale.ID(episodeID)).
		WithAlertDefinition(func(q *ent.AlertDefinitionQuery) {
			q.WithObservationSource()
		})
	episode, episodeErr := queryEpisode.Only(ctx)
	f.s.Require().NoError(episodeErr)
	return episode.Edges.AlertDefinition.Edges.ObservationSource.ID
}

func (s *SituationServiceSuite) TestSetObservationSourceAttention() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "alert owner")
	f := s.newSituationServiceFixture(ctx, tdb)
	episodeID := f.alertEpisode(ctx, "checkout-errors", 0)
	sourceID := f.observationSourceID(ctx, episodeID)
	notified := len(f.notified)

	unchanged, defaultErr := f.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelDefault)
	s.Require().NoError(defaultErr)
	s.Nil(unchanged.AttentionSetAt, "setting the current level changes nothing")
	s.Nil(unchanged.AttentionSetByUserID)
	s.Len(f.notified, notified, "setting the current level does not notify")

	watched, watchErr := f.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(watchErr)
	s.Equal(obsrc.AttentionLevelWatchOnly, watched.AttentionLevel)
	s.Require().NotNil(watched.AttentionSetAt)
	s.NotNil(watched.AttentionSetByUserID)
	s.Equal(append(f.notified[:notified:notified], episodeID), f.notified, "a change notifies the source's unclosed episode")

	f.clock.Advance(time.Hour)
	again, againErr := f.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelWatchOnly)
	s.Require().NoError(againErr)
	s.Require().NotNil(again.AttentionSetAt)
	s.True(watched.AttentionSetAt.Equal(*again.AttentionSetAt), "setting the current level keeps when it was set")
	s.Len(f.notified, notified+1)

	closeEpisode := tdb.Client(ctx).AlertEpisode.UpdateOneID(episodeID).SetClosedAt(f.clock.Now())
	s.Require().NoError(closeEpisode.Exec(ctx))
	_, joinErr := f.situations.SetObservationSourceAttention(ctx, sourceID, obsrc.AttentionLevelJoinOnly)
	s.Require().NoError(joinErr)
	s.Len(f.notified, notified+1, "a closed episode is not notified of attention changes")
}

func (s *SituationServiceSuite) TestDescribeSituation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkoutErrors := f.alertEpisode(ctx, "checkout-errors", 5)
	latency := f.alertEpisode(ctx, "checkout-latency", 6)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {checkoutErrors, latency}})

	detail, describeErr := f.situations.DescribeSituation(ctx, situation.ID)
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
	f := s.newSituationServiceFixture(ctx, tdb)
	ids := make(map[string]uuid.UUID)
	for _, name := range []string{"candidate", "raised", "muted", "closed"} {
		episode := f.alertEpisode(ctx, name, 5)
		ids[name] = f.create(ctx, map[string][]uuid.UUID{name: {episode}}).ID
	}
	_, raiseErr := f.situations.RaiseSituation(ctx, ids["raised"], rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	_, muteErr := f.situations.SetSituationMute(ctx, ids["muted"], &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	_, closeErr := f.situations.CloseSituation(ctx, ids["closed"], rez.CloseSituationParams{})
	s.Require().NoError(closeErr)

	list := func(params rez.ListSituationsParams) []uuid.UUID {
		listed, listErr := f.situations.ListSituations(ctx, params)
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
	f := s.newSituationServiceFixture(ctx, tdb)
	firstEpisode := f.alertEpisode(ctx, "checkout-errors", 5)
	secondEpisode := f.alertEpisode(ctx, "payment-errors", 5)
	first := f.create(ctx, map[string][]uuid.UUID{"Checkout": {firstEpisode}})
	second := f.create(ctx, map[string][]uuid.UUID{"Payments": {secondEpisode}})
	s.Equal("SIT-1", first.Reference())
	s.Equal("SIT-2", second.Reference())

	listed, listErr := f.situations.ListSituations(ctx, rez.ListSituationsParams{Search: "SIT-2"})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Equal(second.ID, listed.Data[0].Situation.ID)
}

func (s *SituationServiceSuite) TestListSituationsCountsObservations() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.create(ctx, map[string][]uuid.UUID{
		"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5), f.alertEpisode(ctx, "checkout-latency", 5)},
	})
	payments := f.create(ctx, map[string][]uuid.UUID{
		"Payments": {f.alertEpisode(ctx, "payment-errors", 5)},
	})

	listed, listErr := f.situations.ListSituations(ctx, rez.ListSituationsParams{})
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
	f := s.newSituationServiceFixture(ctx, tdb)
	first := f.alertEpisode(ctx, "checkout-errors", 5)
	second := f.alertEpisode(ctx, "checkout-latency", 6)
	other := f.alertEpisode(ctx, "payment-errors", 5)
	f.create(ctx, map[string][]uuid.UUID{"Payments": {other}})
	params := rez.CreateSituationParams{
		Title:        "Checkout degradation",
		Observations: s.episodeRefs(first, second),
		Raise:        &rez.RaiseSituationParams{StartInvestigation: true},
	}
	created, createErr := f.situations.CreateSituation(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(created.InvestigationID)

	investigated, getErr := f.situations.GetInvestigationSituation(ctx, *created.InvestigationID)
	s.Require().NoError(getErr)
	s.Equal(created.ID, investigated.ID)
	var members []rez.SituationObservationRef
	for _, member := range investigated.Edges.Observations {
		members = append(members, member.Ref())
	}
	s.ElementsMatch(s.episodeRefs(first, second), members, "the investigation reads every observation")
}

func (s *SituationServiceSuite) TestInvestigationAnalysisDeduplicatesSubjects() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	episode := f.alertEpisode(ctx, "checkout-errors", 5, f.entityRef(kne.CategoryContainer, "checkout"))
	params := rez.CreateSituationParams{
		Title:        "Checkout degradation",
		Observations: s.episodeRefs(episode),
		Raise:        &rez.RaiseSituationParams{StartInvestigation: true},
	}
	created, createErr := f.situations.CreateSituation(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(created.InvestigationID)
	queryInvestigation := tdb.Client(ctx).Investigation.Query()
	investigation, investigationErr := queryInvestigation.Only(ctx)
	s.Require().NoError(investigationErr)
	eventIDs, eventsErr := f.situations.ListSituationEventIDs(ctx, created.ID)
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
	s.Require().NoError(f.situations.prepareOrRefreshSituationAnalysis(ctx, investigation.SystemAnalysisID, eventIDs))
	s.Equal(subjects, countSubjects(), "refreshing adds no duplicate subjects")
}

func (s *SituationServiceSuite) TestSystemHazardRetirementAndRiskAssessmentRevisions() {
	ctx, tdb := s.SetupTestDatabase()

	knowledge, knowledgeServiceErr := NewKnowledgeGraphIngestionService(tdb, s.discardedObservationNotices(), s.mergingChangePoints(tdb))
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
