package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/document"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	ol "github.com/rezible/rezible/ent/operationallearning"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/retrospective"
	sit "github.com/rezible/rezible/ent/situation"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type RetrospectiveDraftServiceSuite struct {
	dbTestSuite
}

func TestRetrospectiveDraftServiceSuite(t *testing.T) {
	suite.Run(t, &RetrospectiveDraftServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// extractedLearning creates a learning the extractor would have written from the situation.
func (s *RetrospectiveDraftServiceSuite) extractedLearning(ctx context.Context, learnings *OperationalLearningService, situation *ent.Situation, subjectID uuid.UUID, body string) *ent.OperationalLearning {
	params := rez.CreateOperationalLearningParams{
		OperationalLearningContent: rez.OperationalLearningContent{
			Kind:     ol.KindFailurePattern,
			Body:     body,
			Subjects: []rez.OperationalLearningSubjectRef{{EntityID: &subjectID}},
		},
		Origin: ol.OriginInferred,
		Evidence: []rez.OperationalLearningEvidenceRef{{
			ObservationKey: "situation:" + situation.ID.String() + ":" + body,
			SituationID:    &situation.ID,
		}},
	}
	learning, createErr := learnings.CreateOperationalLearning(ctx, params)
	s.Require().NoError(createErr)
	return learning
}

func (s *RetrospectiveDraftServiceSuite) TestTheDraftIsComposedFromTheIncidentsEvidenceWhenRead() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents, management := incs.details, incs.management
	declarerCtx, declarerID := f.declarer(ctx)
	client := tdb.Client(ctx)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5)}})
	declared := incs.declare(ctx, situation.ID)

	learnings := NewOperationalLearningService(tdb, f.clock, &KnowledgeGraphQueryService{db: tdb})
	checkoutID := f.knownEntity(ctx, f.serviceRef("checkout"))
	pool := s.extractedLearning(ctx, learnings, situation, checkoutID, "Checkout's pool saturates under retries.")
	flags := s.extractedLearning(ctx, learnings, situation, checkoutID, "Checkout's flag cache needs a flush after a rollout.")
	unlinked := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-latency", 5)}})
	elsewhere := s.extractedLearning(ctx, learnings, unlinked, checkoutID, "Checkout's cache warms slowly.")
	finding := &ent.InvestigationFindingVersion{ID: uuid.New(), Title: "Pool exhausted", Body: "Retries held every connection."}
	verification := &ent.OutcomeVerification{
		ID:              uuid.New(),
		RecoveryVerdict: ov.RecoveryVerdictRecovered,
	}
	briefs := mocks.NewMockSituationBriefService(s.T())
	briefs.EXPECT().
		GetSituationSummary(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, id uuid.UUID) (*rez.SituationSummary, error) {
			loaded, getErr := f.situations.GetSituation(ctx, sit.ID(id))
			summary := &rez.SituationSummary{
				Situation: loaded,
				Brief:     &rez.SituationBrief{},
				Findings:  []*ent.InvestigationFindingVersion{finding},
				Learnings: []*ent.OperationalLearning{pool, flags},
			}
			return summary, getErr
		})
	outcomes := mocks.NewMockOutcomeVerificationService(s.T())
	outcomes.EXPECT().
		ListSituationOutcomes(mock.Anything, mock.Anything).
		Return(&rez.SituationOutcomes{Verifications: []*ent.OutcomeVerification{verification}}, nil)
	drafts := NewRetrospectiveDraftService(tdb, f.clock, incidents, briefs, outcomes, learnings)
	retros, retrosErr := NewRetrospectiveService(tdb, nil)
	s.Require().NoError(retrosErr)

	recordAction := func(title string) *ent.SystemAnalysisEntry {
		params := rez.RecordIncidentActionParams{Kind: sae.ActionKindConfig, Title: title, OccurredAt: f.clock.Now()}
		action, recordErr := management.RecordIncidentAction(declarerCtx, declared.ID, params)
		s.Require().NoError(recordErr)
		return action
	}
	paused := recordAction("Paused the checkout rollout")
	incs.resolve(ctx, declared.ID)
	retro := client.Retrospective.Query().Where(retrospective.IncidentID(declared.ID)).OnlyX(ctx)
	documentContent := func() []byte {
		return client.Document.Query().Where(document.ID(retro.DocumentID)).OnlyX(ctx).Content
	}
	writtenContent := documentContent()
	read := func() *rez.RetrospectiveDraft {
		draft, getErr := drafts.GetRetrospectiveDraft(ctx, retro.ID)
		s.Require().NoError(getErr)
		return draft
	}

	// citations are the citations of the draft's blocks of the kind.
	citations := func(draft *rez.RetrospectiveDraft, kind rez.RetrospectiveDraftBlockKind) []rez.RetrospectiveDraftCitation {
		var cited []rez.RetrospectiveDraftCitation
		for _, block := range draft.Blocks {
			if block.Kind == kind {
				cited = append(cited, block.Citations...)
			}
		}
		return cited
	}
	actionCitation := func(action *ent.SystemAnalysisEntry) rez.RetrospectiveDraftCitation {
		return rez.RetrospectiveDraftCitation{Kind: rez.RetrospectiveDraftCitesAnalysisEntry, ID: action.ID}
	}

	built := read()
	s.True(built.BuiltAt.Equal(f.clock.Now()), "the draft is composed when read")
	s.Contains(citations(built, rez.RetrospectiveDraftSituation), rez.RetrospectiveDraftCitation{Kind: rez.RetrospectiveDraftCitesSituation, ID: situation.ID})
	s.Contains(citations(built, rez.RetrospectiveDraftActions), actionCitation(paused))
	s.Contains(citations(built, rez.RetrospectiveDraftOutcomes), rez.RetrospectiveDraftCitation{Kind: rez.RetrospectiveDraftCitesOutcomeVerification, ID: verification.ID}, "the linked situation's recovery is cited")
	s.Equal(writtenContent, documentContent(), "reading the draft never writes the document")
	s.Empty(built.ConfirmedTakeaways)

	second := recordAction("Flushed the flag cache")
	s.Contains(citations(read(), rez.RetrospectiveDraftActions), actionCitation(second), "new evidence is in the next read")

	s.Run("confirming a takeaway confirms its learning pinned to the takeaway's text", func() {
		changed := rez.ConfirmRetrospectiveTakeawayParams{LearningID: pool.ID, Body: "Checkout's pool is fine."}
		_, changedErr := drafts.ConfirmRetrospectiveTakeaway(declarerCtx, retro.ID, changed)
		s.Equal(errs.CodeConflict, errs.CodeOf(changedErr), "only the text the draft shows")
		other := rez.ConfirmRetrospectiveTakeawayParams{LearningID: elsewhere.ID, Body: elsewhere.Body}
		_, otherErr := drafts.ConfirmRetrospectiveTakeaway(declarerCtx, retro.ID, other)
		s.Equal(errs.CodeConflict, errs.CodeOf(otherErr), "only a learning of a linked situation")
		s.Nil(client.OperationalLearning.GetX(ctx, elsewhere.ID).ConfirmedAt)

		params := rez.ConfirmRetrospectiveTakeawayParams{LearningID: pool.ID, Body: pool.Body}
		confirmed, confirmErr := drafts.ConfirmRetrospectiveTakeaway(declarerCtx, retro.ID, params)
		s.Require().NoError(confirmErr)
		s.Equal(pool.ID, confirmed.ID)
		f.clock.Advance(time.Minute)
		again, againErr := drafts.ConfirmRetrospectiveTakeaway(declarerCtx, retro.ID, params)
		s.Require().NoError(againErr)
		s.True(confirmed.ConfirmedAt.Equal(*again.ConfirmedAt), "a confirmed learning is returned unchanged")

		unconfirmed := client.OperationalLearning.GetX(ctx, flags.ID)
		s.Nil(unconfirmed.ConfirmedAt, "an unreviewed takeaway stays unconfirmed")
		s.Equal(ol.OriginInferred, unconfirmed.Origin)

		takeaways := read().ConfirmedTakeaways
		s.Require().Len(takeaways, 1)
		s.Equal(pool.ID, takeaways[0].ID)
		s.Require().NotNil(takeaways[0].Edges.ConfirmedBy)
		s.Equal(declarerID, takeaways[0].Edges.ConfirmedBy.ID)
	})

	s.Run("a closed review's draft still reads its evidence but confirms nothing", func() {
		_, skipErr := retros.SkipReview(declarerCtx, retro.ID, "A minor blip")
		s.Require().NoError(skipErr)

		restarted := recordAction("Restarted checkout")
		s.Contains(citations(read(), rez.RetrospectiveDraftActions), actionCitation(restarted))

		params := rez.ConfirmRetrospectiveTakeawayParams{LearningID: flags.ID, Body: flags.Body}
		_, closedErr := drafts.ConfirmRetrospectiveTakeaway(declarerCtx, retro.ID, params)
		s.Equal(errs.CodeConflict, errs.CodeOf(closedErr))
		s.Nil(client.OperationalLearning.GetX(ctx, flags.ID).ConfirmedAt)
		s.Equal(writtenContent, documentContent())
	})
}

func (s *RetrospectiveDraftServiceSuite) TestAnObservedResolutionsDraftListsTheProvidersMilestones() {
	ctx, tdb := s.SetupTestDatabase()
	f, incs := s.observedLifecycleFixture(ctx, tdb)
	client := tdb.Client(ctx)
	observed := s.observedIncident(ctx, tdb, incs.details)
	id := observed.mustObserve(ctx, 0, nil)
	observed.mustObserve(ctx, 30, new(25))
	observed.mustObserve(ctx, 40, nil)
	observed.mustObserve(ctx, 60, new(55))

	learnings := NewOperationalLearningService(tdb, f.clock, &KnowledgeGraphQueryService{db: tdb})
	drafts := NewRetrospectiveDraftService(tdb, f.clock, incs.details, mocks.NewMockSituationBriefService(s.T()), mocks.NewMockOutcomeVerificationService(s.T()), learnings)
	retro := client.Retrospective.Query().Where(retrospective.IncidentID(id)).OnlyX(ctx)
	draft, draftErr := drafts.GetRetrospectiveDraft(ctx, retro.ID)
	s.Require().NoError(draftErr)

	var timeline []rez.RetrospectiveDraftCitation
	for _, block := range draft.Blocks {
		if block.Kind == rez.RetrospectiveDraftTimeline {
			timeline = append(timeline, block.Citations...)
		}
	}
	milestones := client.IncidentMilestone.Query().Where(im.IncidentID(id)).AllX(ctx)
	s.Require().Len(milestones, 3, "two resolutions and the reopening")
	for _, milestone := range milestones {
		s.Contains(timeline, rez.RetrospectiveDraftCitation{Kind: rez.RetrospectiveDraftCitesMilestone, ID: milestone.ID}, "the timeline cites the %s", milestone.Kind)
	}
}
