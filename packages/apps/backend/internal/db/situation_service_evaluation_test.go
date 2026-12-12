package db

import (
	"context"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ale "github.com/rezible/rezible/ent/alertepisode"
	inc "github.com/rezible/rezible/ent/incident"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	inv "github.com/rezible/rezible/ent/investigation"
	inver "github.com/rezible/rezible/ent/investigationevidencerevision"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitact "github.com/rezible/rezible/ent/situationaction"
	sitjudg "github.com/rezible/rezible/ent/situationjudgment"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/situations"
)

// evaluate runs the situation's evaluation, as its job does. It returns the situation and the deadline the
// evaluation scheduled, if any.
func (f *situationServiceFixture) evaluate(ctx context.Context, id uuid.UUID) (*ent.Situation, *time.Time) {
	f.evaluations = nil
	f.s.Require().NoError(f.situations.EvaluateSituation(ctx, id))
	situation, getErr := f.situations.GetSituation(ctx, sit.ID(id))
	f.s.Require().NoError(getErr)
	var deadline *time.Time
	for _, evaluation := range f.evaluations {
		if evaluation.SituationID == id && evaluation.DueAt != nil {
			deadline = evaluation.DueAt
		}
	}
	return situation, deadline
}

func (s *SituationServiceSuite) lastAction(situation *ent.Situation) *ent.SituationAction {
	return situation.Edges.Actions[len(situation.Edges.Actions)-1]
}

func (s *SituationServiceSuite) TestEvaluationClosesFinishedSituations() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)

	// The alert finished at minute 15, before the situation was created at minute 30.
	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	f.resolve(ctx, "checkout-errors", 5, 10)
	created := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	_, raiseErr := f.situations.RaiseSituation(ctx, created.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)
	closesAt := created.CreatedAt.Add(situations.SituationQuietPeriod)

	open, deadline := f.evaluate(ctx, created.ID)
	s.Nil(open.ClosedAt)
	s.Require().NotNil(deadline)
	s.True(closesAt.Equal(*deadline), "the next deadline is the attachment plus the quiet period")

	f.clock.Set(closesAt.Add(time.Minute))
	closed, _ := f.evaluate(ctx, created.ID)
	s.Equal(sit.CloseReasonStabilized, *closed.CloseReason)
	s.True(closesAt.Equal(*closed.ClosedAt), "it closes at the computed time")
	s.Equal(sitact.ActionClosed, s.lastAction(closed).Action)
	s.True(f.clock.Now().Equal(s.lastAction(closed).At), "the action records the processing time")
	s.Nil(s.lastAction(closed).UserID)
}

func (s *SituationServiceSuite) TestEvaluationExpiresCandidates() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	watched := f.alertEpisode(ctx, "checkout-errors", 30)
	muted := f.alertEpisode(ctx, "payment-errors", 30)
	candidate := f.create(ctx, map[string][]uuid.UUID{"Checkout": {watched}})
	mutedCandidate := f.create(ctx, map[string][]uuid.UUID{"Payments": {muted}})
	_, muteErr := f.situations.SetSituationMute(ctx, mutedCandidate.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)

	f.clock.Advance(situations.CollectionWindow)
	investigated, _ := f.evaluate(ctx, candidate.ID)
	s.Require().NotNil(investigated.InvestigationID)

	f.clock.Set(candidate.CreatedAt.Add(situations.CandidateMaxAge))
	expired, _ := f.evaluate(ctx, candidate.ID)
	s.Equal(sit.CloseReasonExpired, *expired.CloseReason, "a never-raised candidate expires with unfinished evidence")
	s.Nil(s.lastAction(expired).UserID)
	s.Equal(investigated.InvestigationID, expired.InvestigationID, "it keeps its investigation")
	dismissed, _ := f.evaluate(ctx, mutedCandidate.ID)
	s.Equal(sit.CloseReasonDismissed, *dismissed.CloseReason)
	s.Nil(s.lastAction(dismissed).UserID)
}

func (s *SituationServiceSuite) TestEvaluationClosureWaitsForIncidentsHoldsAndAttachments() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents, management := incs.details, incs.management

	// An unresolved incident holds a situation open until its resolution plus the quiet period.
	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	f.resolve(ctx, "checkout-errors", 5, 10)
	linked := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	incident := incs.declare(ctx, linked.ID)
	_, deadline := f.evaluate(ctx, linked.ID)
	s.Nil(deadline, "nothing can close it while the incident is unresolved")

	resolvedAt := f.clock.Now().Add(time.Hour)
	f.evaluations = nil
	resolution := rez.AddIncidentMilestoneParams{IncidentID: incident.ID, Kind: im.KindResolution, Timestamp: resolvedAt}
	_, resolveErr := management.AddMilestone(ctx, resolution)
	s.Require().NoError(resolveErr)
	s.Contains(f.evaluations, jobs.EvaluateSituation{SituationID: linked.ID}, "a milestone requests evaluation")
	resolved, getErr := incidents.GetIncident(ctx, inc.ID(incident.ID))
	s.Require().NoError(getErr)
	s.NotNil(resolved.Edges.Retrospective, "resolving creates the retrospective")
	_, deadline = f.evaluate(ctx, linked.ID)
	s.Require().NotNil(deadline)
	s.True(resolvedAt.Add(situations.SituationQuietPeriod).Equal(*deadline))

	// A hold defers closure; a later attachment defers it again.
	first := f.alertEpisode(ctx, "cart-errors", 5)
	f.resolve(ctx, "cart-errors", 5, 10)
	held := f.create(ctx, map[string][]uuid.UUID{"Cart": {first}})
	f.clock.Advance(situations.CollectionWindow)
	holdUntil := f.clock.Now().Add(2 * time.Hour)
	_, holdErr := f.situations.SetSituationHold(ctx, held.ID, &rez.SituationHold{Until: &holdUntil})
	s.Require().NoError(holdErr)
	_, deadline = f.evaluate(ctx, held.ID)
	s.Require().NotNil(deadline)
	s.True(holdUntil.Equal(*deadline))

	f.clock.Advance(3 * time.Hour)
	second := f.alertEpisode(ctx, "cart-latency", 5)
	f.resolve(ctx, "cart-latency", 5, 10)
	attach := AttachSituationObservationsParams{
		SituationID:  held.ID,
		Observations: s.episodeRefs(second),
	}
	s.Require().NoError(f.situations.AttachSituationObservations(ctx, attach))
	open, deadline := f.evaluate(ctx, held.ID)
	s.Nil(open.ClosedAt)
	s.Require().NotNil(deadline)
	s.True(f.clock.Now().Add(situations.SituationQuietPeriod).Equal(*deadline))
}

func (s *SituationServiceSuite) TestEvaluationRaisesCandidates() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)

	// A second alert source raises on breadth once the collection window has passed.
	first := f.alertEpisode(ctx, "checkout-errors", 29)
	second := f.alertEpisode(ctx, "checkout-latency", 30)
	candidate := f.create(ctx, map[string][]uuid.UUID{"Checkout": {first, second}})
	collecting, deadline := f.evaluate(ctx, candidate.ID)
	s.Nil(collecting.RaisedAt, "only a hard reason raises while collecting")
	s.Empty(collecting.Edges.Judgments)
	s.Require().NotNil(deadline)
	s.True(candidate.CreatedAt.Add(situations.CollectionWindow).Equal(*deadline))

	f.clock.Set(*deadline)
	raised, _ := f.evaluate(ctx, candidate.ID)
	s.NotNil(raised.RaisedAt)
	s.NotNil(raised.InvestigationID)
	s.Require().NotEmpty(raised.Edges.Judgments)
	s.Equal(sitjudg.OutcomeNeedsDecision, raised.Edges.Judgments[0].Outcome)
	s.Equal(sitjudg.DecisionRaise, raised.Edges.Judgments[0].Decision)
	s.Equal([]schematypes.SituationRaiseReason{schematypes.SituationRaiseReasonBreadth}, raised.Edges.Judgments[0].CitedReasons)
	s.Equal(situations.JudgeRules, raised.Edges.Judgments[0].Judge)
	s.Equal(sitact.ActionRaised, s.lastAction(raised).Action)
	s.Nil(s.lastAction(raised).UserID)

	// A hard reason raises before the collection window ends.
	var wide []uuid.UUID
	for _, definition := range []string{"cart-a", "cart-b", "cart-c", "cart-d"} {
		wide = append(wide, f.alertEpisode(ctx, definition, 30))
	}
	broad := f.create(ctx, map[string][]uuid.UUID{"Cart": wide})
	hardRaised, _ := f.evaluate(ctx, broad.ID)
	s.NotNil(hardRaised.RaisedAt)
	s.Equal(sitjudg.OutcomeRaise, hardRaised.Edges.Judgments[0].Outcome)

	// Unchanged facts are judged once.
	lone := f.alertEpisodeWithSeverity(ctx, "search-errors", schematypes.SignalSeverityWarning, 30)
	held := f.create(ctx, map[string][]uuid.UUID{"Search": {lone}})
	f.clock.Advance(situations.CollectionWindow)
	judged, _ := f.evaluate(ctx, held.ID)
	rejudged, _ := f.evaluate(ctx, held.ID)
	s.Nil(rejudged.RaisedAt)
	s.Equal(sitjudg.DecisionHold, rejudged.Edges.Judgments[0].Decision)
	s.Equal(judged.Edges.Judgments[0].ID, rejudged.Edges.Judgments[0].ID)
	queryJudgments := tdb.Client(ctx).SituationJudgment.Query().
		Where(sitjudg.SituationID(held.ID))
	judgments, countErr := queryJudgments.Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(1, judgments)
}

func (s *SituationServiceSuite) TestEvaluationLimitsAutomaticInvestigations() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")

	// An incident link made without a user raises with no user, but its investigation is not automatic.
	incs := f.newIncidentsFixture(ctx)
	episode := f.alertEpisode(ctx, "payment-errors", 25)
	linked := f.create(ctx, map[string][]uuid.UUID{"Payments": {episode}})
	incs.declare(ctx, linked.ID)
	linkRaised, getErr := f.situations.GetSituation(ctx, sit.ID(linked.ID))
	s.Require().NoError(getErr)
	s.Equal(sitact.ActionRaised, s.lastAction(linkRaised).Action)
	s.Nil(s.lastAction(linkRaised).UserID)
	s.NotNil(linkRaised.InvestigationID)
	critical := func(definition string) *ent.Situation {
		return f.create(ctx, map[string][]uuid.UUID{definition: {f.alertEpisode(ctx, definition, 30)}})
	}
	// Two warning alerts from different sources raise on breadth without starting early.
	broad := func(name string) *ent.Situation {
		first := f.alertEpisodeWithSeverity(ctx, name+"-errors", schematypes.SignalSeverityWarning, 25, checkout)
		second := f.alertEpisodeWithSeverity(ctx, name+"-latency", schematypes.SignalSeverityWarning, 25, checkout)
		return f.create(ctx, map[string][]uuid.UUID{name: {first, second}})
	}
	earlyStarts := []*ent.Situation{critical("search-errors"), critical("login-errors")}
	raisedFirst := broad("cart")
	waiting := critical("profile-errors")
	raisedLater := broad("orders")

	// Early starts and an automatic raise's start fill one limit.
	f.clock.Advance(situations.CollectionWindow)
	for _, candidate := range earlyStarts {
		started, _ := f.evaluate(ctx, candidate.ID)
		s.NotNil(started.InvestigationID)
		s.Nil(started.RaisedAt)
	}
	raised, _ := f.evaluate(ctx, raisedFirst.ID)
	s.NotNil(raised.RaisedAt)
	s.NotNil(raised.InvestigationID, "an automatic raise starts the last investigation within the limit")

	// Past it, neither path starts one.
	held, _ := f.evaluate(ctx, waiting.ID)
	s.Nil(held.InvestigationID, "past the limit a critical candidate waits")
	s.Nil(held.RaisedAt)
	limitedRaise, _ := f.evaluate(ctx, raisedLater.ID)
	s.NotNil(limitedRaise.RaisedAt)
	s.Nil(limitedRaise.InvestigationID, "past the limit an automatic raise starts none")
	s.Equal(sit.InvestigationNotStartedReasonAutomaticLimit, *limitedRaise.InvestigationNotStartedReason)

	started, startErr := f.situations.StartSituationInvestigation(ctx, waiting.ID)
	s.Require().NoError(startErr)
	s.NotNil(started.InvestigationID, "a person can still start one")
	s.Nil(started.RaisedAt, "starting it leaves the situation a candidate")

	queryAutomatic := tdb.Client(ctx).Investigation.Query().
		Where(inv.StartedAutomaticallyAtNotNil())
	automatic, countErr := queryAutomatic.Count(ctx)
	s.Require().NoError(countErr)
	s.Equal(situations.AutoInvestigationLimit, automatic, "people's starts and incident links are not automatic")

	otherCtx, _ := s.SetupTestDatabase()
	otherEpisode := f.alertEpisode(otherCtx, "search-errors", 25)
	other := f.create(otherCtx, map[string][]uuid.UUID{"Search": {otherEpisode}})
	f.clock.Advance(situations.CollectionWindow)
	otherStarted, _ := f.evaluate(otherCtx, other.ID)
	s.NotNil(otherStarted.InvestigationID, "another organization's limit is its own")
}

func (s *SituationServiceSuite) TestCriticalCandidatesAreInvestigatedBeforeRaising() {
	_, tdb := s.SetupTestDatabase()
	// Setting a signal's attention is a person's change.
	ctx, _ := s.NewIdentity(tdb, "responder")
	f := s.newSituationServiceFixture(ctx, tdb)
	candidate := func(definition string, severity schematypes.SignalSeverity) *ent.Situation {
		episode := f.alertEpisodeWithSeverity(ctx, definition, severity, 30)
		return f.create(ctx, map[string][]uuid.UUID{definition: {episode}})
	}
	critical := candidate("checkout-errors", schematypes.SignalSeverityCritical)
	warning := candidate("cart-errors", schematypes.SignalSeverityWarning)
	unknown := candidate("search-errors", schematypes.SignalSeverityUnknown)
	watched := candidate("payment-errors", schematypes.SignalSeverityCritical)
	muted := candidate("login-errors", schematypes.SignalSeverityCritical)
	resolvedEpisode := f.alertEpisodeWithSeverity(ctx, "orders-errors", schematypes.SignalSeverityCritical, 25)
	resolved := f.create(ctx, map[string][]uuid.UUID{"orders-errors": {resolvedEpisode}})
	f.resolve(ctx, "orders-errors", 25, 30)
	for episodeID := range s.members(watched) {
		queryEpisode := tdb.Client(ctx).AlertEpisode.Query().
			Where(ale.ID(episodeID)).
			WithAlertDefinition(func(q *ent.AlertDefinitionQuery) {
				q.WithObservationSource()
			})
		episode, episodeErr := queryEpisode.Only(ctx)
		s.Require().NoError(episodeErr)
		_, watchErr := f.situations.SetObservationSourceAttention(ctx, episode.Edges.AlertDefinition.Edges.ObservationSource.ID, obsrc.AttentionLevelWatchOnly)
		s.Require().NoError(watchErr)
	}
	_, muteErr := f.situations.SetSituationMute(ctx, muted.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)

	collecting, _ := f.evaluate(ctx, critical.ID)
	s.Nil(collecting.InvestigationID, "no investigation while collecting")

	f.clock.Advance(situations.CollectionWindow)
	investigated, _ := f.evaluate(ctx, critical.ID)
	s.Require().NotNil(investigated.InvestigationID)
	s.Nil(investigated.RaisedAt, "it is still a candidate")
	investigation, investigationErr := f.investigations.GetInvestigation(ctx, *investigated.InvestigationID)
	s.Require().NoError(investigationErr)
	s.Require().NotNil(investigation.StartedAutomaticallyAt)
	s.True(f.clock.Now().Equal(*investigation.StartedAutomaticallyAt))

	for _, other := range []*ent.Situation{warning, unknown, watched, muted, resolved} {
		evaluated, _ := f.evaluate(ctx, other.ID)
		s.Nil(evaluated.InvestigationID, other.Title)
	}
}

// investigatedCandidate creates a critical candidate and evaluates it once its collection window has passed,
// which starts its investigation. It returns the candidate and a function that changes its alert's evidence.
func (f *situationServiceFixture) investigatedCandidate(ctx context.Context) (*ent.Situation, func()) {
	episode := f.alertEpisode(ctx, "checkout-errors", 30)
	created := f.create(ctx, map[string][]uuid.UUID{"Checkout": {episode}})
	f.clock.Advance(situations.CollectionWindow)
	investigated, _ := f.evaluate(ctx, created.ID)
	f.s.Require().NotNil(investigated.InvestigationID)
	return investigated, func() {
		f.alertEpisode(ctx, "checkout-errors", 30)
	}
}

// revisions counts the investigation's evidence revisions.
func (f *situationServiceFixture) revisions(ctx context.Context, investigationID uuid.UUID) int {
	queryRevisions := f.tdb.Client(ctx).InvestigationEvidenceRevision.Query().
		Where(inver.InvestigationID(investigationID))
	count, countErr := queryRevisions.Count(ctx)
	f.s.Require().NoError(countErr)
	return count
}

func (s *SituationServiceSuite) TestRaisingACandidateCatchesUpItsInvestigation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	candidate, changeEvidence := f.investigatedCandidate(ctx)
	investigationID := *candidate.InvestigationID
	investigation, investigationErr := f.investigations.GetInvestigation(ctx, investigationID)
	s.Require().NoError(investigationErr)
	analysisEntries := func() int {
		queryEntries := tdb.Client(ctx).SystemAnalysisEntry.Query().
			Where(sae.AnalysisID(investigation.SystemAnalysisID))
		count, countErr := queryEntries.Count(ctx)
		s.Require().NoError(countErr)
		return count
	}
	entriesAtStart := analysisEntries()

	changeEvidence()
	f.evaluate(ctx, candidate.ID)
	changeEvidence()
	f.evaluate(ctx, candidate.ID)
	s.Equal(0, f.revisions(ctx, investigationID), "a held candidate's evidence changes record no revision")
	s.Equal(entriesAtStart+2, analysisEntries(), "its analysis is kept current")

	raised, raiseErr := f.situations.RaiseSituation(ctx, candidate.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(raiseErr)
	s.Equal(investigationID, *raised.InvestigationID, "raising creates no second investigation")
	s.Contains(f.evaluations, jobs.EvaluateSituation{SituationID: candidate.ID}, "raising evaluates it at once")
	f.evaluate(ctx, candidate.ID)
	s.Equal(1, f.revisions(ctx, investigationID), "one revision covers everything that changed while held")

	_, againErr := f.situations.RaiseSituation(ctx, candidate.ID, rez.RaiseSituationParams{StartInvestigation: true})
	s.Require().NoError(againErr)
	f.evaluate(ctx, candidate.ID)
	s.Equal(1, f.revisions(ctx, investigationID), "raising again records none")

	s.Run("over the budget the catch-up is still recorded", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newSituationServiceFixture(ctx, tdb)
		candidate, changeEvidence := f.investigatedCandidate(ctx)
		changeEvidence()
		f.s.recordTurnUsage(ctx, f.tdb, time.Now(), agentTokenBudget, 0, 0)

		raised, raiseErr := f.situations.RaiseSituation(ctx, candidate.ID, rez.RaiseSituationParams{StartInvestigation: true})
		s.Require().NoError(raiseErr)
		s.NotNil(raised.RaisedAt)
		f.evaluate(ctx, candidate.ID)
		s.Equal(1, f.revisions(ctx, *candidate.InvestigationID))
	})
}

func (s *SituationServiceSuite) TestAutomaticRaiseOverBudgetStartsNoInvestigation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	checkout := f.entityRef(kne.CategoryContainer, "checkout")
	first := f.alertEpisode(ctx, "checkout-errors", 25, checkout)
	second := f.alertEpisode(ctx, "checkout-latency", 25, checkout)
	automatic := f.create(ctx, map[string][]uuid.UUID{"Checkout": {first, second}})
	f.s.recordTurnUsage(ctx, f.tdb, time.Now(), agentTokenBudget, 0, 0)

	f.clock.Advance(situations.CollectionWindow)
	raised, _ := f.evaluate(ctx, automatic.ID)
	s.NotNil(raised.RaisedAt, "an automatic raise still raises")
	s.Nil(raised.InvestigationID)
	s.Equal(sit.InvestigationNotStartedReasonBudget, *raised.InvestigationNotStartedReason)
}

func (s *SituationServiceSuite) TestEvaluationRefreshesInvestigations() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	episode := f.alertEpisode(ctx, "checkout-errors", 5)
	params := rez.CreateSituationParams{
		Title:        "Checkout errors",
		Observations: s.episodeRefs(episode),
		Raise:        &rez.RaiseSituationParams{StartInvestigation: true},
	}
	created, createErr := f.situations.CreateSituation(ctx, params)
	s.Require().NoError(createErr)
	revisions := func() int { return f.revisions(ctx, *created.InvestigationID) }
	remind := func() {
		f.alertEpisode(ctx, "checkout-errors", 5)
	}

	f.evaluate(ctx, created.ID)
	s.Equal(0, revisions(), "no evidence revision without a change")

	remind()
	f.evaluate(ctx, created.ID)
	f.evaluate(ctx, created.ID)
	s.Equal(1, revisions(), "one evidence revision per change")

	_, muteErr := f.situations.SetSituationMute(ctx, created.ID, &rez.SituationMute{Reason: sit.MuteReasonExpected})
	s.Require().NoError(muteErr)
	remind()
	remind()
	f.evaluate(ctx, created.ID)
	s.Equal(1, revisions(), "none while muted")

	_, unmuteErr := f.situations.SetSituationMute(ctx, created.ID, nil)
	s.Require().NoError(unmuteErr)
	f.evaluate(ctx, created.ID)
	s.Equal(2, revisions(), "one catch-up after unmute")
}

func (s *SituationServiceSuite) TestEvaluationCountsPriorOutcomesOfSources() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)

	// An episode in a raised situation opened before the lookback, which is not counted.
	longAgo := -100 * 24 * 60
	old := f.alertEpisode(ctx, "checkout-errors", longAgo)
	f.resolve(ctx, "checkout-errors", longAgo, longAgo+1)
	forgotten := f.create(ctx, map[string][]uuid.UUID{"Checkout": {old}})
	_, raiseErr := f.situations.RaiseSituation(ctx, forgotten.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseErr)

	// Two earlier episodes of the definition in one incident-linked situation, which counts once.
	first := f.alertEpisode(ctx, "checkout-errors", 0)
	f.resolve(ctx, "checkout-errors", 0, 1)
	second := f.alertEpisode(ctx, "checkout-errors", 10)
	f.resolve(ctx, "checkout-errors", 10, 11)
	linked := f.create(ctx, map[string][]uuid.UUID{"Checkout": {first, second}})
	incs.declare(ctx, linked.ID)

	// A third in a situation muted as not noteworthy.
	third := f.alertEpisode(ctx, "checkout-errors", 20)
	f.resolve(ctx, "checkout-errors", 20, 21)
	muted := f.create(ctx, map[string][]uuid.UUID{"Checkout": {third}})
	_, muteErr := f.situations.SetSituationMute(ctx, muted.ID, &rez.SituationMute{Reason: sit.MuteReasonNotNoteworthy})
	s.Require().NoError(muteErr)

	// One in a raised situation in another environment, which is not counted.
	f.environmentID = f.stagingEnvironment(ctx)
	elsewhere := f.alertEpisode(ctx, "checkout-errors", 25)
	staged := f.create(ctx, map[string][]uuid.UUID{"Checkout": {elsewhere}})
	_, raiseStagedErr := f.situations.RaiseSituation(ctx, staged.ID, rez.RaiseSituationParams{})
	s.Require().NoError(raiseStagedErr)
	f.environmentID = uuid.Nil

	latest := f.alertEpisode(ctx, "checkout-errors", 30)
	candidate := f.create(ctx, map[string][]uuid.UUID{"Checkout": {latest}})
	f.clock.Advance(situations.CollectionWindow)
	judged, _ := f.evaluate(ctx, candidate.ID)
	s.NotNil(judged.RaisedAt)
	s.Equal([]schematypes.SituationRaiseReason{schematypes.SituationRaiseReasonPastIncident}, judged.Edges.Judgments[0].CitedReasons)

	judgment, judgmentErr := tdb.Client(ctx).SituationJudgment.Get(ctx, judged.Edges.Judgments[0].ID)
	s.Require().NoError(judgmentErr)
	s.Require().Len(judgment.Facts.Observations, 1)
	want := schematypes.SituationPriorOutcomeFacts{Raised: 1, MutedNotNoteworthy: 1, IncidentLinked: 1}
	s.Equal(&want, judgment.Facts.Observations[0].PriorOutcomes)
}

func (s *SituationServiceSuite) TestEvaluationRefreshesTheTargetInvestigationAfterAMerge() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	investigated := func(definition string) (*ent.Situation, uuid.UUID) {
		episode := f.alertEpisode(ctx, definition, 5)
		params := rez.CreateSituationParams{
			Title:        definition,
			Observations: s.episodeRefs(episode),
			Raise:        &rez.RaiseSituationParams{StartInvestigation: true},
		}
		created, createErr := f.situations.CreateSituation(ctx, params)
		s.Require().NoError(createErr)
		return created, episode
	}
	target, _ := investigated("checkout-errors")
	source, moved := investigated("payment-errors")
	revisions := func() int { return f.revisions(ctx, *target.InvestigationID) }

	mergeParams := rez.MergeSituationsParams{SourceID: source.ID, TargetID: target.ID, Explanation: "same outage"}
	_, mergeErr := f.situations.MergeSituations(ctx, mergeParams)
	s.Require().NoError(mergeErr)
	merged, _ := f.evaluate(ctx, target.ID)
	s.Equal(1, revisions(), "the moved evidence reaches the target's investigation")

	observations, loadErr := f.situations.LoadObservations(ctx, s.episodeRefs(moved), rez.LoadSituationObservationsOptions{})
	s.Require().NoError(loadErr)
	s.Require().Len(observations, 1)
	s.Equal(observations[s.episodeRefs(moved)[0]].Revision, s.members(merged)[moved].ObservedRevision)

	f.evaluate(ctx, target.ID)
	s.Equal(1, revisions(), "evaluating again records nothing more")
}
