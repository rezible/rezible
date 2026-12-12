package db

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cprop "github.com/rezible/rezible/ent/changeproposal"
	ic "github.com/rezible/rezible/ent/incidentchange"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	sit "github.com/rezible/rezible/ent/situation"
	"github.com/rezible/rezible/internal/db/eventprojection"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type IncidentBriefServiceSuite struct {
	dbTestSuite
}

func TestIncidentBriefServiceSuite(t *testing.T) {
	suite.Run(t, &IncidentBriefServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

func (s *IncidentBriefServiceSuite) TestIncidentBriefNamesTheChecksStillToMake() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents := incs.details
	declarerCtx, _ := f.declarer(ctx)
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5)}})
	declared := incs.declare(ctx, situation.ID)

	briefs := mocks.NewMockSituationBriefService(s.T())
	briefs.EXPECT().
		GetSituationSummary(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, id uuid.UUID) (*rez.SituationSummary, error) {
			loaded, getErr := f.situations.GetSituation(ctx, sit.ID(id))
			return &rez.SituationSummary{Situation: loaded, Brief: &rez.SituationBrief{}}, getErr
		})
	outcomes := mocks.NewMockOutcomeVerificationService(s.T())
	outcomes.EXPECT().
		ListSituationOutcomes(mock.Anything, mock.Anything).
		Return(&rez.SituationOutcomes{}, nil)
	learnings := mocks.NewMockOperationalLearningService(s.T())
	service := NewIncidentBriefService(incidents, briefs, outcomes, &WatchService{db: tdb}, learnings)

	proposal := f.changeProposal(ctx, 7, "Raise the checkout timeout")
	_, linkErr := incidents.SetIncidentChange(declarerCtx, declared.ID, rez.SetIncidentChangeParams{ChangeProposalID: &proposal.ID, Role: ic.RoleFix})
	s.Require().NoError(linkErr)

	brief, briefErr := service.GetIncidentBrief(ctx, declared.ID)
	s.Require().NoError(briefErr)
	s.Require().Len(brief.Situations, 1)
	s.Require().Len(brief.Changes, 1)
	s.Len(brief.NextChecks, 2, "ship the planned fix, and record what responders have done")
	s.True(s.checkNames(brief.NextChecks, "#7", proposal.Title), "a check names the planned fix: %v", brief.NextChecks)

	incs.resolve(ctx, declared.ID)
	resolved, resolvedErr := service.GetIncidentBrief(ctx, declared.ID)
	s.Require().NoError(resolvedErr)
	s.Empty(resolved.NextChecks, "a resolved incident has nothing left to ship or record")
}

func (s *IncidentBriefServiceSuite) TestIncidentBriefOffersDeploymentsAroundTheSituationAndPrecedents() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationServiceFixture(ctx, tdb)
	incs := f.newIncidentsFixture(ctx)
	incidents := incs.details
	situation := f.create(ctx, map[string][]uuid.UUID{"Checkout": {f.alertEpisode(ctx, "checkout-errors", 5)}})
	declared := incs.declare(ctx, situation.ID)

	checkoutID := uuid.New()
	deployment := func(version string, afterOpened bool, relation rez.EnvironmentScopeRelation) rez.ServiceDeployment {
		point := rez.ChangePoint{ChangePoint: &ent.ChangePoint{ID: uuid.New()}}
		return rez.ServiceDeployment{Deployment: point, Relation: relation, Version: version, AfterOpened: afterOpened}
	}
	evidence := &ent.OperationalLearning{ID: uuid.New(), Body: "Checkout's pool saturates under retries."}
	precedent := &ent.OperationalLearning{ID: uuid.New(), Body: "Checkout's flag cache needs a flush after a rollout."}
	briefs := mocks.NewMockSituationBriefService(s.T())
	briefs.EXPECT().
		GetSituationSummary(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, id uuid.UUID) (*rez.SituationSummary, error) {
			loaded, getErr := f.situations.GetSituation(ctx, sit.ID(id))
			changes := rez.SituationBriefServiceChanges{
				ServiceEntityID: checkoutID,
				Deployments: []rez.ServiceDeployment{
					deployment("v2", true, rez.EnvironmentScopeMayOverlap),
					deployment("v1", false, rez.EnvironmentScopeSame),
					deployment("v0", false, rez.EnvironmentScopeOtherSegment),
				},
			}
			brief := &rez.SituationBrief{
				Services: []rez.BriefService{{Entity: &ent.KnowledgeEntity{ID: checkoutID}}},
				Changes:  rez.SituationBriefChanges{Services: []rez.SituationBriefServiceChanges{changes}},
			}
			summary := &rez.SituationSummary{Situation: loaded, Brief: brief, Learnings: []*ent.OperationalLearning{evidence}}
			return summary, getErr
		})
	outcomes := mocks.NewMockOutcomeVerificationService(s.T())
	outcomes.EXPECT().
		ListSituationOutcomes(mock.Anything, mock.Anything).
		Return(&rez.SituationOutcomes{}, nil)
	learnings := mocks.NewMockOperationalLearningService(s.T())
	learnings.EXPECT().
		RecallOperationalMemory(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.RecallOperationalMemoryParams) (*rez.OperationalMemoryRecall, error) {
			s.Equal([]uuid.UUID{checkoutID}, params.EntityIDs, "precedents are recalled for the situation's services")
			s.Equal(&situation.EnvironmentID, params.EnvironmentID, "in its environment")
			recalled := []rez.RecalledOperationalLearning{{Learning: evidence}, {Learning: precedent}}
			return &rez.OperationalMemoryRecall{Learnings: recalled}, nil
		})
	service := NewIncidentBriefService(incidents, briefs, outcomes, &WatchService{db: tdb}, learnings)

	brief, briefErr := service.GetIncidentBrief(ctx, declared.ID)
	s.Require().NoError(briefErr)
	reference := situation.Reference()
	s.True(s.checkNames(brief.NextChecks, "v2", reference), "the deployment after the situation opened: %v", brief.NextChecks)
	s.True(s.checkNames(brief.NextChecks, "v1", reference), "the deployment before the situation opened: %v", brief.NextChecks)
	s.False(s.checkNames(brief.NextChecks, "v0"), "a deployment to another segment is not the situation's running copy")
	s.Equal([]*ent.OperationalLearning{evidence, precedent}, brief.Learnings, "the situation's evidence first, then precedents, each once")
}

// changeProposal projects an open pull request to the checkout repository, as the event pipeline does.
func (f *situationServiceFixture) changeProposal(ctx context.Context, number int, title string) *ent.ChangeProposal {
	repositoryRef := "repository:" + projections.NormalizeRepositoryFullName("Acme/Checkout")
	attributes := projections.CodeChangeEventAttributes{
		Repository: projections.EntityObservation{
			Ref:         rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "situations", ResourceRef: repositoryRef},
			Category:    kne.CategoryCode,
			Kind:        knowledgegraph.EntityKindRepository,
			DisplayName: "Acme/Checkout",
		},
		DisplayName: title,
		Proposal: &projections.CodeChangeProposal{
			Kind:              projections.ProposalKindPullRequest,
			State:             projections.ProposalStateOpen,
			Number:            number,
			Title:             title,
			BaseRef:           "main",
			BaseSha:           "base",
			HeadRef:           "timeout",
			HeadSha:           "head",
			IntoDefaultBranch: true,
		},
	}
	encoded, encodeErr := json.Marshal(attributes)
	f.s.Require().NoError(encodeErr)
	createEvent := f.tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("situations").
		SetProviderResourceRef(fmt.Sprintf("change:%s:pr:%d", repositoryRef, number)).
		SetProviderEventSource("pull_request_state").
		SetProviderEventRef(uuid.NewString()).
		SetKind(projections.KindCodeChange).
		SetOccurredAt(f.clock.Now()).
		SetLastOccurredAt(f.clock.Now()).
		SetReceivedAt(f.clock.Now()).
		SetAttributes(encoded)
	event, eventErr := createEvent.Save(ctx)
	f.s.Require().NoError(eventErr)

	jobService := mocks.NewMockJobService(f.s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(&rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil).
		Maybe()
	knowledgeQuery, knowledgeQueryErr := NewKnowledgeGraphQueryService(f.tdb)
	f.s.Require().NoError(knowledgeQueryErr)
	proposals := NewChangeProposalService(f.tdb, f.clock, jobService)
	projection, projectionErr := eventprojection.NewProjectionService(f.tdb, f.knowledge, knowledgeQuery, nil, nil, f.alerts, nil, proposals)
	f.s.Require().NoError(projectionErr)
	projector, isProjected := projection.GetEventProjectorFunc(event)
	f.s.Require().True(isProjected)
	// The pipeline projects each event in a transaction.
	projectErr := f.tdb.WithTx(ctx, func(ctx context.Context, _ *ent.Client) error {
		_, projectorErr := projector(ctx, event)
		return projectorErr
	})
	f.s.Require().NoError(projectErr)

	proposal, queryErr := f.tdb.Client(ctx).ChangeProposal.Query().
		Where(cprop.Number(number)).
		Only(ctx)
	f.s.Require().NoError(queryErr)
	return proposal
}

// checkNames reports whether one of the checks names every value.
func (s *IncidentBriefServiceSuite) checkNames(checks []string, values ...string) bool {
	return slices.ContainsFunc(checks, func(check string) bool {
		return !slices.ContainsFunc(values, func(value string) bool { return !strings.Contains(check, value) })
	})
}
