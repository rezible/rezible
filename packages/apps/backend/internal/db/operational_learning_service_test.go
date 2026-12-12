package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ler "github.com/rezible/rezible/ent/learningextractionrun"
	ne "github.com/rezible/rezible/ent/normalizedevent"
	ol "github.com/rezible/rezible/ent/operationallearning"
	ri "github.com/rezible/rezible/ent/reviewitem"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/test"
)

type OperationalLearningServiceSuite struct {
	dbTestSuite
}

func TestOperationalLearningServiceSuite(t *testing.T) {
	suite.Run(t, &OperationalLearningServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// operationalLearningServiceFixture is a tenant with a small graph: checkout depends on the orders database.
type operationalLearningServiceFixture struct {
	s         *OperationalLearningServiceSuite
	tdb       rez.Database
	clock     *test.Clock
	service   *OperationalLearningService
	graph     *knowledgeGraphFixture
	checkout  uuid.UUID
	orders    uuid.UUID
	billing   uuid.UUID
	dependsOn uuid.UUID
	ordersRef rez.KnowledgeEntityRef
}

func (s *OperationalLearningServiceSuite) newOperationalLearningServiceFixture(ctx context.Context, tdb rez.Database) *operationalLearningServiceFixture {
	clock := test.NewClock(time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC))
	graph := s.newKnowledgeGraphFixture(ctx, tdb)
	checkout := graph.entity(kne.CategoryContainer, "service", "kubernetes", "checkout-api")
	orders := graph.entity(kne.CategoryContainer, "database", "kubernetes", "orders-db")
	billing := graph.entity(kne.CategoryContainer, "service", "kubernetes", "billing-api")
	dependsOn := graph.relationship(knr.PredicateDependsOn, checkout, orders)
	graph.record(ctx, clock.Now(),
		graph.observeEntity(checkout, "checkout-api"),
		graph.observeEntity(orders, "orders-db"),
		graph.observeEntity(billing, "billing-api"),
		graph.observeRelationship(dependsOn))
	return &operationalLearningServiceFixture{
		s:         s,
		tdb:       tdb,
		clock:     clock,
		service:   NewOperationalLearningService(tdb, clock, &KnowledgeGraphQueryService{db: tdb}),
		graph:     graph,
		checkout:  graph.entityID(ctx, checkout),
		orders:    graph.entityID(ctx, orders),
		billing:   graph.entityID(ctx, billing),
		dependsOn: graph.relationshipID(ctx, dependsOn),
		ordersRef: orders,
	}
}

// recalledIDs recalls operational memory and returns the IDs of the recalled learnings, in order.
func (f *operationalLearningServiceFixture) recalledIDs(ctx context.Context, params rez.RecallOperationalMemoryParams) []uuid.UUID {
	recalled, recallErr := f.service.RecallOperationalMemory(ctx, params)
	f.s.Require().NoError(recallErr)
	ids := make([]uuid.UUID, len(recalled.Learnings))
	for index, item := range recalled.Learnings {
		ids[index] = item.Learning.ID
	}
	return ids
}

func (f *operationalLearningServiceFixture) memberContext(ctx context.Context, name string) (context.Context, uuid.UUID) {
	createUser := f.tdb.Client(ctx).User.Create().
		SetEmail(uuid.NewString() + "@example.com").
		SetName(name)
	user, userErr := createUser.Save(ctx)
	f.s.Require().NoError(userErr)
	session := &ent.UserAuthSession{UserID: user.ID, TenantID: user.TenantID, ExpiresAt: time.Now().Add(time.Hour)}
	return execution.NewUserContext(ctx, session), user.ID
}

// observationEvent records a normalized event a learning's evidence can name.
func (f *operationalLearningServiceFixture) observationEvent(ctx context.Context) uuid.UUID {
	at := f.clock.Now()
	createEvent := f.tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("tests").
		SetProviderResourceRef(uuid.NewString()).
		SetProviderEventSource("tests").
		SetProviderEventRef(uuid.NewString()).
		SetKind("test").
		SetOccurredAt(at).
		SetLastOccurredAt(at).
		SetReceivedAt(at).
		SetAttributes([]byte(`{}`))
	event, eventErr := createEvent.Save(ctx)
	f.s.Require().NoError(eventErr)
	return event.ID
}

func (f *operationalLearningServiceFixture) inferredLearning(ctx context.Context, body string, content rez.OperationalLearningContent) *ent.OperationalLearning {
	eventID := f.observationEvent(ctx)
	content.Body = body
	if content.Kind == "" {
		content.Kind = ol.KindFailurePattern
	}
	params := rez.CreateOperationalLearningParams{
		OperationalLearningContent: content,
		Origin:                     ol.OriginInferred,
		Evidence:                   []rez.OperationalLearningEvidenceRef{{ObservationKey: "event:" + eventID.String(), NormalizedEventID: &eventID}},
	}
	learning, createErr := f.service.CreateOperationalLearning(ctx, params)
	f.s.Require().NoError(createErr)
	return learning
}

func (s *OperationalLearningServiceSuite) entitySubject(id uuid.UUID) []rez.OperationalLearningSubjectRef {
	return []rez.OperationalLearningSubjectRef{{EntityID: &id}}
}

func (s *OperationalLearningServiceSuite) TestCreateNeedsEvidenceOrAnAuthor() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newOperationalLearningServiceFixture(ctx, tdb)
	content := rez.OperationalLearningContent{
		Kind:     ol.KindCaveat,
		Body:     "Checkout retries orders writes three times before failing.",
		Subjects: s.entitySubject(f.checkout),
	}

	noEvidence := rez.CreateOperationalLearningParams{OperationalLearningContent: content, Origin: ol.OriginInferred}
	_, noEvidenceErr := f.service.CreateOperationalLearning(ctx, noEvidence)
	s.ErrorIs(noEvidenceErr, errs.ErrInvalidInput, "an inferred learning needs evidence")

	eventID := f.observationEvent(ctx)
	repeated := rez.OperationalLearningEvidenceRef{ObservationKey: "event:" + eventID.String(), NormalizedEventID: &eventID}
	withEvidence := rez.CreateOperationalLearningParams{
		OperationalLearningContent: content,
		Origin:                     ol.OriginInferred,
		Evidence:                   []rez.OperationalLearningEvidenceRef{repeated, repeated},
	}
	inferred, inferredErr := f.service.CreateOperationalLearning(ctx, withEvidence)
	s.Require().NoError(inferredErr)
	s.Equal(ol.OriginInferred, inferred.Origin)
	s.Nil(inferred.ConfirmedAt, "an automatic learning starts unconfirmed")
	s.Nil(inferred.AuthorUserID)
	s.Len(inferred.Edges.Evidence, 1, "an observation counts once")
	s.Equal(1, inferred.CorroborationCount)
	queryEvent := f.tdb.Client(ctx).NormalizedEvent.Query().
		Where(ne.Kind("knowledge_learning"), ne.ProviderResourceRef(inferred.ID.String()))
	eventCount, eventErr := queryEvent.Count(ctx)
	s.Require().NoError(eventErr)
	s.Equal(1, eventCount, "creating a learning records its event")

	humanParams := rez.CreateOperationalLearningParams{OperationalLearningContent: content, Origin: ol.OriginHuman}
	_, tenantErr := f.service.CreateOperationalLearning(ctx, humanParams)
	s.ErrorIs(tenantErr, errs.ErrForbidden, "only a person writes a human learning")

	memberCtx, memberID := f.memberContext(ctx, "Member")
	human, humanErr := f.service.CreateOperationalLearning(memberCtx, humanParams)
	s.Require().NoError(humanErr)
	s.Equal(memberID, *human.AuthorUserID)
	s.Require().NotNil(human.ConfirmedAt, "the author endorses a human learning")
	s.Equal(memberID, *human.ConfirmedByUserID)

	unscoped := humanParams
	unscoped.Subjects = nil
	_, unscopedErr := f.service.CreateOperationalLearning(memberCtx, unscoped)
	s.ErrorIs(unscopedErr, errs.ErrInvalidInput, "a learning is about something")
}

func (s *OperationalLearningServiceSuite) TestConfirmSupersedeAndRetire() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newOperationalLearningServiceFixture(ctx, tdb)
	learning := f.inferredLearning(ctx, "Orders writes time out when the connection pool is exhausted.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.orders)})
	firstCtx, firstID := f.memberContext(ctx, "First")
	secondCtx, secondID := f.memberContext(ctx, "Second")

	confirmed, confirmErr := f.service.ConfirmOperationalLearning(firstCtx, learning.ID)
	s.Require().NoError(confirmErr)
	s.Equal(ol.OriginInferred, confirmed.Origin, "confirming keeps the origin")
	s.Equal(firstID, *confirmed.ConfirmedByUserID)
	firstConfirmedAt := *confirmed.ConfirmedAt

	// Contradicting evidence disputes it; a member confirming again ends the dispute and refreshes the
	// confirmation.
	f.clock.Advance(time.Hour)
	disputeAt := f.clock.Now()
	markDisputed := f.tdb.Client(ctx).OperationalLearning.UpdateOneID(learning.ID).
		SetDisputedAt(disputeAt)
	s.Require().NoError(markDisputed.Exec(ctx))
	disputed, getErr := f.service.GetOperationalLearning(ctx, learning.ID)
	s.Require().NoError(getErr)
	s.Equal(firstConfirmedAt, *disputed.ConfirmedAt, "a dispute keeps the confirmation")
	s.Equal(firstID, *disputed.ConfirmedByUserID)

	f.clock.Advance(time.Hour)
	reconfirmed, reconfirmErr := f.service.ConfirmOperationalLearning(secondCtx, learning.ID)
	s.Require().NoError(reconfirmErr)
	s.Nil(reconfirmed.DisputedAt, "confirming ends the dispute")
	s.Equal(secondID, *reconfirmed.ConfirmedByUserID)
	s.True(reconfirmed.ConfirmedAt.After(firstConfirmedAt))

	_, agentErr := f.service.ConfirmOperationalLearning(ctx, learning.ID)
	s.ErrorIs(agentErr, errs.ErrForbidden, "only a person confirms")

	edit := rez.SupersedeOperationalLearningParams{
		ID: learning.ID,
		Content: rez.OperationalLearningContent{
			Kind:     ol.KindFailurePattern,
			Body:     "Orders writes time out once the pool's 20 connections are in use.",
			Subjects: s.entitySubject(f.orders),
		},
	}
	s.Require().NoError(markDisputed.Exec(ctx))
	replacement, supersedeErr := f.service.SupersedeOperationalLearning(firstCtx, edit)
	s.Require().NoError(supersedeErr)
	s.Equal(ol.OriginHuman, replacement.Origin)
	s.Equal(firstID, *replacement.ConfirmedByUserID, "the editor endorses their own text, not the earlier confirmation")
	old, oldErr := f.service.GetOperationalLearning(ctx, learning.ID)
	s.Require().NoError(oldErr)
	s.Equal(ol.StatusSuperseded, old.Status)
	s.Equal(replacement.ID, *old.SupersededByID)
	s.Equal(learning.Body, old.Body, "the superseded learning keeps its text")
	s.Nil(old.DisputedAt, "superseding ends the dispute")
	s.Equal(secondID, *old.ConfirmedByUserID, "the superseded learning keeps its confirmation")
	s.Len(old.Edges.Evidence, 1, "the superseded learning keeps its evidence")

	_, confirmOldErr := f.service.ConfirmOperationalLearning(secondCtx, learning.ID)
	s.ErrorIs(confirmOldErr, errs.ErrConflict, "only an active learning is confirmed")
	_, supersedeOldErr := f.service.SupersedeOperationalLearning(secondCtx, edit)
	s.ErrorIs(supersedeOldErr, errs.ErrConflict, "a learning is superseded once")

	disputeReplacement := f.tdb.Client(ctx).OperationalLearning.UpdateOneID(replacement.ID).
		SetDisputedAt(f.clock.Now())
	s.Require().NoError(disputeReplacement.Exec(ctx))
	retired, retireErr := f.service.RetireOperationalLearning(secondCtx, rez.RetireOperationalLearningParams{ID: replacement.ID, Reason: "The pool was replaced."})
	s.Require().NoError(retireErr)
	s.Nil(retired.DisputedAt, "retiring ends the dispute")
	s.Equal(ol.StatusRetired, retired.Status)
	s.Equal(secondID, *retired.RetiredByUserID)
	s.Equal("The pool was replaced.", *retired.RetiredReason)
	_, retireAgainErr := f.service.RetireOperationalLearning(secondCtx, rez.RetireOperationalLearningParams{ID: replacement.ID})
	s.ErrorIs(retireAgainErr, errs.ErrConflict)
}

func (s *OperationalLearningServiceSuite) TestRecallMatchesTheScope() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newOperationalLearningServiceFixture(ctx, tdb)
	production := s.ProductionEnvironmentID(ctx, f.tdb)
	createStaging := f.tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModePassive)
	staging, stagingErr := createStaging.Save(ctx)
	s.Require().NoError(stagingErr)

	createPlaybook := f.tdb.Client(ctx).Playbook.Create().
		SetTitle("Drain the orders pool").
		SetContent([]byte("{}"))
	runbook, playbookErr := createPlaybook.Save(ctx)
	s.Require().NoError(playbookErr)
	hazards, hazardsErr := NewSystemHazardService(f.tdb, f.graph.ingestion)
	s.Require().NoError(hazardsErr)
	hazard, hazardErr := hazards.CreateSystemHazard(ctx, rez.CreateSystemHazardParams{Title: "Orders pool exhaustion"})
	s.Require().NoError(hazardErr)

	onCheckout := f.inferredLearning(ctx, "Checkout sheds load when its queue passes 500 requests.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.checkout)})
	onOrders := f.inferredLearning(ctx, "Drain the orders pool before failing over the database.", rez.OperationalLearningContent{
		Kind:       ol.KindProcedure,
		PlaybookID: &runbook.ID,
		Subjects:   []rez.OperationalLearningSubjectRef{{EntityID: &f.orders}, {EntityID: hazard.KnowledgeEntityID}},
	})
	onDependency := f.inferredLearning(ctx, "Checkout's orders calls have a two second budget.", rez.OperationalLearningContent{
		Subjects: []rez.OperationalLearningSubjectRef{{RelationshipID: &f.dependsOn}},
	})
	inStaging := f.inferredLearning(ctx, "Staging checkout has no orders replica.", rez.OperationalLearningContent{
		EnvironmentID: &staging.ID,
		Subjects:      s.entitySubject(f.checkout),
	})
	inProduction := f.inferredLearning(ctx, "Production checkout pages the payments team.", rez.OperationalLearningContent{
		EnvironmentID: &production,
		Subjects:      s.entitySubject(f.checkout),
	})
	onBilling := f.inferredLearning(ctx, "Billing invoices are generated hourly.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.billing)})
	retired := f.inferredLearning(ctx, "Checkout used to read from the legacy cache.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.checkout)})
	memberCtx, _ := f.memberContext(ctx, "Member")
	_, retireErr := f.service.RetireOperationalLearning(memberCtx, rez.RetireOperationalLearningParams{ID: retired.ID})
	s.Require().NoError(retireErr)

	recall := func(params rez.RecallOperationalMemoryParams) []uuid.UUID {
		return f.recalledIDs(ctx, params)
	}

	s.ElementsMatch([]uuid.UUID{onCheckout.ID, inStaging.ID, inProduction.ID},
		recall(rez.RecallOperationalMemoryParams{EntityIDs: []uuid.UUID{f.checkout}}),
		"an entity recalls its own active learnings, not retired ones")

	withDependencies := recall(rez.RecallOperationalMemoryParams{EntityIDs: []uuid.UUID{f.checkout}, IncludeDependencies: true, EnvironmentID: &production})
	s.Equal([]uuid.UUID{inProduction.ID}, withDependencies[:1], "the exact environment ranks first")
	s.ElementsMatch([]uuid.UUID{inProduction.ID, onCheckout.ID}, withDependencies[:2], "direct matches rank ahead of dependencies")
	s.ElementsMatch([]uuid.UUID{inProduction.ID, onCheckout.ID, onOrders.ID}, withDependencies, "another environment's learning is left out")

	s.ElementsMatch([]uuid.UUID{onOrders.ID}, recall(rez.RecallOperationalMemoryParams{EntityIDs: []uuid.UUID{f.orders}, IncludeDependencies: true}),
		"dependencies follow the dependency's direction: orders does not depend on checkout")

	s.Equal([]uuid.UUID{onDependency.ID}, recall(rez.RecallOperationalMemoryParams{RelationshipIDs: []uuid.UUID{f.dependsOn}}))

	s.Equal([]uuid.UUID{onBilling.ID}, recall(rez.RecallOperationalMemoryParams{Query: "invoices"}))
	s.Equal([]uuid.UUID{onCheckout.ID}, recall(rez.RecallOperationalMemoryParams{EntityIDs: []uuid.UUID{f.checkout}, Query: "shedding load"}),
		"a query narrows a scope")

	withLinks, linksErr := f.service.RecallOperationalMemory(ctx, rez.RecallOperationalMemoryParams{EntityIDs: []uuid.UUID{f.orders}})
	s.Require().NoError(linksErr)
	s.Require().Len(withLinks.Learnings, 1)
	linked := withLinks.Learnings[0]
	s.Equal(runbook.ID, linked.Learning.Edges.Playbook.ID)
	s.Equal("Drain the orders pool", linked.Learning.Edges.Playbook.Title)
	s.Require().Len(linked.Hazards, 1)
	s.Equal(hazard.ID, linked.Hazards[0].ID)
	s.Len(linked.Learning.Edges.Evidence, 1, "recall returns the learning's evidence")

	_, emptyErr := f.service.RecallOperationalMemory(ctx, rez.RecallOperationalMemoryParams{})
	s.ErrorIs(emptyErr, errs.ErrInvalidInput)
}

func (s *OperationalLearningServiceSuite) TestRecallFollowsMergeRedirects() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newOperationalLearningServiceFixture(ctx, tdb)
	onCheckout := f.inferredLearning(ctx, "Checkout sheds load when its queue passes 500 requests.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.checkout)})

	// A caller holding an ID from before a merge names the entity merged away into checkout.
	legacyCheckout := f.graph.entity(kne.CategoryContainer, "service", "kubernetes", "checkout-legacy")
	f.graph.record(ctx, f.clock.Now(), f.graph.observeEntity(legacyCheckout, "checkout-legacy"))
	legacyCheckoutID := f.graph.entityID(ctx, legacyCheckout)
	client := f.tdb.Client(ctx)
	s.Require().NoError(client.KnowledgeEntity.UpdateOneID(legacyCheckoutID).SetMergedIntoID(f.checkout).Exec(ctx))

	params := rez.RecallOperationalMemoryParams{EntityIDs: []uuid.UUID{legacyCheckoutID}}
	s.ElementsMatch([]uuid.UUID{onCheckout.ID}, f.recalledIDs(ctx, params))

	missing, missingErr := f.service.RecallOperationalMemory(ctx, rez.RecallOperationalMemoryParams{EntityIDs: []uuid.UUID{uuid.New()}})
	s.Require().NoError(missingErr, "an entity the tenant cannot read recalls nothing")
	s.Empty(missing.Learnings)
}

func (s *OperationalLearningServiceSuite) TestRecallHidesLearningsWhileTheirSubjectIsWithdrawn() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newOperationalLearningServiceFixture(ctx, tdb)
	onOrders := f.inferredLearning(ctx, "Orders failovers take five minutes.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.orders)})
	recallOrders := func() []uuid.UUID {
		return f.recalledIDs(ctx, rez.RecallOperationalMemoryParams{Query: "failovers"})
	}
	s.Equal([]uuid.UUID{onOrders.ID}, recallOrders())

	withdrawOrders := f.graph.observeEntity(f.ordersRef, "orders-db")
	withdrawOrders.Kind = ke.KindDeleted
	f.graph.record(ctx, f.clock.Now(), withdrawOrders)
	s.Empty(recallOrders(), "a withdrawn subject hides its learnings")

	f.clock.Advance(time.Hour)
	f.graph.record(ctx, f.clock.Now(), f.graph.observeEntity(f.ordersRef, "orders-db"))
	s.Equal([]uuid.UUID{onOrders.ID}, recallOrders(), "a restored subject's learnings return")
}

// contradict records a contradiction of the learning as an extraction run does: it disputes an undisputed
// learning, then asks for its review.
func (f *operationalLearningServiceFixture) contradict(ctx context.Context, learning *ent.OperationalLearning, proposedBody string) {
	client := f.tdb.Client(ctx)
	now := f.clock.Now()
	createRun := client.LearningExtractionRun.Create().
		SetSourceKind(ler.SourceKindSituation).
		SetSourceID(uuid.New()).
		SetEvidenceWatermark(now).
		SetObservationKey("situation:" + uuid.NewString())
	run, runErr := createRun.Save(ctx)
	f.s.Require().NoError(runErr)
	createContradiction := client.LearningContradiction.Create().
		SetOperationalLearningID(learning.ID).
		SetExtractionRunID(run.ID).
		SetObservationKeys([]string{run.ObservationKey}).
		SetRationale("The outcome contradicts it.").
		SetCreatedAt(now)
	if proposedBody != "" {
		createContradiction.SetProposedBody(proposedBody)
	}
	f.s.Require().NoError(createContradiction.Exec(ctx))
	dispute := client.OperationalLearning.Update().
		Where(ol.ID(learning.ID), ol.DisputedAtIsNil()).
		SetDisputedAt(now)
	f.s.Require().NoError(dispute.Exec(ctx))
	f.s.Require().NoError(f.service.ReviewContradictedLearning(ctx, learning.ID))
}

func (f *operationalLearningServiceFixture) reviewItems(ctx context.Context, learningID uuid.UUID) []*ent.ReviewItem {
	queryItems := f.tdb.Client(ctx).ReviewItem.Query().
		Where(ri.OperationalLearningID(learningID)).
		Order(ri.ByCreatedAt(), ri.ByID())
	return queryItems.AllX(ctx)
}

func (s *OperationalLearningServiceSuite) TestEveryContradictionSendsTheLearningToReview() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newOperationalLearningServiceFixture(ctx, tdb)
	learning := f.inferredLearning(ctx, "Orders retries succeed after a failover.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.orders)})

	f.contradict(ctx, learning, "")
	items := f.reviewItems(ctx, learning.ID)
	s.Require().Len(items, 1, "the first contradiction of an unconfirmed learning opens its review")
	s.Equal(ri.StatusPending, items[0].Status)

	f.clock.Advance(time.Minute)
	f.contradict(ctx, learning, "")
	again := f.reviewItems(ctx, learning.ID)
	s.Require().Len(again, 1, "further contradictions show in the same review")
	s.Equal(items[0].ID, again[0].ID)
}

func (s *OperationalLearningServiceSuite) TestResolvingAConflictRecordsTheDecision() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newOperationalLearningServiceFixture(ctx, tdb)
	memberCtx, memberID := f.memberContext(ctx, "Member")

	s.Run("a flag joins a review its contradictions opened", func() {
		learning := f.inferredLearning(ctx, "Orders vacuum runs nightly.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.orders)})
		_, confirmErr := f.service.ConfirmOperationalLearning(memberCtx, learning.ID)
		s.Require().NoError(confirmErr)
		f.contradict(ctx, learning, "")

		_, flagErr := f.service.FlagOperationalLearning(memberCtx, rez.FlagOperationalLearningParams{ID: learning.ID, Rationale: "It runs weekly."})
		s.Require().NoError(flagErr)
		items := f.reviewItems(ctx, learning.ID)
		s.Require().Len(items, 1)
		s.Equal(memberID, *items[0].FlaggedByUserID)
		s.Equal("It runs weekly.", *items[0].FlagRationale)
	})

	s.Run("confirming a contradicted confirmed learning keeps it", func() {
		learning := f.inferredLearning(ctx, "Orders failover takes two minutes.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.orders)})
		_, confirmErr := f.service.ConfirmOperationalLearning(memberCtx, learning.ID)
		s.Require().NoError(confirmErr)
		f.contradict(ctx, learning, "Orders failover takes five minutes.")
		s.Require().Len(f.reviewItems(ctx, learning.ID), 1, "a confirmed learning goes to review on its first contradiction")

		kept, keepErr := f.service.ConfirmOperationalLearning(memberCtx, learning.ID)
		s.Require().NoError(keepErr)
		s.Nil(kept.DisputedAt)
		s.Empty(kept.Edges.ReviewItems, "no review is pending")
		items := f.reviewItems(ctx, learning.ID)
		s.Require().Len(items, 1)
		s.Equal(ri.StatusResolved, items[0].Status)
		s.Equal(&memberID, items[0].ResolvedByUserID)
		s.NotNil(items[0].ResolvedAt)
		s.Nil(items[0].ResolutionNote)

		f.contradict(ctx, kept, "")
		s.Len(f.reviewItems(ctx, learning.ID), 2, "a later contradiction opens a new review")
	})

	s.Run("accepting the proposal supersedes with the newest open contradiction's text", func() {
		learning := f.inferredLearning(ctx, "Checkout sheds load past 500 queued requests.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.checkout)})
		_, confirmErr := f.service.ConfirmOperationalLearning(memberCtx, learning.ID)
		s.Require().NoError(confirmErr)
		f.contradict(ctx, learning, "Checkout sheds load past 300 queued requests.")
		f.clock.Advance(time.Minute)
		f.contradict(ctx, learning, "Checkout sheds load past 200 queued requests.")

		shownFirst := rez.AcceptProposedOperationalLearningParams{ID: learning.ID, ExpectedBody: "Checkout sheds load past 300 queued requests."}
		_, staleErr := f.service.AcceptProposedOperationalLearning(memberCtx, shownFirst)
		s.ErrorIs(staleErr, errs.ErrConflict, "a member shown the earlier proposal does not accept the newer one")

		shown := rez.AcceptProposedOperationalLearningParams{ID: learning.ID, ExpectedBody: "Checkout sheds load past 200 queued requests."}
		replacement, acceptErr := f.service.AcceptProposedOperationalLearning(memberCtx, shown)
		s.Require().NoError(acceptErr)
		s.Equal("Checkout sheds load past 200 queued requests.", replacement.Body)
		s.Equal(memberID, *replacement.ConfirmedByUserID)
		s.Equal(learning.Kind, replacement.Kind)
		s.Require().Len(replacement.Edges.Subjects, 1, "the replacement keeps the scope")
		s.Equal(f.checkout, *replacement.Edges.Subjects[0].KnowledgeEntityID)
		items := f.reviewItems(ctx, learning.ID)
		s.Require().Len(items, 1)
		s.Equal(ri.StatusResolved, items[0].Status)
		s.Equal(&memberID, items[0].ResolvedByUserID)
	})

	s.Run("a flag goes to review at once and its proposal can be accepted", func() {
		learning := f.inferredLearning(ctx, "Billing exports run at midnight.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.billing)})
		_, noProposalErr := f.service.AcceptProposedOperationalLearning(memberCtx, rez.AcceptProposedOperationalLearningParams{ID: learning.ID})
		s.ErrorIs(noProposalErr, errs.ErrConflict, "nothing proposed a replacement")

		flagParams := rez.FlagOperationalLearningParams{ID: learning.ID, Rationale: "Exports moved to 2am.", ProposedBody: "Billing exports run at 2am."}
		flagged, flagErr := f.service.FlagOperationalLearning(memberCtx, flagParams)
		s.Require().NoError(flagErr)
		s.NotNil(flagged.DisputedAt)
		s.Require().Len(flagged.Edges.ReviewItems, 1)
		s.Equal(memberID, *flagged.Edges.ReviewItems[0].FlaggedByUserID)

		laterCtx, _ := f.memberContext(ctx, "Later")
		reflagged, reflagErr := f.service.FlagOperationalLearning(laterCtx, rez.FlagOperationalLearningParams{ID: learning.ID, Rationale: "Wrong.", ProposedBody: "Billing exports run at 3am."})
		s.Require().NoError(reflagErr)
		s.Require().Len(reflagged.Edges.ReviewItems, 1, "a learning already flagged is already waiting")
		kept := reflagged.Edges.ReviewItems[0]
		s.Equal(memberID, *kept.FlaggedByUserID, "the first flag stays")
		s.Equal("Billing exports run at 2am.", *kept.FlagProposedBody)

		shown := rez.AcceptProposedOperationalLearningParams{ID: learning.ID, ExpectedBody: "Billing exports run at 2am."}
		replacement, acceptErr := f.service.AcceptProposedOperationalLearning(memberCtx, shown)
		s.Require().NoError(acceptErr)
		s.Equal("Billing exports run at 2am.", replacement.Body)
	})

	s.Run("retiring resolves the review with its reason", func() {
		learning := f.inferredLearning(ctx, "Checkout reads from the legacy cache.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.checkout)})
		_, flagErr := f.service.FlagOperationalLearning(memberCtx, rez.FlagOperationalLearningParams{ID: learning.ID})
		s.Require().NoError(flagErr)

		_, retireErr := f.service.RetireOperationalLearning(memberCtx, rez.RetireOperationalLearningParams{ID: learning.ID, Reason: "The cache is gone."})
		s.Require().NoError(retireErr)
		items := f.reviewItems(ctx, learning.ID)
		s.Require().Len(items, 1)
		s.Equal(ri.StatusResolved, items[0].Status)
		s.Equal("The cache is gone.", *items[0].ResolutionNote)
	})

	s.Run("only a person flags", func() {
		learning := f.inferredLearning(ctx, "Orders backups run hourly.", rez.OperationalLearningContent{Subjects: s.entitySubject(f.orders)})
		_, flagErr := f.service.FlagOperationalLearning(ctx, rez.FlagOperationalLearningParams{ID: learning.ID})
		s.ErrorIs(flagErr, errs.ErrForbidden)
	})
}
