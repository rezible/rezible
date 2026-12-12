package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	ol "github.com/rezible/rezible/ent/operationallearning"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type InboxServiceSuite struct {
	test.Suite
}

func TestInboxServiceSuite(t *testing.T) {
	suite.Run(t, &InboxServiceSuite{Suite: test.NewSuite()})
}

// inboxFixture is one organization with two members, where items wait for the first.
type inboxFixture struct {
	tdb    rez.Database
	ctx    context.Context
	member *ent.User
	other  *ent.User
}

func (s *InboxServiceSuite) newFixture() *inboxFixture {
	ctx, tdb := s.SetupTestDatabase()
	return &inboxFixture{
		tdb:    tdb,
		ctx:    ctx,
		member: s.createUser(ctx, tdb, "Member"),
		other:  s.createUser(ctx, tdb, "Other"),
	}
}

func (s *InboxServiceSuite) createUser(ctx context.Context, tdb rez.Database, name string) *ent.User {
	createUser := tdb.Client(ctx).User.Create().
		SetName(name).
		SetEmail(uuid.NewString() + "@example.com")
	return createUser.SaveX(ctx)
}

func (s *InboxServiceSuite) userContext(ctx context.Context, u *ent.User, role userauthsession.Role) context.Context {
	return execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: u.ID, TenantID: u.TenantID, Role: role})
}

func (s *InboxServiceSuite) createIncident(f *inboxFixture, number int, state incident.ResponseState, openedAt time.Time) *ent.Incident {
	createIncident := f.tdb.Client(f.ctx).Incident.Create().
		SetSystemAnalysis(f.tdb.Client(f.ctx).SystemAnalysis.Create().SaveX(f.ctx)).
		SetNumber(number).
		SetTitle("Incident " + uuid.NewString()).
		SetResponseState(state).
		SetOpenedAt(openedAt)
	return createIncident.SaveX(f.ctx)
}

func (s *InboxServiceSuite) assignRole(f *inboxFixture, inc *ent.Incident, u *ent.User, roleName string) {
	client := f.tdb.Client(f.ctx)
	role := client.IncidentRole.Create().SetName(roleName + " " + uuid.NewString()).SaveX(f.ctx)
	assign := client.IncidentRoleAssignment.Create().
		SetIncidentID(inc.ID).
		SetUserID(u.ID).
		SetRoleID(role.ID)
	assign.ExecX(f.ctx)
}

// requestReview has the owner, who declared the incident, ask the reviewer to review its retrospective.
func (s *InboxServiceSuite) requestReview(f *inboxFixture, inc *ent.Incident, owner, reviewer *ent.User) {
	setDeclarer := f.tdb.Client(f.ctx).Incident.UpdateOneID(inc.ID).SetDeclaredByID(owner.ID)
	s.Require().NoError(setDeclarer.Exec(f.ctx))
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().Insert(mock.Anything, mock.Anything, mock.Anything).Return(&rivertype.JobInsertResult{}, nil).Maybe()
	retros, retrosErr := NewRetrospectiveService(f.tdb, jobService)
	s.Require().NoError(retrosErr)
	ownerCtx := s.userContext(f.ctx, owner, userauthsession.RoleMember)
	retro, createErr := retros.CreateForIncident(ownerCtx, inc.ID)
	s.Require().NoError(createErr)
	_, requestErr := retros.RequestReview(ownerCtx, retro.ID, []uuid.UUID{reviewer.ID})
	s.Require().NoError(requestErr)
}

// proposeMatch observes two services with similar names, which Rezible proposes may be one service.
func (s *InboxServiceSuite) proposeMatch(ctx context.Context, tdb rez.Database, nameA, nameB string) *ent.KnowledgeProposal {
	ingestion, ingestionErr := NewKnowledgeGraphIngestionService(tdb, discardedObservationNotices{}, mergingChangePoints(tdb))
	s.Require().NoError(ingestionErr)
	for i, name := range []string{nameA, nameB} {
		now := time.Now().UTC()
		createEvent := tdb.Client(ctx).NormalizedEvent.Create().
			SetProvider("test").
			SetProviderNamespace("inbox-tests").
			SetProviderResourceRef("event:" + uuid.NewString()).
			SetProviderEventSource("inbox-tests").
			SetProviderEventRef("event-" + uuid.NewString()).
			SetKind("system_component").
			SetOccurredAt(now).
			SetLastOccurredAt(now).
			SetReceivedAt(now).
			SetAttributes([]byte(`{}`))
		event := createEvent.SaveX(ctx)
		ref := &rez.KnowledgeEntityRef{
			Category: kne.CategoryContainer,
			Kind:     "service",
			ProviderResourceRef: rez.ProviderResourceRef{
				Provider:          []string{"provider-a", "provider-b"}[i],
				ProviderNamespace: "installation-1",
				ResourceRef:       "service:" + name,
			},
			LinkingAttributes: projections.LinkingAttributes{
				projections.LinkingAttributeServiceName: projections.NormalizeString(name),
			},
		}
		evidence := rez.KnowledgeEvidenceRef{
			Authority:    schematypes.KnowledgeAuthorityDeclared,
			Kind:         ke.KindObserved,
			Assertion:    "entity_observed",
			EffectiveAt:  now,
			SubjectState: schematypes.KnowledgeGraphSubjectState{DisplayName: name},
			Subject:      rez.KnowledgeSubjectRef{Entity: ref},
		}
		s.Require().NoError(ingestion.IngestEvidence(ctx, event, evidence))
	}
	queryProposal := tdb.Client(ctx).KnowledgeProposal.Query().
		Where(kp.Or(kp.ValueA(nameB), kp.ValueB(nameB)))
	return queryProposal.OnlyX(ctx)
}

func (s *InboxServiceSuite) list(ctx context.Context, svc *InboxService, limit int) []*rez.InboxItem {
	items, listErr := svc.ListItems(ctx, limit)
	s.Require().NoError(listErr)
	return items
}

func inboxItemIDs(items []*rez.InboxItem) []uuid.UUID {
	ids := make([]uuid.UUID, len(items))
	for i, item := range items {
		switch item.Kind {
		case rez.InboxItemKindIncidentRole:
			ids[i] = item.Incident.ID
		case rez.InboxItemKindReview:
			ids[i] = item.Review.Edges.Retrospective.Edges.Incident.ID
		case rez.InboxItemKindCatalogueMatch:
			ids[i] = item.Proposal.ID
		case rez.InboxItemKindLearningConflict:
			ids[i] = item.ReviewItem.OperationalLearningID
		}
	}
	return ids
}

func (s *InboxServiceSuite) TestListsWhatWaitsForTheMember() {
	f := s.newFixture()
	now := time.Now()

	olderRole := s.createIncident(f, 1, incident.ResponseStateStarted, now.Add(-2*time.Hour))
	s.assignRole(f, olderRole, f.member, "Scribe")
	newerRole := s.createIncident(f, 2, incident.ResponseStateMitigated, now.Add(-time.Hour))
	s.assignRole(f, newerRole, f.member, "Commander")
	s.assignRole(f, newerRole, f.member, "Comms")
	resolvedRole := s.createIncident(f, 3, incident.ResponseStateResolved, now)
	s.assignRole(f, resolvedRole, f.member, "Commander")
	othersRole := s.createIncident(f, 4, incident.ResponseStateStarted, now)
	s.assignRole(f, othersRole, f.other, "Commander")

	reviewed := s.createIncident(f, 5, incident.ResponseStateResolved, now.Add(-3*time.Hour))
	s.requestReview(f, reviewed, f.other, f.member)
	reviewedByOther := s.createIncident(f, 6, incident.ResponseStateResolved, now.Add(-3*time.Hour))
	s.requestReview(f, reviewedByOther, f.member, f.other)

	match := s.proposeMatch(f.ctx, f.tdb, "checkout-api", "checkout")
	rejected := s.proposeMatch(f.ctx, f.tdb, "payments-api", "payments")
	f.tdb.Client(f.ctx).KnowledgeProposal.UpdateOne(rejected).SetStatus(kp.StatusRejected).ExecX(f.ctx)

	memberCtx := s.userContext(f.ctx, f.member, userauthsession.RoleMember)
	otherCtx := s.userContext(f.ctx, f.other, userauthsession.RoleMember)
	learnings := NewOperationalLearningService(f.tdb, test.NewClock(now), &KnowledgeGraphQueryService{db: f.tdb})
	checkout := f.tdb.Client(f.ctx).KnowledgeEntity.Query().FirstIDX(f.ctx)
	writeLearning := func(body string) *ent.OperationalLearning {
		params := rez.CreateOperationalLearningParams{
			Origin: ol.OriginHuman,
			OperationalLearningContent: rez.OperationalLearningContent{
				Kind:     ol.KindCaveat,
				Body:     body,
				Subjects: []rez.OperationalLearningSubjectRef{{EntityID: &checkout}},
			},
		}
		learning, createErr := learnings.CreateOperationalLearning(memberCtx, params)
		s.Require().NoError(createErr)
		return learning
	}
	flagged := writeLearning("Checkout's cache is warmed on deploy.")
	_, flagErr := learnings.FlagOperationalLearning(otherCtx, rez.FlagOperationalLearningParams{ID: flagged.ID, Rationale: "No longer warmed."})
	s.Require().NoError(flagErr)
	resolved := writeLearning("Checkout pages the payments team.")
	_, resolvedFlagErr := learnings.FlagOperationalLearning(otherCtx, rez.FlagOperationalLearningParams{ID: resolved.ID})
	s.Require().NoError(resolvedFlagErr)
	_, confirmErr := learnings.ConfirmOperationalLearning(memberCtx, resolved.ID)
	s.Require().NoError(confirmErr)
	writeLearning("Checkout retries twice.")

	svc, svcErr := NewInboxService(f.tdb)
	s.Require().NoError(svcErr)

	all := s.list(memberCtx, svc, 25)
	s.Equal([]uuid.UUID{newerRole.ID, olderRole.ID, reviewed.ID, flagged.ID, match.ID}, inboxItemIDs(all),
		"only the pending conflict is listed, before the catalogue matches")
	s.Len(all[0].Incident.Edges.RoleAssignments, 2, "the incident carries every role the member holds")
	conflict := all[3].ReviewItem
	s.Equal(f.other.ID, conflict.Edges.FlaggedBy.ID)
	s.Require().NotNil(conflict.Edges.Learning)
	s.Equal(checkout, *conflict.Edges.Learning.Edges.Subjects[0].KnowledgeEntityID)

	s.Run("the limit keeps the first items", func() {
		limited := s.list(memberCtx, svc, 3)
		s.Equal([]uuid.UUID{newerRole.ID, olderRole.ID, reviewed.ID}, inboxItemIDs(limited))
	})

	s.Run("the other member sees their own role and review, and the same match and conflict", func() {
		items := s.list(otherCtx, svc, 25)
		s.Equal([]uuid.UUID{othersRole.ID, reviewedByOther.ID, flagged.ID, match.ID}, inboxItemIDs(items))
	})

	s.Run("another organization's items are not listed", func() {
		otherOrgCtx, _ := s.NewIdentity(f.tdb, "Other organization")
		s.proposeMatch(otherOrgCtx, f.tdb, "search-api", "search")
		items := s.list(memberCtx, svc, 25)
		s.Len(items, 5)
	})
}
