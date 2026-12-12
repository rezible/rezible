package db

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	osc "github.com/rezible/rezible/ent/observationscope"
	osce "github.com/rezible/rezible/ent/observationscopeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	"github.com/rezible/rezible/pkg/projections"
)

// processNotified processes the captured observation notifications, as the process-situation-observation job
// does.
func (f *situationServiceFixture) processNotified(ctx context.Context) {
	notified := f.notified
	f.notified = nil
	for _, episodeID := range notified {
		f.s.Require().NoError(f.situations.ProcessObservation(ctx, rez.SituationObservationRef{AlertEpisodeID: episodeID}))
	}
}

// resolve records the resolution, `end` minutes after situationTestStart, of the definition's alert that
// started `start` minutes after it.
func (f *situationServiceFixture) resolve(ctx context.Context, definition string, start, end int) {
	endedAt := situationTestStart.Add(time.Duration(end) * time.Minute)
	params := rez.RecordAlertInstanceParams{
		Event: f.testEvent(ctx, definition, endedAt),
		Definition: rez.AlertDefinitionValues{
			KnowledgeEntityID: f.entityID(ctx, f.entityRef(kne.CategorySignal, definition)),
			Title:             definition,
		},
		Instance: rez.AlertInstanceValues{
			InstanceID:    definition,
			EnvironmentID: f.s.ProductionEnvironmentID(ctx, f.tdb),
			Severity:      schematypes.SignalSeverityCritical,
			StartedAt:     situationTestStart.Add(time.Duration(start) * time.Minute),
			EndedAt:       &endedAt,
		},
	}
	_, recordErr := f.alerts.RecordAlertInstance(ctx, params)
	f.s.Require().NoError(recordErr)
}

// placed returns the situation observing each episode, loaded as GetSituation does; nil when not placed.
func (f *situationServiceFixture) placed(ctx context.Context, episodeIDs ...uuid.UUID) []*ent.Situation {
	placed := make([]*ent.Situation, len(episodeIDs))
	for i, episodeID := range episodeIDs {
		querySituation := f.tdb.Client(ctx).Situation.Query().
			Where(sit.HasObservationsWith(sitobs.AlertEpisodeID(episodeID)))
		situationID, queryErr := querySituation.OnlyID(ctx)
		if ent.IsNotFound(queryErr) {
			continue
		}
		f.s.Require().NoError(queryErr)
		situation, getErr := f.situations.GetSituation(ctx, sit.ID(situationID))
		f.s.Require().NoError(getErr)
		placed[i] = situation
	}
	return placed
}

func (s *SituationServiceSuite) TestCorrelationBySharedEntity() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")

	first := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	second := f.alertEpisode(ctx, "checkout-latency", 6, checkout)
	f.processNotified(ctx)

	placed := f.placed(ctx, first, second)
	s.Require().NotNil(placed[0])
	s.Require().NotNil(placed[1])
	s.Equal(placed[0].ID, placed[1].ID, "one candidate holds both")
	s.Nil(placed[0].RaisedAt)
	s.Equal("checkout-errors", placed[0].Title)
	s.True(situationTestStart.Add(5 * time.Minute).Equal(placed[0].OpenedAt))
	s.Len(s.members(placed[0]), 2)

	// A second run for an observation that passed the first membership check finds it placed under the lock.
	observations, loadErr := f.situations.LoadObservations(ctx, s.episodeRefs(second), rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	s.Require().NoError(f.situations.correlateObservation(ctx, observations[rez.SituationObservationRef{AlertEpisodeID: second}]))
	s.Require().NoError(f.situations.ProcessObservation(ctx, rez.SituationObservationRef{AlertEpisodeID: second}))
	memberships, countErr := tdb.Client(ctx).SituationObservation.Query().Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(2, memberships)
}

func (s *SituationServiceSuite) TestCorrelationStaysWithinAnEnvironment() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")

	production := s.ProductionEnvironmentID(ctx, tdb)
	f.segmentID = new(s.CreateEnvironmentSegment(ctx, tdb, production, nil, "EU"))
	europe := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	f.processNotified(ctx)
	f.segmentID = new(s.CreateEnvironmentSegment(ctx, tdb, production, nil, "US"))
	america := f.alertEpisode(ctx, "checkout-latency", 6, checkout)
	f.processNotified(ctx)
	f.environmentID = f.stagingEnvironment(ctx)
	f.segmentID = nil
	staging := f.alertEpisode(ctx, "checkout-saturation", 7, checkout)
	f.processNotified(ctx)

	placed := f.placed(ctx, europe, america, staging)
	s.Require().NotNil(placed[0])
	s.Require().NotNil(placed[1])
	s.Require().NotNil(placed[2])
	s.Equal(placed[0].ID, placed[1].ID, "segments of one environment share a situation")
	s.NotEqual(placed[0].ID, placed[2].ID, "an observation joins only a situation of its environment")
	s.Equal(f.environmentID, placed[2].EnvironmentID)
}

func (s *SituationServiceSuite) TestCorrelationAcrossInstallationsThroughSharedService() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkoutLinking := projections.LinkingAttributes{
		projections.LinkingAttributeServiceName: "checkout-api",
	}
	checkoutFromA := f.entityRef(kne.CategoryContainer, "installation-a:checkout-api")
	checkoutFromA.LinkingAttributes = checkoutLinking
	checkoutFromB := f.entityRef(kne.CategoryContainer, "installation-b:checkout-api")
	checkoutFromB.LinkingAttributes = checkoutLinking

	first := f.alertEpisode(ctx, "checkout-errors", 5, checkoutFromA)
	second := f.alertEpisode(ctx, "checkout-latency", 6, checkoutFromB)
	f.processNotified(ctx)

	placed := f.placed(ctx, first, second)
	s.Require().NotNil(placed[0])
	s.Require().NotNil(placed[1])
	s.Equal(placed[0].ID, placed[1].ID)
}

func (s *SituationServiceSuite) TestCorrelationByDependency() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	search := f.entityRef(kne.CategoryContainer, "search")
	f.ingestRelationship(ctx, checkout, knr.PredicateCalls, search)

	checkoutErrors := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	f.processNotified(ctx)
	searchLatency := f.alertEpisode(ctx, "search-latency", 6, search)
	f.processNotified(ctx)

	placed := f.placed(ctx, checkoutErrors, searchLatency)
	s.Require().NotNil(placed[1])
	s.Equal(placed[0].ID, placed[1].ID)
}

func (s *SituationServiceSuite) TestCorrelationEligibility() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)

	quick := f.alertEpisode(ctx, "checkout-errors", 28)
	f.resolve(ctx, "checkout-errors", 28, 29)
	old := f.alertEpisode(ctx, "payment-errors", -120)
	f.resolve(ctx, "payment-errors", -120, -100)
	f.processNotified(ctx)

	placed := f.placed(ctx, quick, old)
	s.NotNil(placed[0], "an observation resolved before processing is placed while in its grace")
	s.Nil(placed[1], "an observation that finished long ago is not placed")
}

func (s *SituationServiceSuite) TestAClosedSituationIsNotJoined() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")

	earlier := f.alertEpisode(ctx, "checkout-errors", 0, checkout)
	f.resolve(ctx, "checkout-errors", 0, 1)
	f.processNotified(ctx)
	closed := f.placed(ctx, earlier)[0]
	s.Require().NotNil(closed)
	_, closeErr := f.situations.CloseSituation(ctx, closed.ID, rez.CloseSituationParams{})
	s.Require().NoError(closeErr)

	later := f.alertEpisode(ctx, "checkout-errors", 20, checkout)
	f.processNotified(ctx)
	recurrence := f.placed(ctx, later)[0]
	s.Require().NotNil(recurrence)
	s.NotEqual(closed.ID, recurrence.ID, "a closed situation is not joined")
}

func (s *SituationServiceSuite) TestNonSeedingObservationsJoinButDoNotStart() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")

	info := f.alertEpisodeWithSeverity(ctx, "checkout-info", schematypes.SignalSeverityInfo, 5, checkout)
	f.processNotified(ctx)
	s.Nil(f.placed(ctx, info)[0], "an info observation does not start a candidate")

	critical := f.alertEpisode(ctx, "checkout-errors", 6, checkout)
	f.alertEpisodeWithSeverity(ctx, "checkout-info", schematypes.SignalSeverityInfo, 5, checkout)
	f.processNotified(ctx)
	placed := f.placed(ctx, critical, info)
	s.Require().NotNil(placed[1], "an info observation joins")
	s.Equal(placed[0].ID, placed[1].ID)
}

func (s *SituationServiceSuite) TestProcessingAPlacedObservationRefreshesItsSituation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	payments := f.entityRef(kne.CategoryContainer, "payments")

	episode := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	f.processNotified(ctx)
	f.alertEpisode(ctx, "checkout-errors", 5, payments)
	f.processNotified(ctx)

	situation := f.placed(ctx, episode)[0]
	s.Require().NotNil(situation)
	s.Equal(map[uuid.UUID]bool{f.entityID(ctx, checkout): true, f.entityID(ctx, payments): true}, f.entities(ctx, situation))
	situations, countErr := tdb.Client(ctx).Situation.Query().Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(1, situations)
}

// storedScopeRows returns the entity rows of the episode's stored scope, by row ID.
func (f *situationServiceFixture) storedScopeRows(ctx context.Context, episodeID uuid.UUID) map[uuid.UUID]uuid.UUID {
	queryRows := f.tdb.Client(ctx).ObservationScopeEntity.Query().
		Where(osce.HasScopeWith(osc.AlertEpisodeID(episodeID)))
	rows, queryErr := queryRows.All(ctx)
	f.s.Require().NoError(queryErr)
	byID := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, row := range rows {
		byID[row.ID] = row.KnowledgeEntityID
	}
	return byID
}

func (s *SituationServiceSuite) TestProcessingAnObservationStoresOnlyItsOwnEntities() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	payments := f.entityRef(kne.CategoryContainer, "payments")

	changed := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	other := f.alertEpisode(ctx, "checkout-latency", 6, checkout)
	f.processNotified(ctx)
	placed := f.placed(ctx, changed, other)
	s.Require().NotNil(placed[0])
	s.Require().Equal(placed[0].ID, placed[1].ID)
	otherRows := f.storedScopeRows(ctx, other)
	s.Require().NotEmpty(otherRows)

	f.alertEpisode(ctx, "checkout-errors", 5, payments)
	f.processNotified(ctx)

	s.Contains(slices.Collect(maps.Values(f.storedScopeRows(ctx, changed))), f.entityID(ctx, payments))
	s.Equal(otherRows, f.storedScopeRows(ctx, other), "the other observation's entities are not rewritten")
}

func (s *SituationServiceSuite) TestAnOlderRevisionDoesNotReplaceStoredEntities() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")

	for _, newerResolvesNone := range []bool{false, true} {
		episodeID := f.alertEpisode(ctx, fmt.Sprintf("checkout-errors-%t", newerResolvesNone), 5, checkout)
		ref := rez.SituationObservationRef{AlertEpisodeID: episodeID}
		observations, loadErr := f.situations.LoadObservations(ctx, s.episodeRefs(episodeID), rez.LoadSituationObservationsOptions{})
		s.Require().NoError(loadErr)
		newer, older := observations[ref], rez.SituationObservation{Ref: ref}
		if newerResolvesNone {
			newer, older = older, newer
		}
		newer.Revision, older.Revision = 3, 2

		s.Require().NoError(f.situations.storeObservationScope(ctx, newer))
		stored := f.storedScopeRows(ctx, episodeID)
		s.Require().Equal(newerResolvesNone, len(stored) == 0)
		s.Require().NoError(f.situations.storeObservationScope(ctx, older))

		s.Equal(stored, f.storedScopeRows(ctx, episodeID))
		set, setErr := tdb.Client(ctx).ObservationScope.Query().
			Where(osc.AlertEpisodeID(episodeID)).
			Only(ctx)
		s.Require().NoError(setErr)
		s.Equal(3, set.Revision)
	}
}

func (s *SituationServiceSuite) TestAnEmptyStoredScopeIsComputedAgain() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	episodeID := f.alertEpisode(ctx, "checkout-errors", 5, checkout)
	ref := rez.SituationObservationRef{AlertEpisodeID: episodeID}
	observations, loadErr := f.situations.LoadObservations(ctx, s.episodeRefs(episodeID), rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	observation := observations[ref]

	unresolved := rez.SituationObservation{Ref: ref, Revision: observation.Revision}
	s.Require().NoError(f.situations.storeObservationScope(ctx, unresolved))
	s.Require().Empty(f.storedScopeRows(ctx, episodeID))
	s.Require().NoError(f.situations.storeObservationScope(ctx, observation))

	s.Contains(slices.Collect(maps.Values(f.storedScopeRows(ctx, episodeID))), f.entityID(ctx, checkout))
}

func (s *SituationServiceSuite) TestAStructureChangeRefreshesStoredScopes() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	payments := f.entityRef(kne.CategoryContainer, "payments")
	handler := f.entityRef(kne.CategoryComponent, "handler")

	episode := f.alertEpisode(ctx, "handler-errors", 5, handler, payments)
	f.processNotified(ctx)
	situation := f.placed(ctx, episode)[0]
	s.Require().NotNil(situation)
	s.Require().Equal(map[uuid.UUID]bool{f.entityID(ctx, payments): true}, f.entities(ctx, situation))
	f.evaluations, f.scopeRefreshes = nil, 0

	// The handler gains a parent without the episode's revision rising.
	f.ingestRelationship(ctx, checkout, knr.PredicateContains, handler)
	s.Require().Positive(f.scopeRefreshes, "a parent change schedules a scope refresh")
	s.Require().NoError(f.situations.RefreshObservationScopes(ctx))

	situation = f.placed(ctx, episode)[0]
	s.Equal(map[uuid.UUID]bool{f.entityID(ctx, payments): true, f.entityID(ctx, checkout): true}, f.entities(ctx, situation))
	s.Require().Len(f.evaluations, 1, "the situation whose entities changed is evaluated")
	s.Equal(situation.ID, f.evaluations[0].SituationID)

	stored := f.storedScopeRows(ctx, episode)
	s.Require().NoError(f.situations.RefreshObservationScopes(ctx))
	s.Equal(stored, f.storedScopeRows(ctx, episode), "an unchanged scope is not rewritten")
	s.Len(f.evaluations, 1)
}
