package eventprojection

import (
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cprop "github.com/rezible/rezible/ent/changeproposal"
	cprev "github.com/rezible/rezible/ent/changeproposalrevision"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/projections"
)

func (s *ProjectionServiceSuite) TestCodeChangeProjection() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	openedAt := time.Date(2026, 10, 7, 13, 0, 0, 0, time.UTC)
	impacted := projections.EntityObservation{
		Ref:      rez.ProviderResourceRef{Provider: "test", ProviderNamespace: "projection-tests", ResourceRef: "service:checkout"},
		Category: kne.CategoryContainer, Kind: "service", DisplayName: "Checkout",
		Description: "Original description", Properties: map[string]any{"criticality": "high"},
	}
	topology := projections.SystemComponentEventAttributes{Category: impacted.Category, Kind: impacted.Kind, DisplayName: impacted.DisplayName, Description: impacted.Description, Properties: impacted.Properties}
	topologyEvent := f.createNormalizedEvent(ctx, projections.KindSystemComponent, impacted.Ref.ResourceRef, openedAt.Add(-time.Hour), topology)
	_, topologyErr := s.runProjection(ctx, service, topologyEvent)
	s.Require().NoError(topologyErr)
	impacted.Description = "Untrusted change description"
	impacted.Properties = map[string]any{"criticality": "low"}
	repository := s.githubRepositoryObservation("42", "Acme/Checkout", "acme/checkout")

	state := projections.CodeChangeProposal{
		Kind: projections.ProposalKindPullRequest, State: projections.ProposalStateOpen, Number: 7,
		Title: "Raise checkout timeout", Author: "octocat", BaseRef: "main", BaseSha: "base1", HeadRef: "timeout",
		HeadSha: "head1", IntoDefaultBranch: true, URL: "https://github.test/acme/checkout/pull/7",
		ChangedFiles: schematypes.ChangedFilesSummary{Files: []schematypes.ChangedFile{{Path: "api/timeout.go", Status: schematypes.ChangedFileModified}}, TotalFiles: 1},
	}
	project := func(at time.Time, state projections.CodeChangeProposal, impactedEntities ...projections.EntityObservation) *ent.NormalizedEvent {
		attributes := projections.CodeChangeEventAttributes{
			Repository: repository, DisplayName: state.Title, ImpactedEntities: impactedEntities, Proposal: &state,
		}
		event := f.createNormalizedEvent(ctx, projections.KindCodeChange, "change:42:pr:7", at, attributes)
		_, projectErr := s.runProjection(ctx, service, event)
		s.Require().NoError(projectErr)
		return event
	}
	proposal := func() *ent.ChangeProposal {
		row, queryErr := tdb.Client(ctx).ChangeProposal.Query().Only(ctx)
		s.Require().NoError(queryErr)
		return row
	}
	revisions := func() []*ent.ChangeProposalRevision {
		rows, queryErr := tdb.Client(ctx).ChangeProposalRevision.Query().
			Order(cprev.ByRecordedAt()).
			All(ctx)
		s.Require().NoError(queryErr)
		return rows
	}

	// The repository takes priority when the same alias appears in both roles.
	opened := project(openedAt, state, impacted, repository)
	_, reprojectErr := s.runProjection(ctx, service, opened)
	s.Require().NoError(reprojectErr)
	s.Equal(opened.ID, proposal().LatestEventID)
	s.Equal(cprop.StateOpen, proposal().State)
	s.Nil(proposal().MergeCommitSha)
	s.Require().Len(revisions(), 1, "projecting an event again records its revision once")
	cited := tdb.Client(ctx).KnowledgeEvidence.GetX(ctx, revisions()[0].RepositoryEvidenceID)
	s.Equal(projections.AssertionChangeRepository, cited.Assertion, "the revision cites its event's repository evidence")
	s.Equal(opened.ID, cited.EventID)
	s.Equal(state.ChangedFiles, revisions()[0].ChangedFilesSummary)
	services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
	s.Require().Len(services, 1)
	s.Equal("Original description", services[0].State.Description)
	s.Equal(map[string]any{"criticality": "high"}, services[0].State.Properties)
	repositories := f.entitiesOfKind(ctx, kne.CategoryCode, "repository")
	s.Require().Len(repositories, 1)
	s.Equal(repositories[0].ID, proposal().RepoEntityID)
	f.assertInvolvement(ctx, projections.AssertionChangeRepository, repositories[0].ID, 1)
	f.assertInvolvement(ctx, projections.AssertionChangeImpacted, services[0].ID, 1)

	// A force-push changes the head and the files; the first revision keeps its evidence.
	pushed := state
	pushed.HeadSha = "head2"
	project(openedAt.Add(time.Minute), pushed)
	// Editing the base branch keeps the head.
	rebased := pushed
	rebased.BaseRef, rebased.BaseSha, rebased.IntoDefaultBranch = "release", "base2", false
	project(openedAt.Add(2*time.Minute), rebased)
	recorded := revisions()
	s.Require().Len(recorded, 3)
	s.Equal(cited.ID, recorded[0].RepositoryEvidenceID, "an earlier revision keeps its evidence")
	s.NotEqual(cited.ID, recorded[1].RepositoryEvidenceID, "a later revision cites its own event's evidence")
	s.Equal([2]string{"base2", "head2"}, [2]string{recorded[2].BaseSha, recorded[2].HeadSha})
	s.Equal("release", proposal().BaseRef)

	// A state fetched earlier but projected later is not the proposal's state.
	closed := rebased
	closed.State = projections.ProposalStateClosed
	project(openedAt.Add(time.Minute+time.Second), closed)
	s.Equal(cprop.StateOpen, proposal().State, "an out-of-order state does not replace a later one")
	s.Len(revisions(), 3, "its revision was already recorded")

	// Reopened, then merged.
	merged := rebased
	merged.State, merged.MergeCommitSha = projections.ProposalStateMerged, "abc123"
	mergedAt := openedAt.Add(4 * time.Minute)
	merged.MergedAt = &mergedAt
	project(openedAt.Add(3*time.Minute), closed)
	s.Equal(cprop.StateClosed, proposal().State)
	mergedEvent := project(openedAt.Add(5*time.Minute), merged)
	s.Equal(mergedEvent.ID, proposal().LatestEventID)
	s.Equal(cprop.StateMerged, proposal().State)
	s.Equal("abc123", *proposal().MergeCommitSha)
	s.True(mergedAt.Equal(*proposal().MergedAt))
	s.Equal(&state.URL, proposal().ExternalURL)
	s.Len(revisions(), 3)

	push := projections.CodeChangeEventAttributes{Repository: repository, DisplayName: "refs/heads/main"}
	pushEvent := f.createNormalizedEvent(ctx, projections.KindCodeChange, "change:42:push:abc", openedAt.Add(6*time.Minute), push)
	_, pushErr := s.runProjection(ctx, service, pushEvent)
	s.Require().NoError(pushErr)
	s.Equal(1, tdb.Client(ctx).ChangeProposal.Query().CountX(ctx), "a push records no proposal")
	s.Zero(tdb.Client(ctx).ChangePoint.Query().CountX(ctx), "code changes record no change point")
	entities, entityErr := tdb.Client(ctx).KnowledgeEntity.Query().Count(ctx)
	s.Require().NoError(entityErr)
	s.Equal(2, entities, "changes create only involved entities")
}
