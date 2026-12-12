package db

import (
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
)

func (s *SituationServiceSuite) TestAMergedSituationListsItsSourcesActions() {
	_, tdb := s.SetupTestDatabase()
	ctx, _ := s.NewIdentity(tdb, "responder")
	h := s.newFixture(tdb)
	target := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)}})
	source := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-latency", 6)}})
	restart := rez.RecordSituationActionParams{
		Kind:       sae.ActionKindManual,
		Title:      "Restarted checkout",
		OccurredAt: situationTestStart.Add(10 * time.Minute),
	}
	recorded, recordErr := h.situations.RecordSituationAction(ctx, source.ID, restart)
	s.Require().NoError(recordErr)

	_, mergeErr := h.situations.MergeSituations(ctx, rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID})
	s.Require().NoError(mergeErr)

	listed, listErr := h.situations.ListSituationActions(ctx, target.ID)
	s.Require().NoError(listErr)
	s.Require().Len(listed, 1)
	s.Equal(recorded.ID, listed[0].ID, "the source's action keeps its entry")
	marked, markErr := h.situations.MarkSituationActionRemedial(ctx, target.ID, recorded.ID)
	s.Require().NoError(markErr)
	s.Equal(sae.RemedialIntentHumanStated, *marked.RemedialIntent, "the target's responders state it was a fix")
}
