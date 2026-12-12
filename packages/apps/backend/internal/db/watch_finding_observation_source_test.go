package db

import (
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

// watchFinding opens a finding of a regression after a deployment of checkout to a notices-enabled watch, with the
// situations of its database at the time it opened.
func (s *SituationServiceSuite) watchFinding() (*watchServiceFixture, *situationServiceFixture, *ent.Watch, *ent.WatchFinding) {
	f := newWatchServiceFixture(&s.Suite)
	f.deploy("setup", "checkout", nil)
	f.enableNotices(f.define(f.serviceID("checkout")))
	f.regressionRates(nil)
	watch := f.onlyWatch(f.phase("d-1", projections.DeploymentStatusSucceeded, changesAt(10)))
	watch = f.readAt(watch, changesAt(22))
	finding := f.finding(watch)
	s.Require().NotNil(finding)
	h := s.newFixture(f.tdb)
	h.clock.Set(changesAt(22))
	return f, h, watch, finding
}

func (s *SituationServiceSuite) findingSituation(f *watchServiceFixture, h *situationServiceFixture, finding *ent.WatchFinding) *ent.Situation {
	querySituation := f.tdb.Client(f.ctx).Situation.Query().
		Where(sit.HasObservationsWith(sitobs.WatchFindingID(finding.ID)))
	situationID, queryErr := querySituation.OnlyID(f.ctx)
	s.Require().NoError(queryErr)
	situation, getErr := h.situations.GetSituation(f.ctx, sit.ID(situationID))
	s.Require().NoError(getErr)
	return situation
}

func (s *SituationServiceSuite) TestWatchFindingRaisesASituationWithoutAlerts() {
	f, h, watch, finding := s.watchFinding()

	s.Require().NoError(h.situations.ProcessObservation(f.ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	candidate := s.findingSituation(f, h, finding)
	s.Nil(candidate.RaisedAt)
	h.clock.Advance(situations.CollectionWindow)
	raised, _ := s.evaluate(f.ctx, h, candidate.ID)

	s.Require().NotNil(raised.RaisedAt)
	s.Contains(raised.Edges.Judgments[0].CitedReasons, schematypes.SituationRaiseReasonWatchFinding)

	// The investigation of the situation may cite the reads its finding's buckets were filled from.
	reads := mapset.NewSet[uuid.UUID]()
	for _, bucket := range f.buckets(watch, wcr.PhaseEvaluation) {
		if bucket.ProviderReadID != nil {
			reads.Add(*bucket.ProviderReadID)
		}
	}
	readIDs := reads.ToSlice()
	s.Require().NotEmpty(readIDs)
	citations := newCitationValidator(f.tdb)
	owned, ownedErr := citations.watchCheckResultReads(f.ctx, readIDs, []uuid.UUID{raised.ID})
	s.Require().NoError(ownedErr)
	s.ElementsMatch(readIDs, owned.ToSlice())
	unrelated, unrelatedErr := citations.watchCheckResultReads(f.ctx, readIDs, []uuid.UUID{uuid.New()})
	s.Require().NoError(unrelatedErr)
	s.Empty(unrelated.ToSlice(), "another situation cannot cite them")
}

func (s *SituationServiceSuite) TestWatchFindingJoinsARaisedSituationOfItsService() {
	f, h, _, finding := s.watchFinding()
	queryAlias := f.tdb.Client(f.ctx).KnowledgeSubjectAlias.Query().
		Where(ksa.EntityID(f.serviceID("checkout")))
	alias, aliasErr := queryAlias.First(f.ctx)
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
	firedAt := int(changesAt(10).Sub(situationTestStart) / time.Minute)
	episode := s.alertEpisode(f.ctx, f.tdb, h, "checkout-errors", firedAt, checkout)
	s.processNotified(f.ctx, h)
	alertSituation := s.placed(f.ctx, f.tdb, h, episode)[0]
	s.Require().NotNil(alertSituation)
	_, raiseErr := h.situations.RaiseSituation(f.ctx, alertSituation.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)

	s.Require().NoError(h.situations.ProcessObservation(f.ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))
	joined := s.findingSituation(f, h, finding)
	s.Equal(alertSituation.ID, joined.ID, "the finding joins the raised situation sharing its service")
	evaluated, _ := s.evaluate(f.ctx, h, joined.ID)

	raises := 0
	for _, action := range s.actions(evaluated) {
		if action == sitact.ActionRaised {
			raises++
		}
	}
	s.Equal(1, raises, "joining a raised situation does not raise it again")
}

func (s *SituationServiceSuite) TestWatchFindingQueuedBeforeItsWatchIsDisabledRaisesNothing() {
	f, h, watch, finding := s.watchFinding()
	ref := rez.SituationObservationRef{WatchFindingID: finding.ID}

	s.Run("a finding processed after the disable starts no candidate", func() {
		_, setErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(), *watch.AutoWatchDefinitionID, awd.ModeShadow)
		s.Require().NoError(setErr)
		s.Require().NoError(h.situations.ProcessObservation(f.ctx, ref))
		count, countErr := f.tdb.Client(f.ctx).SituationObservation.Query().
			Where(sitobs.WatchFindingID(finding.ID)).
			Count(f.ctx)
		s.Require().NoError(countErr)
		s.Zero(count)
	})

	s.Run("a candidate it started is not raised by it once disabled", func() {
		_, enableErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(), *watch.AutoWatchDefinitionID, awd.ModeNoticesEnabled)
		s.Require().NoError(enableErr)
		s.Require().NoError(h.situations.ProcessObservation(f.ctx, ref))
		candidate := s.findingSituation(f, h, finding)
		_, setErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(), *watch.AutoWatchDefinitionID, awd.ModeShadow)
		s.Require().NoError(setErr)

		h.clock.Advance(situations.CollectionWindow)
		held, _ := s.evaluate(f.ctx, h, candidate.ID)
		s.Nil(held.RaisedAt)
		s.Len(held.Edges.Observations, 1, "the finding stays visible on the candidate")
		s.Empty(h.situationUpdates, "nothing asks for a notice")
	})
}

// lateFinishFinding opens an allowed finding whose regression confirms at changesAt(70) under a provisional
// evaluation end, before a finish at changesAt(1) places its confirming buckets outside the evaluation.
func (s *SituationServiceSuite) lateFinishFinding() (*watchServiceFixture, *situationServiceFixture, *ent.Watch, *ent.WatchFinding) {
	f := newWatchServiceFixture(&s.Suite)
	f.deploy("setup", "checkout", nil)
	f.enableNotices(f.define(f.serviceID("checkout")))
	f.reader.readBuckets = scriptedBuckets(func(start time.Time) bucketCounts {
		if start.Before(changesAt(60)) {
			return bucketCounts{requests: 1000, errors: 20}
		}
		return bucketCounts{requests: 1000, errors: 80}
	})
	watch := f.onlyWatch(f.phase("d-1", projections.DeploymentStatusStarted, changesAt(0)))
	watch = f.readAt(watch, changesAt(72))
	finding := f.finding(watch)
	s.Require().NotNil(finding)
	h := s.newFixture(f.tdb)
	h.clock.Set(changesAt(72))
	return f, h, watch, finding
}

func (s *SituationServiceSuite) TestALateFinishKeepsAnAttachedFindingAndPresentsTheCorrection() {
	f, h, watch, finding := s.lateFinishFinding()
	ref := rez.SituationObservationRef{WatchFindingID: finding.ID}
	s.Require().NoError(h.situations.ProcessObservation(f.ctx, ref))
	situation := s.findingSituation(f, h, finding)
	s.Nil(situation.RaisedAt)

	f.finish(watch, changesAt(1), changesAt(73))
	s.Require().NoError(h.situations.ProcessObservation(f.ctx, ref))
	s.Require().NoError(h.situations.ProcessObservation(f.ctx, ref))

	s.Equal(situation.ID, s.findingSituation(f, h, finding).ID, "the correction keeps the observation")
	count, countErr := f.tdb.Client(f.ctx).SituationObservation.Query().
		Where(sitobs.WatchFindingID(finding.ID)).
		Count(f.ctx)
	s.Require().NoError(countErr)
	s.Equal(1, count, "reprocessing adds no observation")
	loaded, loadErr := h.situations.LoadObservations(f.ctx, []rez.SituationObservationRef{ref}, rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	observation := loaded[ref]
	s.Require().NotNil(observation.WatchFinding)
	s.Equal(schematypes.WatchStatusClear, observation.WatchFinding.Status, "it presents the corrected assessment")
	s.True(changesAt(70).Equal(observation.WatchFinding.ConfirmedAt), "with its first confirmation")
	s.False(observation.Active)

	h.clock.Advance(situations.CollectionWindow)
	held, _ := s.evaluate(f.ctx, h, situation.ID)
	s.Nil(held.RaisedAt, "a finding no longer confirmed raises nothing")
	s.Len(held.Edges.Observations, 1, "it stays on the candidate it joined")
	s.Equal(wfd.NoticeAllowed, f.finding(watch).Notice, "the notice decision is kept")
}

func (s *SituationServiceSuite) TestALateFinishBeforePlacementPlacesNothing() {
	f, h, watch, finding := s.lateFinishFinding()
	f.finish(watch, changesAt(1), changesAt(73))

	s.Require().NoError(h.situations.ProcessObservation(f.ctx, rez.SituationObservationRef{WatchFindingID: finding.ID}))

	count, countErr := f.tdb.Client(f.ctx).SituationObservation.Query().
		Where(sitobs.WatchFindingID(finding.ID)).
		Count(f.ctx)
	s.Require().NoError(countErr)
	s.Zero(count, "a finding no longer confirmed starts no candidate")
}
