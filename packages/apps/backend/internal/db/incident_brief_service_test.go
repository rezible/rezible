package db

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ic "github.com/rezible/rezible/ent/incidentchange"
	sit "github.com/rezible/rezible/ent/situation"
	"github.com/rezible/rezible/test/mocks"
)

func (s *SituationServiceSuite) TestIncidentBriefNamesTheChecksStillToMake() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	incidents, management, declare := s.newIncidents(ctx, tdb, h)
	declarerCtx, _ := s.declarer(ctx, tdb)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)}})
	declared := declare(situation.ID)

	briefs := mocks.NewMockSituationBriefService(s.T())
	briefs.EXPECT().
		GetSituationSummary(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, id uuid.UUID) (*rez.SituationSummary, error) {
			loaded, getErr := h.situations.GetSituation(ctx, sit.ID(id))
			return &rez.SituationSummary{Situation: loaded, Brief: &rez.SituationBrief{}}, getErr
		})
	outcomes := mocks.NewMockOutcomeVerificationService(s.T())
	outcomes.EXPECT().
		ListSituationOutcomes(mock.Anything, mock.Anything).
		Return(&rez.SituationOutcomes{}, nil)
	learnings := mocks.NewMockOperationalLearningService(s.T())
	service, serviceErr := NewIncidentBriefService(tdb, incidents, briefs, outcomes, &WatchService{db: tdb}, learnings)
	s.Require().NoError(serviceErr)

	proposal := s.changeProposal(ctx, tdb, h, 7, "Raise the checkout timeout")
	_, linkErr := incidents.SetIncidentChange(declarerCtx, declared.ID, rez.SetIncidentChangeParams{ChangeProposalID: &proposal.ID, Role: ic.RoleFix})
	s.Require().NoError(linkErr)

	brief, briefErr := service.GetIncidentBrief(ctx, declared.ID)
	s.Require().NoError(briefErr)
	s.Require().Len(brief.Situations, 1)
	s.Require().Len(brief.Changes, 1)
	s.Len(brief.NextChecks, 2, "ship the planned fix, and record what responders have done")
	s.True(s.checkNames(brief.NextChecks, "#7", proposal.Title), "a check names the planned fix: %v", brief.NextChecks)

	s.resolveIncident(declarerCtx, management, declared.ID)
	resolved, resolvedErr := service.GetIncidentBrief(ctx, declared.ID)
	s.Require().NoError(resolvedErr)
	s.Empty(resolved.NextChecks, "a resolved incident has nothing left to ship or record")
}

func (s *SituationServiceSuite) TestIncidentBriefOffersDeploymentsAroundTheSituationAndPrecedents() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newFixture(tdb)
	incidents, _, declare := s.newIncidents(ctx, tdb, h)
	situation := s.create(ctx, h, map[string][]uuid.UUID{"Checkout": {s.alertEpisode(ctx, tdb, h, "checkout-errors", 5)}})
	declared := declare(situation.ID)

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
			loaded, getErr := h.situations.GetSituation(ctx, sit.ID(id))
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
	service, serviceErr := NewIncidentBriefService(tdb, incidents, briefs, outcomes, &WatchService{db: tdb}, learnings)
	s.Require().NoError(serviceErr)

	brief, briefErr := service.GetIncidentBrief(ctx, declared.ID)
	s.Require().NoError(briefErr)
	reference := situation.Reference()
	s.True(s.checkNames(brief.NextChecks, "v2", reference), "the deployment after the situation opened: %v", brief.NextChecks)
	s.True(s.checkNames(brief.NextChecks, "v1", reference), "the deployment before the situation opened: %v", brief.NextChecks)
	s.False(s.checkNames(brief.NextChecks, "v0"), "a deployment to another segment is not the situation's running copy")
	s.Equal([]*ent.OperationalLearning{evidence, precedent}, brief.Learnings, "the situation's evidence first, then precedents, each once")
}

// checkNames reports whether one of the checks names every value.
func (s *SituationServiceSuite) checkNames(checks []string, values ...string) bool {
	return slices.ContainsFunc(checks, func(check string) bool {
		return !slices.ContainsFunc(values, func(value string) bool { return !strings.Contains(check, value) })
	})
}
