package eventprojection

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/rezible/rezible/ent"
	entuser "github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/pkg/projections"
)

func (f *projectionServiceFixture) createUserProjectionEvent(ctx context.Context, resourceRef string, attrs projections.UserEventAttributes) *ent.NormalizedEvent {
	r := f.s.Require()
	encoded, attrsErr := projections.EncodeAttributes(attrs)
	r.NoError(attrsErr)
	occurredAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	createEvent := f.tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("projection-tests").
		SetProviderResourceRef(resourceRef).
		SetProviderEventSource("users").
		SetProviderEventRef("user-event-" + uuid.NewString()).
		SetKind(projections.KindUser).
		SetOccurredAt(occurredAt).
		SetLastOccurredAt(occurredAt).
		SetReceivedAt(occurredAt).
		SetAttributes(encoded)
	ev, eventErr := createEvent.Save(ctx)
	r.NoError(eventErr)
	return ev
}

func (s *ProjectionServiceSuite) TestUserProjectionCreatesAndLinksKnowledgeEntity() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)

	projector := f.projectionService()

	attrs := projections.UserEventAttributes{
		Name:     "Projected User",
		Email:    "projected+" + uuid.NewString() + "@example.com",
		ChatId:   "U123",
		Timezone: "Australia/Sydney",
	}
	ev := f.createUserProjectionEvent(ctx, "user-1", attrs)

	r := s.Require()

	_, projErr := s.runProjection(ctx, projector, ev)
	r.NoError(projErr)

	findUser := tdb.Client(ctx).User.Query().
		Where(entuser.Email(attrs.Email))
	created, createdErr := findUser.Only(ctx)
	r.NoError(createdErr)
	r.NotNil(created.KnowledgeEntityID)
	r.Equal("Projected User", created.Name)
	r.Equal("U123", created.ChatID)
}

func (s *ProjectionServiceSuite) TestUserProjectionMatchesAliasesByEmail() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	projector := f.projectionService()
	email := "same-user+" + uuid.NewString() + "@example.com"
	initialUserCount, initialUserCountErr := tdb.Client(ctx).User.Query().Count(ctx)
	s.Require().NoError(initialUserCountErr)

	first := f.createUserProjectionEvent(ctx, "provider-user-1", projections.UserEventAttributes{
		Name:  "Alice",
		Email: email,
	})
	second := f.createUserProjectionEvent(ctx, "provider-user-2", projections.UserEventAttributes{
		Name:  "Alice Smith",
		Email: email,
	})

	_, firstErr := s.runProjection(ctx, projector, first)
	s.Require().NoError(firstErr)
	_, secondErr := s.runProjection(ctx, projector, second)
	s.Require().NoError(secondErr)

	knowledgeEntityCount, knowledgeEntityCountErr := tdb.Client(ctx).KnowledgeEntity.Query().Count(ctx)
	s.Require().NoError(knowledgeEntityCountErr)

	s.Equal(1, knowledgeEntityCount)
	knowledgeSubjectAliasCount, knowledgeSubjectAliasCountErr := tdb.Client(ctx).KnowledgeSubjectAlias.Query().Count(ctx)
	s.Require().NoError(knowledgeSubjectAliasCountErr)

	s.Equal(2, knowledgeSubjectAliasCount)
	userCount, userCountErr := tdb.Client(ctx).User.Query().Count(ctx)
	s.Require().NoError(userCountErr)

	s.Equal(initialUserCount+1, userCount)
}

func (s *ProjectionServiceSuite) TestUserProjectionReusesExistingEmailUser() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)

	r := s.Require()

	userId := uuid.New()
	email := "existing+" + uuid.NewString() + "@example.com"
	createUser := tdb.Client(ctx).User.Create().
		SetID(userId).
		SetEmail(email).
		SetName("Existing")
	r.NoError(createUser.Exec(ctx))

	projector := f.projectionService()

	attrs := projections.UserEventAttributes{
		Name:  "Existing Updated",
		Email: email,
	}
	ev := f.createUserProjectionEvent(ctx, "user-2", attrs)

	_, projErr := s.runProjection(ctx, projector, ev)
	r.NoError(projErr)

	queryUser := tdb.Client(ctx).User.Query().
		Where(entuser.Email(email))
	emailUser, lookupUserErr := queryUser.Only(ctx)
	r.NoError(lookupUserErr)
	r.Equal(userId, emailUser.ID)
	r.NotNil(emailUser.KnowledgeEntityID)
	r.Equal("Existing Updated", emailUser.Name)
}

func (s *ProjectionServiceSuite) TestUserProjectionFailsWhenKnowledgeLinkConflictsWithEmailOwner() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)

	r := s.Require()

	userRef := "user-3"
	firstAttrs := projections.UserEventAttributes{
		Name:  "Linked User",
		Email: "linked+" + uuid.NewString() + "@example.com",
	}
	first := f.createUserProjectionEvent(ctx, userRef, firstAttrs)

	projector := f.projectionService()

	_, projErr := s.runProjection(ctx, projector, first)
	r.NoError(projErr)

	conflictEmail := "conflict+" + uuid.NewString() + "@example.com"
	createUser := tdb.Client(ctx).User.Create().
		SetEmail(conflictEmail).
		SetName("Email Owner")
	r.NoError(createUser.Exec(ctx))

	secondAttrs := projections.UserEventAttributes{
		Name:  "Linked User",
		Email: conflictEmail,
	}
	second := f.createUserProjectionEvent(ctx, userRef, secondAttrs)
	evidenceBefore, queryEvidenceErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
	r.NoError(queryEvidenceErr)

	_, projConfErr := s.runProjection(ctx, projector, second)
	r.Error(projConfErr)

	evidenceAfter, queryEvidenceAfterErr := tdb.Client(ctx).KnowledgeEvidence.Query().Count(ctx)
	r.NoError(queryEvidenceAfterErr)
	r.Equal(evidenceBefore, evidenceAfter)
}
