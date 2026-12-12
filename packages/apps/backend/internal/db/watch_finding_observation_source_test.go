package db

import (
	"context"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitact "github.com/rezible/rezible/ent/situationaction"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

// watchFindingObservationSourceFixture is a watch's finding, with the watch fixture that opened it and the
// situation fixture of its tenant.
type watchFindingObservationSourceFixture struct {
	watches    *watchServiceFixture
	situations *situationServiceFixture
	watch      *ent.Watch
	finding    *ent.WatchFinding
}

// newWatchFindingObservationSourceFixture opens a finding of a regression after a deployment of checkout to a
// notices-enabled watch, with the situations of its database at the time it opened.
func (s *dbTestSuite) newWatchFindingObservationSourceFixture(ctx context.Context, tdb rez.Database) *watchFindingObservationSourceFixture {
	watchFixture := s.newWatchServiceFixture(ctx, tdb)
	watchFixture.deploy(ctx, "setup", "checkout", nil)
	watchFixture.enableNotices(ctx, watchFixture.define(ctx, watchFixture.serviceID(ctx, "checkout")))
	watchFixture.regressionRates(nil)
	watch := watchFixture.onlyWatch(ctx, watchFixture.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
	watch = watchFixture.readAt(ctx, watch, s.changesAt(22))
	finding := watchFixture.finding(ctx, watch)
	s.Require().NotNil(finding)
	situationFixture := s.newSituationServiceFixture(ctx, watchFixture.tdb)
	situationFixture.clock.Set(s.changesAt(22))
	return &watchFindingObservationSourceFixture{watches: watchFixture, situations: situationFixture, watch: watch, finding: finding}
}

// situation is the situation the finding is an observation of.
func (w *watchFindingObservationSourceFixture) situation(ctx context.Context) *ent.Situation {
	watchFixture, situationFixture := w.watches, w.situations
	querySituation := watchFixture.tdb.Client(ctx).Situation.Query().
		Where(sit.HasObservationsWith(sitobs.WatchFindingID(w.finding.ID)))
	situationID, queryErr := querySituation.OnlyID(ctx)
	watchFixture.s.Require().NoError(queryErr)
	situation, getErr := situationFixture.situations.GetSituation(ctx, sit.ID(situationID))
	watchFixture.s.Require().NoError(getErr)
	return situation
}

func (s *WatchServiceSuite) TestWatchFindingRaisesASituationWithoutAlerts() {
	ctx, tdb := s.SetupTestDatabase()
	w := s.newWatchFindingObservationSourceFixture(ctx, tdb)
	watchFixture, situationFixture, watch, finding := w.watches, w.situations, w.watch, w.finding

	s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	candidate := w.situation(ctx)
	s.Nil(candidate.RaisedAt)
	situationFixture.clock.Advance(situations.CollectionWindow)
	raised, _ := situationFixture.evaluate(ctx, candidate.ID)

	s.Require().NotNil(raised.RaisedAt)
	s.Contains(raised.Edges.Judgments[0].CitedReasons, schematypes.SituationRaiseReasonWatchFinding)

	// The investigation of the situation may cite the reads its finding's buckets were filled from.
	reads := mapset.NewSet[uuid.UUID]()
	for _, bucket := range watchFixture.buckets(ctx, watch, wcr.PhaseEvaluation) {
		if bucket.ProviderReadID != nil {
			reads.Add(*bucket.ProviderReadID)
		}
	}
	readIDs := reads.ToSlice()
	s.Require().NotEmpty(readIDs)
	citations := newCitationValidator(watchFixture.tdb)
	owned, ownedErr := citations.watchCheckResultReads(ctx, readIDs, []uuid.UUID{raised.ID})
	s.Require().NoError(ownedErr)
	s.ElementsMatch(readIDs, owned.ToSlice())
	unrelated, unrelatedErr := citations.watchCheckResultReads(ctx, readIDs, []uuid.UUID{uuid.New()})
	s.Require().NoError(unrelatedErr)
	s.Empty(unrelated.ToSlice(), "another situation cannot cite them")
}

func (s *SituationServiceSuite) TestWatchFindingJoinsARaisedSituationOfItsService() {
	ctx, tdb := s.SetupTestDatabase()
	w := s.newWatchFindingObservationSourceFixture(ctx, tdb)
	watchFixture, situationFixture, finding := w.watches, w.situations, w.finding
	queryAlias := watchFixture.tdb.Client(ctx).KnowledgeSubjectAlias.Query().
		Where(ksa.EntityID(watchFixture.serviceID(ctx, "checkout")))
	alias, aliasErr := queryAlias.First(ctx)
	s.Require().NoError(aliasErr)
	checkout := rez.KnowledgeEntityRef{
		Category: kne.CategoryContainer,
		Kind:     "service",
		ProviderResourceRef: rez.ProviderResourceRef{
			Provider:          alias.Provider,
			ProviderNamespace: alias.ProviderNamespace,
			ResourceRef:       alias.ProviderResourceRef,
		},
	}
	// The alert fires as the deployment finishes, minutes after situationTestStart.
	firedAt := int(s.changesAt(10).Sub(situationTestStart) / time.Minute)
	episode := situationFixture.alertEpisode(ctx, "checkout-errors", firedAt, checkout)
	situationFixture.processNotified(ctx)
	alertSituation := situationFixture.placed(ctx, episode)[0]
	s.Require().NotNil(alertSituation)
	_, raiseErr := situationFixture.situations.RaiseSituation(ctx, alertSituation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)

	s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	joined := w.situation(ctx)
	s.Equal(alertSituation.ID, joined.ID, "the finding joins the raised situation sharing its service")
	evaluated, _ := situationFixture.evaluate(ctx, joined.ID)

	raises := 0
	for _, action := range s.actions(evaluated) {
		if action == sitact.ActionRaised {
			raises++
		}
	}
	s.Equal(1, raises, "joining a raised situation does not raise it again")
}

func (s *WatchServiceSuite) TestWatchFindingQueuedBeforeItsWatchIsDisabledRaisesNothing() {
	ctx, tdb := s.SetupTestDatabase()
	w := s.newWatchFindingObservationSourceFixture(ctx, tdb)
	watchFixture, situationFixture, watch, finding := w.watches, w.situations, w.watch, w.finding
	ref := rez.SituationObservationRef{WatchFindingID: finding.ID}

	s.Run("a finding processed after the disable starts no candidate", func() {
		_, setErr := watchFixture.service.SetAutoWatchDefinitionMode(watchFixture.adminContext(ctx), *watch.AutoWatchDefinitionID, awd.ModeShadow)
		s.Require().NoError(setErr)
		s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, ref))
		count, countErr := watchFixture.tdb.Client(ctx).SituationObservation.Query().
			Where(sitobs.WatchFindingID(finding.ID)).
			Count(ctx)
		s.Require().NoError(countErr)
		s.Zero(count)
	})

	s.Run("a candidate it started is not raised by it once disabled", func() {
		_, enableErr := watchFixture.service.SetAutoWatchDefinitionMode(watchFixture.adminContext(ctx), *watch.AutoWatchDefinitionID, awd.ModeNoticesEnabled)
		s.Require().NoError(enableErr)
		s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, ref))
		candidate := w.situation(ctx)
		_, setErr := watchFixture.service.SetAutoWatchDefinitionMode(watchFixture.adminContext(ctx), *watch.AutoWatchDefinitionID, awd.ModeShadow)
		s.Require().NoError(setErr)

		situationFixture.clock.Advance(situations.CollectionWindow)
		held, _ := situationFixture.evaluate(ctx, candidate.ID)
		s.Nil(held.RaisedAt)
		s.Len(held.Edges.Observations, 1, "the finding stays visible on the candidate")
		s.Empty(situationFixture.situationUpdates, "nothing asks for a notice")
	})
}

// newLateFinishWatchFindingObservationSourceFixture opens an allowed finding whose regression confirms at changesAt(70) under
// a provisional evaluation end, before a finish at changesAt(1) places its confirming buckets outside the
// evaluation.
func (s *dbTestSuite) newLateFinishWatchFindingObservationSourceFixture(ctx context.Context, tdb rez.Database) *watchFindingObservationSourceFixture {
	watchFixture := s.newWatchServiceFixture(ctx, tdb)
	watchFixture.deploy(ctx, "setup", "checkout", nil)
	watchFixture.enableNotices(ctx, watchFixture.define(ctx, watchFixture.serviceID(ctx, "checkout")))
	watchFixture.reader.readBuckets = s.scriptedBuckets(func(start time.Time) bucketCounts {
		if start.Before(s.changesAt(60)) {
			return bucketCounts{requests: 1000, errors: 20}
		}
		return bucketCounts{requests: 1000, errors: 80}
	})
	watch := watchFixture.onlyWatch(ctx, watchFixture.phase(ctx, "d-1", projections.DeploymentStatusStarted, s.changesAt(0)))
	watch = watchFixture.readAt(ctx, watch, s.changesAt(72))
	finding := watchFixture.finding(ctx, watch)
	s.Require().NotNil(finding)
	situationFixture := s.newSituationServiceFixture(ctx, watchFixture.tdb)
	situationFixture.clock.Set(s.changesAt(72))
	return &watchFindingObservationSourceFixture{watches: watchFixture, situations: situationFixture, watch: watch, finding: finding}
}

func (s *WatchServiceSuite) TestALateFinishKeepsAnAttachedFindingAndPresentsTheCorrection() {
	ctx, tdb := s.SetupTestDatabase()
	w := s.newLateFinishWatchFindingObservationSourceFixture(ctx, tdb)
	watchFixture, situationFixture, watch, finding := w.watches, w.situations, w.watch, w.finding
	ref := rez.SituationObservationRef{WatchFindingID: finding.ID}
	s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, ref))
	situation := w.situation(ctx)
	s.Nil(situation.RaisedAt)

	watchFixture.finish(ctx, watch, s.changesAt(1), s.changesAt(73))
	s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, ref))
	s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, ref))

	s.Equal(situation.ID, w.situation(ctx).ID, "the correction keeps the observation")
	count, countErr := watchFixture.tdb.Client(ctx).SituationObservation.Query().
		Where(sitobs.WatchFindingID(finding.ID)).
		Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(1, count, "reprocessing adds no observation")
	loaded, loadErr := situationFixture.situations.LoadObservations(ctx, []rez.SituationObservationRef{ref}, rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	observation := loaded[ref]
	s.Require().NotNil(observation.WatchFinding)
	s.Equal(schematypes.WatchStatusClear, observation.WatchFinding.Status, "it presents the corrected assessment")
	s.True(s.changesAt(70).Equal(observation.WatchFinding.ConfirmedAt), "with its first confirmation")
	s.False(observation.Active)

	situationFixture.clock.Advance(situations.CollectionWindow)
	held, _ := situationFixture.evaluate(ctx, situation.ID)
	s.Nil(held.RaisedAt, "a finding no longer confirmed raises nothing")
	s.Len(held.Edges.Observations, 1, "it stays on the candidate it joined")
	s.Equal(wfd.NoticeAllowed, watchFixture.finding(ctx, watch).Notice, "the notice decision is kept")
}

func (s *WatchServiceSuite) TestALateFinishBeforePlacementPlacesNothing() {
	ctx, tdb := s.SetupTestDatabase()
	w := s.newLateFinishWatchFindingObservationSourceFixture(ctx, tdb)
	watchFixture, situationFixture, watch, finding := w.watches, w.situations, w.watch, w.finding
	watchFixture.finish(ctx, watch, s.changesAt(1), s.changesAt(73))

	s.Require().NoError(situationFixture.situations.ProcessObservation(ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))

	count, countErr := watchFixture.tdb.Client(ctx).SituationObservation.Query().
		Where(sitobs.WatchFindingID(finding.ID)).
		Count(ctx)
	s.Require().NoError(countErr)
	s.Zero(count, "a finding no longer confirmed starts no candidate")
}
