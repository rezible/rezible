package db

import (
	"context"
	"encoding/json"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	kela "github.com/rezible/rezible/ent/knowledgeentitylinkingattribute"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	kpd "github.com/rezible/rezible/ent/knowledgeproposaldecision"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/migrate"
	osce "github.com/rezible/rezible/ent/observationscopeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sae "github.com/rezible/rezible/ent/systemanalysisentity"
	sar "github.com/rezible/rezible/ent/systemanalysisrelationship"
	wch "github.com/rezible/rezible/ent/watch"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
)

func (f *knowledgeGraphIngestionServiceFixture) makeProposalService() *KnowledgeProposalService {
	aliases, aliasesErr := NewKnowledgeEntityAliasService(f.tdb, nil)
	f.s.Require().NoError(aliasesErr)
	service, serviceErr := NewKnowledgeProposalService(f.tdb, f.makeService(), aliases, nil)
	f.s.Require().NoError(serviceErr)
	return service
}

// confirmAsShown confirms the proposal as a member shown its merge impact just before.
func (s *dbTestSuite) confirmAsShown(ctx context.Context, service *KnowledgeProposalService, id uuid.UUID) (*rez.KnowledgeProposalWithValues, error) {
	shown, getErr := service.GetProposalWithValues(ctx, id)
	if getErr != nil {
		return nil, getErr
	}
	preview, previewErr := service.PreviewMerge(ctx, shown.Proposal)
	if previewErr != nil {
		return nil, previewErr
	}
	expected := ""
	if preview != nil {
		expected = preview.Fingerprint
	}
	return service.ConfirmProposal(ctx, id, expected)
}

// memberContext acts as a new member of the context's organization.
func (f *knowledgeGraphIngestionServiceFixture) memberContext(ctx context.Context) (context.Context, *ent.User) {
	createUser := f.tdb.Client(ctx).User.Create().
		SetEmail(uuid.NewString() + "@example.com").
		SetName("Member")
	user, userErr := createUser.Save(ctx)
	f.s.Require().NoError(userErr)

	session := &ent.UserAuthSession{
		UserID:    user.ID,
		TenantID:  user.TenantID,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	return execution.NewUserContext(ctx, session), user
}

// pendingCheckoutProposal observes `checkout-api` and then `checkout`, which proposes that they match.
func (f *knowledgeGraphIngestionServiceFixture) pendingCheckoutProposal(ctx context.Context) *ent.KnowledgeProposal {
	f.mustObserve(ctx, f.s.proposalServiceRef("provider-a", "service:checkout-api", "checkout-api"))
	f.mustObserve(ctx, f.s.proposalServiceRef("provider-b", "service:checkout", "checkout"))
	proposals := f.proposals(ctx)
	f.s.Require().Len(proposals, 1)
	return proposals[0]
}

// createProposal records a pending proposal fixture between two names, citing the evidence.
func (f *knowledgeGraphIngestionServiceFixture) createProposal(ctx context.Context, attribute, valueA, valueB string, evidenceID uuid.UUID) *ent.KnowledgeProposal {
	createProposal := f.tdb.Client(ctx).KnowledgeProposal.Create().
		SetCategory(kp.CategoryContainer).
		SetKind("service").
		SetAttribute(attribute).
		SetValueA(valueA).
		SetValueB(valueB).
		SetOrigin(kp.OriginNameSimilarity).
		SetRationale("A fixture.").
		SetEvidenceID(evidenceID)
	proposal, createErr := createProposal.Save(ctx)
	f.s.Require().NoError(createErr)
	return proposal
}

func (f *knowledgeGraphIngestionServiceFixture) proposalDecisions(ctx context.Context, proposalID uuid.UUID) []*ent.KnowledgeProposalDecision {
	queryDecisions := f.tdb.Client(ctx).KnowledgeProposalDecision.Query().
		Where(kpd.ProposalID(proposalID)).
		Order(kpd.ByCreatedAt(), kpd.ByID())
	return queryDecisions.AllX(ctx)
}

func (s *KnowledgeGraphIngestionServiceSuite) TestProposalDecisions() {
	s.Run("confirm from pending", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		proposal := f.pendingCheckoutProposal(ctx)
		memberCtx, member := f.memberContext(ctx)
		before := time.Now()

		confirmed, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), proposal.ID)

		s.Require().NoError(confirmErr)
		s.Equal(kp.StatusConfirmed, confirmed.Proposal.Status)
		s.Require().Len(confirmed.Proposal.Edges.Decisions, 1)
		decision := confirmed.Proposal.Edges.Decisions[0]
		s.Equal(kpd.StatusConfirmed, decision.Status)
		s.Equal(member.ID, decision.UserID)
		s.Equal(member.ID, decision.Edges.User.ID)
		s.Nil(decision.ImpliedByProposalID)
		s.WithinRange(decision.CreatedAt, before, time.Now())
	})

	s.Run("reject from pending, then confirm from rejected", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		proposal := f.pendingCheckoutProposal(ctx)
		memberCtx, member := f.memberContext(ctx)
		service := f.makeProposalService()

		rejected, rejectErr := service.RejectProposal(memberCtx, proposal.ID)
		s.Require().NoError(rejectErr)
		s.Equal(kp.StatusRejected, rejected.Proposal.Status)
		s.Equal(2, tdb.Client(ctx).KnowledgeEntity.Query().CountX(ctx))

		confirmed, confirmErr := s.confirmAsShown(memberCtx, service, proposal.ID)
		s.Require().NoError(confirmErr)
		s.Equal(kp.StatusConfirmed, confirmed.Proposal.Status)

		decisions := f.proposalDecisions(ctx, proposal.ID)
		s.Require().Len(decisions, 2)
		s.Equal(kpd.StatusRejected, decisions[0].Status)
		s.Equal(kpd.StatusConfirmed, decisions[1].Status)
		for _, decision := range decisions {
			s.Equal(member.ID, decision.UserID)
		}
	})

	s.Run("a confirmed proposal is final", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		proposal := f.pendingCheckoutProposal(ctx)
		memberCtx, _ := f.memberContext(ctx)
		service := f.makeProposalService()
		_, confirmErr := s.confirmAsShown(memberCtx, service, proposal.ID)
		s.Require().NoError(confirmErr)

		_, rejectErr := service.RejectProposal(memberCtx, proposal.ID)
		_, confirmAgainErr := s.confirmAsShown(memberCtx, service, proposal.ID)

		s.ErrorIs(rejectErr, errs.ErrConflict)
		s.ErrorIs(confirmAgainErr, errs.ErrConflict)
		s.Len(f.proposalDecisions(ctx, proposal.ID), 1)
	})

	s.Run("only a person decides", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		proposal := f.pendingCheckoutProposal(ctx)
		service := f.makeProposalService()

		_, systemErr := s.confirmAsShown(execution.NewSystemContext(ctx), service, proposal.ID)
		_, tenantErr := service.RejectProposal(ctx, proposal.ID)

		s.ErrorIs(systemErr, errs.ErrForbidden)
		s.ErrorIs(tenantErr, errs.ErrForbidden)
		s.Equal(kp.StatusPending, tdb.Client(ctx).KnowledgeProposal.GetX(ctx, proposal.ID).Status)
		s.Empty(f.proposalDecisions(ctx, proposal.ID))
	})
}

func (s *KnowledgeGraphIngestionServiceSuite) TestConfirmMergesEntities() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	graph := s.newKnowledgeGraphFixture(ctx, tdb)
	start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	serviceRef := func(provider, resource, name string) rez.KnowledgeEntityRef {
		ref := graph.entity(kne.CategoryContainer, "service", provider, resource)
		ref.LinkingAttributes = projections.LinkingAttributes{projections.LinkingAttributeServiceName: name}
		return ref
	}

	// `checkout-api` is named by two aliases and observed by an alert first; `checkout` comes later, observed
	// by the same alert.
	checkoutAPI := serviceRef("provider-a", "service:checkout-api", "checkout-api")
	checkoutAPIElsewhere := serviceRef("provider-c", "svc/checkout-api", "checkout-api")
	checkout := serviceRef("provider-b", "service:checkout", "checkout")
	alert := graph.entity(kne.CategorySignal, "alert", "provider-a", "alert:checkout-errors")
	observesCheckoutAPI := graph.relationship(knr.PredicateObserves, alert, checkoutAPI)
	observesCheckout := graph.relationship(knr.PredicateObserves, alert, checkout)
	graph.record(ctx, start,
		graph.observeEntity(checkoutAPI, "checkout-api"),
		graph.observeEntity(alert, "Checkout errors"),
		graph.observeRelationship(observesCheckoutAPI),
	)
	graph.record(ctx, start.Add(time.Minute), graph.observeEntity(checkoutAPIElsewhere, "checkout-api"))
	graph.record(ctx, start.Add(2*time.Minute),
		graph.observeEntity(checkout, "checkout"),
		graph.observeRelationship(observesCheckout),
	)
	survivorID := graph.entityID(ctx, checkoutAPI)
	otherID := graph.entityID(ctx, checkout)
	keptRelationshipID := graph.relationshipID(ctx, observesCheckoutAPI)
	foldedRelationshipID := graph.relationshipID(ctx, observesCheckout)
	proposals := f.proposals(ctx)
	s.Require().Len(proposals, 1)
	proposal := proposals[0]

	// An analysis holding both relationships and the other service.
	analysis := client.SystemAnalysis.Create().SaveX(ctx)
	for _, relationshipID := range []uuid.UUID{keptRelationshipID, foldedRelationshipID} {
		addRelationship := client.SystemAnalysisRelationship.Create().
			SetAnalysisID(analysis.ID).
			SetKnowledgeRelationshipID(relationshipID)
		addRelationship.ExecX(ctx)
	}
	addEntity := client.SystemAnalysisEntity.Create().
		SetAnalysisID(analysis.ID).
		SetKnowledgeEntityID(otherID)
	addEntity.ExecX(ctx)

	// Discussions on the analysis about the other service and the relationship that folds.
	user := client.User.Query().FirstX(ctx)
	createEntityThread := client.DiscussionThread.Create().
		SetUserID(user.ID).
		SetAnalysisID(analysis.ID).
		SetTargetKnowledgeEntityID(otherID)
	entityThread := createEntityThread.SaveX(ctx)
	createRelationshipThread := client.DiscussionThread.Create().
		SetUserID(user.ID).
		SetAnalysisID(analysis.ID).
		SetTargetKnowledgeRelationshipID(foldedRelationshipID)
	relationshipThread := createRelationshipThread.SaveX(ctx)

	// An observation about both services.
	createDefinition := client.AlertDefinition.Create().
		SetTitle("Checkout errors").
		SetResolutionTimeoutSeconds(0).
		SetMetadataObservedAt(start).
		SetMetadataEventRef("checkout-errors")
	definition := createDefinition.SaveX(ctx)
	createSource := client.ObservationSource.Create().
		SetAlertDefinitionID(definition.ID)
	createSource.ExecX(ctx)
	createEpisode := client.AlertEpisode.Create().
		SetAlertDefinitionID(definition.ID).
		SetEnvironmentID(s.ProductionEnvironmentID(ctx, tdb)).
		SetStartedAt(start)
	episode := createEpisode.SaveX(ctx)
	createScope := client.ObservationScope.Create().
		SetAlertEpisodeID(episode.ID).
		SetRevision(1).
		SetBroad(false)
	scope := createScope.SaveX(ctx)
	for _, entityID := range []uuid.UUID{survivorID, otherID} {
		addEntity := client.ObservationScopeEntity.Create().
			SetScopeID(scope.ID).
			SetKnowledgeEntityID(entityID)
		addEntity.ExecX(ctx)
	}

	// A provider read of the other service.
	providerRead := f.startProviderRead(ctx, otherID)

	// A watch definition scoped to the other service, and a standalone watch of it.
	createWatchDefinition := client.AutoWatchDefinition.Create().
		SetKnowledgeEntityID(otherID).
		SetTitle("Checkout error rate").
		SetCheck(schematypes.WatchCheckConfig{})
	watchDefinition := createWatchDefinition.SaveX(ctx)
	createWatch := client.Watch.Create().
		SetKnowledgeEntityID(otherID).
		SetStartsAt(start).
		SetEndsAt(start.Add(time.Hour)).
		SetMode(wch.ModeShadow).
		SetBaselineStart(start.Add(-time.Hour)).
		SetBaselineEnd(start).
		SetEvalStart(start).
		SetEvalEnd(start.Add(time.Hour)).
		SetCheck(schematypes.WatchCheckConfig{})
	watch := createWatch.SaveX(ctx)

	memberCtx, member := f.memberContext(ctx)
	_, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), proposal.ID)
	s.Require().NoError(confirmErr)

	s.Run("one service holds both names and every alias", func() {
		queryServices := client.KnowledgeEntity.Query().
			Where(kne.Kind("service"))
		services := queryServices.AllX(ctx)
		s.Require().Len(services, 1)
		s.Equal(survivorID, services[0].ID)
		s.Equal("checkout", services[0].State.DisplayName)
		s.Equal(start.Add(2*time.Minute), services[0].StateEffectiveAt.UTC())
		s.Equal(&survivorID, client.KnowledgeEntity.GetX(ent.IncludeMerged(ctx), otherID).MergedIntoID, "the other is left as a redirect")

		var survivorAliases []knowledgegraph.SubjectAlias
		for _, alias := range client.KnowledgeSubjectAlias.Query().Where(ksa.EntityID(survivorID)).AllX(ctx) {
			survivorAliases = append(survivorAliases, knowledgegraph.SubjectAlias{ID: alias.ID, Authority: alias.Authority, Record: aliasRecord(alias)})
		}
		s.Equal(knowledgegraph.MergeSubjectState(survivorAliases).State, services[0].State, "the survivor's state is a fresh merge of its aliases")

		queryNames := client.KnowledgeEntityLinkingAttribute.Query().
			Where(kela.EntityID(survivorID)).
			Order(kela.ByValue())
		names := queryNames.AllX(ctx)
		s.Require().Len(names, 2)
		s.Equal("checkout", names[0].Value)
		s.Equal("checkout-api", names[1].Value)

		queryAliases := client.KnowledgeSubjectAlias.Query().
			Where(ksa.EntityID(survivorID))
		aliases := queryAliases.AllX(ctx)
		s.Len(aliases, 3)
		for _, alias := range aliases {
			if alias.Provider == "provider-b" {
				s.Equal(&proposal.ID, alias.MergedByProposalID)
			} else {
				s.Nil(alias.MergedByProposalID)
			}
		}
	})

	s.Run("the duplicate relationship is folded with its aliases and analysis row", func() {
		queryRelationships := client.KnowledgeRelationship.Query().
			Where(knr.TargetEntityID(survivorID))
		relationships := queryRelationships.AllX(ctx)
		s.Require().Len(relationships, 1)
		s.Equal(keptRelationshipID, relationships[0].ID)
		folded := client.KnowledgeRelationship.GetX(ent.IncludeMerged(ctx), foldedRelationshipID)
		s.Equal(&keptRelationshipID, folded.MergedIntoID, "the duplicate is left as a redirect")
		s.Equal(otherID, folded.TargetEntityID, "with its endpoints as they were")

		queryRelationshipAliases := client.KnowledgeSubjectAlias.Query().
			Where(ksa.RelationshipID(keptRelationshipID))
		s.Equal(2, queryRelationshipAliases.CountX(ctx))

		queryAnalysisRelationships := client.SystemAnalysisRelationship.Query().
			Where(sar.AnalysisID(analysis.ID))
		analysisRelationships := queryAnalysisRelationships.AllX(ctx)
		s.Require().Len(analysisRelationships, 1)
		s.Equal(keptRelationshipID, analysisRelationships[0].KnowledgeRelationshipID)
	})

	s.Run("references to the other service name the survivor", func() {
		queryScopeEntities := client.ObservationScopeEntity.Query().
			Where(osce.ScopeID(scope.ID))
		s.Equal(survivorID, queryScopeEntities.OnlyX(ctx).KnowledgeEntityID)

		queryAnalysisEntities := client.SystemAnalysisEntity.Query().
			Where(sae.AnalysisID(analysis.ID))
		s.Equal(survivorID, queryAnalysisEntities.OnlyX(ctx).KnowledgeEntityID)

		s.Equal(&survivorID, client.ProviderRead.GetX(ctx, providerRead.ID).SubjectEntityID)
		s.Equal(&survivorID, client.AutoWatchDefinition.GetX(ctx, watchDefinition.ID).KnowledgeEntityID)
		s.Equal(&survivorID, client.Watch.GetX(ctx, watch.ID).KnowledgeEntityID)
	})

	s.Run("discussions follow the survivor and the kept relationship", func() {
		s.Equal(&survivorID, client.DiscussionThread.GetX(ctx, entityThread.ID).TargetKnowledgeEntityID)
		s.Equal(&keptRelationshipID, client.DiscussionThread.GetX(ctx, relationshipThread.ID).TargetKnowledgeRelationshipID)
	})

	s.Run("the cited evidence still resolves", func() {
		queryEvidence := client.KnowledgeEvidence.Query().
			Where(ke.ID(proposal.EvidenceID)).
			WithSubjectAlias()
		evidence := queryEvidence.OnlyX(ctx)
		s.Equal(survivorID, *evidence.Edges.SubjectAlias.EntityID)
	})

	s.Run("the moved source says which confirmed match brought it", func() {
		sourcesService, serviceErr := NewKnowledgeEntityAliasService(tdb, nil)
		s.Require().NoError(serviceErr)
		bySurvivor, listErr := sourcesService.ListEntityAliases(ctx, []uuid.UUID{survivorID})
		s.Require().NoError(listErr)

		s.Require().Len(bySurvivor[survivorID], 3)
		for _, source := range bySurvivor[survivorID] {
			merged := source.Alias.Edges.MergedByProposal
			if source.Alias.Provider != "provider-b" {
				s.Nil(merged)
				continue
			}
			s.Equal("checkout", source.Name)
			s.Require().NotNil(merged)
			s.Equal(proposal.ID, merged.ID)
			s.Require().Len(merged.Edges.Decisions, 1)
			s.Equal(member.ID, merged.Edges.Decisions[0].Edges.User.ID)
		}
	})

	s.Run("later events naming either name land on the survivor", func() {
		laterCheckout := serviceRef("provider-d", "service:checkout", "checkout")
		laterCheckoutAPI := serviceRef("provider-e", "service:checkout-api", "checkout-api")

		graph.record(ctx, start.Add(time.Hour), graph.observeEntity(laterCheckout, "checkout"))
		graph.record(ctx, start.Add(time.Hour), graph.observeEntity(laterCheckoutAPI, "checkout-api"))

		s.Equal(survivorID, graph.entityID(ctx, laterCheckout))
		s.Equal(survivorID, graph.entityID(ctx, laterCheckoutAPI))
	})
}

// startProviderRead records a provider read of the service by a running agent turn.
func (f *knowledgeGraphIngestionServiceFixture) startProviderRead(ctx context.Context, serviceID uuid.UUID) *ent.ProviderRead {
	client := f.tdb.Client(ctx)
	createSession := client.AgentSession.Create().
		SetAgentName("investigation").
		SetInput([]byte(`{}`))
	session := createSession.SaveX(ctx)
	createTurn := client.AgentTurn.Create().
		SetID(uuid.New()).
		SetAgentSessionID(session.ID).
		SetSequence(1).
		SetAttemptID(uuid.New()).
		SetRiverJobID(1).
		SetStatus(agentturn.StatusRunning)
	turn := createTurn.SaveX(ctx)

	params := rez.StartProviderReadParams{
		AgentTurnID:        turn.ID,
		AgentTurnAttemptID: *turn.AttemptID,
		ToolName:           "search_logs",
		SubjectEntityID:    &serviceID,
		IntegrationID:      f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID,
		Input:              json.RawMessage(`{}`),
	}
	read, _, startErr := NewProviderReadService(f.tdb, test.NewClock(time.Now())).StartProviderRead(ctx, params)
	f.s.Require().NoError(startErr)
	return read
}

func (s *KnowledgeGraphIngestionServiceSuite) TestMergeKeepsARelationshipBetweenTheTwo() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	graph := s.newKnowledgeGraphFixture(ctx, tdb)
	start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	checkoutAPI := graph.entity(kne.CategoryContainer, "service", "provider-a", "service:checkout-api")
	checkoutAPI.LinkingAttributes = projections.LinkingAttributes{projections.LinkingAttributeServiceName: "checkout-api"}
	checkout := graph.entity(kne.CategoryContainer, "service", "provider-b", "service:checkout")
	checkout.LinkingAttributes = projections.LinkingAttributes{projections.LinkingAttributeServiceName: "checkout"}
	calls := graph.relationship(knr.PredicateCalls, checkoutAPI, checkout)
	graph.record(ctx, start, graph.observeEntity(checkoutAPI, "checkout-api"))
	graph.record(ctx, start.Add(time.Minute),
		graph.observeEntity(checkout, "checkout"),
		graph.observeRelationship(calls),
	)
	survivorID := graph.entityID(ctx, checkoutAPI)
	callsID := graph.relationshipID(ctx, calls)
	proposals := f.proposals(ctx)
	s.Require().Len(proposals, 1)
	memberCtx, _ := f.memberContext(ctx)

	_, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), proposals[0].ID)

	s.Require().NoError(confirmErr)
	relationship := client.KnowledgeRelationship.GetX(ctx, callsID)
	s.Equal(survivorID, relationship.SourceEntityID)
	s.Equal(survivorID, relationship.TargetEntityID)
	s.Equal(callsID, graph.relationshipID(ctx, calls), "its alias still names it, so its evidence stays citable")
}

// TestMergeFoldsARelationshipIntoASelfLoop merges an entity with a relationship to itself and one from the survivor
// to it: both become one from the survivor to itself, so the later folds into the earlier, and keeps the survivor
// to the merged entity as its endpoints.
func (s *KnowledgeGraphIngestionServiceSuite) TestMergeFoldsARelationshipIntoASelfLoop() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	graph := s.newKnowledgeGraphFixture(ctx, tdb)
	start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	checkoutAPI := graph.entity(kne.CategoryContainer, "service", "provider-a", "service:checkout-api")
	checkoutAPI.LinkingAttributes = projections.LinkingAttributes{projections.LinkingAttributeServiceName: "checkout-api"}
	checkout := graph.entity(kne.CategoryContainer, "service", "provider-b", "service:checkout")
	checkout.LinkingAttributes = projections.LinkingAttributes{projections.LinkingAttributeServiceName: "checkout"}
	selfLoop := graph.relationship(knr.PredicateCalls, checkout, checkout)
	fromSurvivor := graph.relationship(knr.PredicateCalls, checkoutAPI, checkout)
	graph.record(ctx, start, graph.observeEntity(checkoutAPI, "checkout-api"))
	graph.record(ctx, start.Add(time.Minute),
		graph.observeEntity(checkout, "checkout"),
		graph.observeRelationship(selfLoop),
	)
	graph.record(ctx, start.Add(2*time.Minute), graph.observeRelationship(fromSurvivor))
	survivorID := graph.entityID(ctx, checkoutAPI)
	otherID := graph.entityID(ctx, checkout)
	selfLoopID := graph.relationshipID(ctx, selfLoop)
	fromSurvivorID := graph.relationshipID(ctx, fromSurvivor)
	proposals := f.proposals(ctx)
	s.Require().Len(proposals, 1)
	memberCtx, _ := f.memberContext(ctx)

	_, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), proposals[0].ID)

	s.Require().NoError(confirmErr)
	kept := client.KnowledgeRelationship.GetX(ctx, selfLoopID)
	s.Equal(survivorID, kept.SourceEntityID)
	s.Equal(survivorID, kept.TargetEntityID)
	s.Nil(kept.MergedIntoID)
	folded := client.KnowledgeRelationship.GetX(ent.IncludeMerged(ctx), fromSurvivorID)
	s.Equal(&selfLoopID, folded.MergedIntoID)
	s.Equal(survivorID, folded.SourceEntityID, "the folded relationship keeps its endpoints")
	s.Equal(otherID, folded.TargetEntityID, "the folded relationship keeps its endpoints")
}

// TestMergeRecomputesParents merges a container into the container that contains it, and that also contains the
// merged entity's child: the parent claim between them becomes a self-loop, which is never a parent, and the
// child's parent claim folds into the survivor's claim on it.
func (s *KnowledgeGraphIngestionServiceSuite) TestMergeRecomputesParents() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	graph := s.newKnowledgeGraphFixture(ctx, tdb)
	start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	checkoutAPI := graph.entity(kne.CategoryContainer, "service", "provider-a", "service:checkout-api")
	checkoutAPI.LinkingAttributes = projections.LinkingAttributes{projections.LinkingAttributeServiceName: "checkout-api"}
	checkout := graph.entity(kne.CategoryContainer, "service", "provider-b", "service:checkout")
	checkout.LinkingAttributes = projections.LinkingAttributes{projections.LinkingAttributeServiceName: "checkout"}
	orders := graph.entity(kne.CategoryComponent, "module", "provider-b", "module:orders")
	graph.record(ctx, start, graph.observeEntity(checkoutAPI, "checkout-api"))
	otherClaim := graph.relationship(knr.PredicateContains, checkout, orders)
	graph.record(ctx, start.Add(time.Minute),
		graph.observeEntity(checkout, "checkout"),
		graph.observeEntity(orders, "orders"),
		graph.observeRelationship(graph.relationship(knr.PredicateContains, checkoutAPI, checkout)),
		graph.observeRelationship(otherClaim),
	)
	// The survivor's own claim on the child is created later, so it ranks after the merged entity's.
	survivorClaim := graph.relationship(knr.PredicateContains, checkoutAPI, orders)
	graph.record(ctx, start.Add(2*time.Minute), graph.observeRelationship(survivorClaim))
	survivorID := graph.entityID(ctx, checkoutAPI)
	otherID := graph.entityID(ctx, checkout)
	ordersID := graph.entityID(ctx, orders)
	otherClaimID := graph.relationshipID(ctx, otherClaim)
	parentClaimOn := func(entityID uuid.UUID) []*ent.KnowledgeRelationship {
		return client.KnowledgeRelationship.Query().
			Where(knr.TargetEntityID(entityID), knr.IsParent(true)).
			AllX(ctx)
	}
	s.Require().Len(parentClaimOn(ordersID), 1)
	s.Require().Equal(otherID, parentClaimOn(ordersID)[0].SourceEntityID, "the merged entity's claim is chosen")
	s.Require().Len(parentClaimOn(otherID), 1)
	s.Require().Equal(survivorID, parentClaimOn(otherID)[0].SourceEntityID)
	f.assertPlacement(ctx)
	proposals := f.proposals(ctx)
	s.Require().Len(proposals, 1)
	memberCtx, _ := f.memberContext(ctx)

	_, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), proposals[0].ID)

	s.Require().NoError(confirmErr)
	f.assertPlacement(ctx)
	s.Empty(parentClaimOn(survivorID), "the self-loop is not a parent")
	ordersClaims := parentClaimOn(ordersID)
	s.Require().Len(ordersClaims, 1)
	s.Equal(survivorID, ordersClaims[0].SourceEntityID)
	s.Equal(graph.relationshipID(ctx, survivorClaim), ordersClaims[0].ID, "the folded claim's flag is on the claim it folded into")
	s.Equal(&ordersClaims[0].ID, client.KnowledgeRelationship.GetX(ent.IncludeMerged(ctx), otherClaimID).MergedIntoID, "the folded claim is left as a redirect")
	queries, queriesErr := NewKnowledgeGraphQueryService(tdb)
	s.Require().NoError(queriesErr)
	otherClaims, otherClaimsErr := queries.ListParentClaims(ctx, []uuid.UUID{ordersID})
	s.Require().NoError(otherClaimsErr)
	s.Empty(otherClaims, "the folded claim is not a parent candidate")

	later := start.Add(time.Hour)
	ref := graph.observeRelationship(graph.relationship(knr.PredicateContains, checkoutAPI, checkout))
	ref.EffectiveAt = later
	ingestion := f.makeService()
	ingester := NewProviderEventIngester(tdb, nil, &evidenceProjector{ingestion, []rez.KnowledgeEvidenceRef{ref}}, ingestion)
	event := f.createEvent(ctx, "self-contains-restated", later)
	s.Require().NoError(ingester.ProjectNormalizedEvent(ctx, event.ID, false))
	relationshipID := graph.relationshipID(ctx, *ref.Subject.Relationship)
	alias := client.KnowledgeSubjectAlias.Query().Where(ksa.RelationshipID(relationshipID)).OnlyX(ctx)
	s.Require().NotNil(alias.LastObservedAt)
	s.True(later.Equal(*alias.LastObservedAt))
	s.Empty(parentClaimOn(survivorID))
	f.assertPlacement(ctx)
}

func (s *KnowledgeGraphIngestionServiceSuite) TestMergeFailsWhenARepointedRowRepeatsAUniqueKey() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	proposal := f.pendingCheckoutProposal(ctx)
	name := projections.LinkingAttributeServiceName
	survivorID := f.entityNamed(ctx, name, "checkout-api")
	otherID := f.entityNamed(ctx, name, "checkout")
	// A user's entity is unique and the merge does not delete duplicates of it, so it cannot re-point a user
	// linked to the other service onto the survivor, which another user is linked to.
	for _, entityID := range []uuid.UUID{survivorID, otherID} {
		createUser := client.User.Create().
			SetEmail(uuid.NewString() + "@example.com").
			SetName("Linked").
			SetKnowledgeEntityID(entityID)
		createUser.ExecX(ctx)
	}
	memberCtx, _ := f.memberContext(ctx)

	_, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), proposal.ID)

	s.Require().Error(confirmErr)
	s.True(ent.IsConstraintError(confirmErr), "the unique key refuses the re-pointed row")
	s.True(client.KnowledgeEntity.Query().Where(kne.ID(otherID)).ExistX(ctx))
	s.Equal(otherID, f.entityNamed(ctx, name, "checkout"), "the other's names stay")
	s.Equal(1, client.KnowledgeSubjectAlias.Query().Where(ksa.EntityID(otherID)).CountX(ctx), "the other's aliases stay")
	s.Equal(kp.StatusPending, client.KnowledgeProposal.GetX(ctx, proposal.ID).Status)
	s.Empty(f.proposalDecisions(ctx, proposal.ID))
}

func (s *KnowledgeGraphIngestionServiceSuite) TestMergeLocksTheEntitiesHoldingTheNamesNow() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	memberCtx, _ := f.memberContext(ctx)
	alphaEvent := f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service:alpha", "alpha"))
	f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:beta", "beta"))
	f.mustObserve(ctx, s.proposalServiceRef("provider-c", "service:gamma", "gamma"))
	name := projections.LinkingAttributeServiceName
	alphaID := f.entityNamed(ctx, name, "alpha")
	betaID := f.entityNamed(ctx, name, "beta")
	gammaID := f.entityNamed(ctx, name, "gamma")
	evidenceID := f.eventEvidenceID(ctx, alphaEvent)
	alphaBeta := f.createProposal(ctx, name, "alpha", "beta", evidenceID)
	betaGamma := f.createProposal(ctx, name, "beta", "gamma", evidenceID)

	// `beta` moves to alpha's entity after the caller resolved it to its own.
	_, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), alphaBeta.ID)
	s.Require().NoError(confirmErr)
	staleParams := rez.MergeEntitiesParams{
		ProposalID: betaGamma.ID,
		EntityIDs:  [2]uuid.UUID{betaID, gammaID},
	}
	result, mergeErr := f.makeService().MergeEntities(ctx, staleParams)

	s.Require().NoError(mergeErr)
	s.True(result.Merged)
	s.Equal(alphaID, result.SurvivorID)
	s.Equal(1, client.KnowledgeEntity.Query().Where(kne.Kind("service")).CountX(ctx))
	for _, value := range []string{"alpha", "beta", "gamma"} {
		s.Equal(alphaID, f.entityNamed(ctx, name, value), value)
	}
}

// TestMergeFlattensRedirects merges gamma into beta, then beta into alpha. An alert observes all three, so each
// merge also folds the merged service's observation into the survivor's. Every redirect names a row that is not
// merged.
func (s *KnowledgeGraphIngestionServiceSuite) TestMergeFlattensRedirects() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	graph := s.newKnowledgeGraphFixture(ctx, tdb)
	start := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	name := projections.LinkingAttributeServiceName
	alert := graph.entity(kne.CategorySignal, "alert", "provider-a", "alert:errors")
	graph.record(ctx, start, graph.observeEntity(alert, "Errors"))
	var serviceIDs, observesIDs []uuid.UUID
	for i, value := range []string{"alpha", "beta", "gamma"} {
		service := graph.entity(kne.CategoryContainer, "service", "provider-"+value, "service:"+value)
		service.LinkingAttributes = projections.LinkingAttributes{name: value}
		observes := graph.relationship(knr.PredicateObserves, alert, service)
		// Each service is created after the one before, so the earlier one survives each merge.
		graph.record(ctx, start.Add(time.Duration(i+1)*time.Minute),
			graph.observeEntity(service, value),
			graph.observeRelationship(observes),
		)
		serviceIDs = append(serviceIDs, graph.entityID(ctx, service))
		observesIDs = append(observesIDs, graph.relationshipID(ctx, observes))
	}
	evidenceID := graph.latestEvidenceID(ctx, alert.ProviderResourceRef)
	ingestion := f.makeService()
	merge := func(survivor, other int, valueA, valueB string) {
		proposal := f.createProposal(ctx, name, valueA, valueB, evidenceID)
		params := rez.MergeEntitiesParams{
			ProposalID: proposal.ID,
			EntityIDs:  [2]uuid.UUID{serviceIDs[survivor], serviceIDs[other]},
		}
		result, mergeErr := ingestion.MergeEntities(ctx, params)
		s.Require().NoError(mergeErr)
		s.Require().Equal(serviceIDs[survivor], result.SurvivorID)
	}

	merge(1, 2, "beta", "gamma")
	merge(0, 1, "alpha", "beta")

	s.Nil(client.KnowledgeEntity.GetX(ctx, serviceIDs[0]).MergedIntoID)
	s.Nil(client.KnowledgeRelationship.GetX(ctx, observesIDs[0]).MergedIntoID)
	withMerged := ent.IncludeMerged(ctx)
	for i, value := range []string{"beta", "gamma"} {
		s.Equal(&serviceIDs[0], client.KnowledgeEntity.GetX(withMerged, serviceIDs[i+1]).MergedIntoID, value)
		s.Equal(&observesIDs[0], client.KnowledgeRelationship.GetX(withMerged, observesIDs[i+1]).MergedIntoID, "observes "+value)
	}
}

func (s *KnowledgeGraphIngestionServiceSuite) TestMergeImpliesOtherProposals() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	service := f.makeProposalService()
	memberCtx, member := f.memberContext(ctx)
	alphaEvent := f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service:alpha", "alpha"))
	f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:beta", "beta"))
	f.mustObserve(ctx, s.proposalServiceRef("provider-c", "service:gamma", "gamma"))
	evidenceID := f.eventEvidenceID(ctx, alphaEvent)
	name := projections.LinkingAttributeServiceName
	alphaBeta := f.createProposal(ctx, name, "alpha", "beta", evidenceID)
	betaGamma := f.createProposal(ctx, name, "beta", "gamma", evidenceID)
	alphaGamma := f.createProposal(ctx, name, "alpha", "gamma", evidenceID)

	alphaBetaImpact, previewErr := service.PreviewMerge(ctx, alphaBeta)
	s.Require().NoError(previewErr)
	s.Empty(alphaBetaImpact.ImpliedProposals)
	_, confirmErr := s.confirmAsShown(memberCtx, service, alphaBeta.ID)
	s.Require().NoError(confirmErr)

	shown, shownErr := service.PreviewMerge(ctx, betaGamma)
	s.Require().NoError(shownErr)
	s.Require().Len(shown.ImpliedProposals, 1)
	s.Equal(alphaGamma.ID, shown.ImpliedProposals[0].ID)
	s.Equal(kp.StatusPending, shown.ImpliedProposals[0].Status)

	// A rejection after the impact was shown is not overridden by confirming what was shown.
	_, rejectErr := service.RejectProposal(memberCtx, alphaGamma.ID)
	s.Require().NoError(rejectErr)
	_, staleErr := service.ConfirmProposal(memberCtx, betaGamma.ID, shown.Fingerprint)
	s.Require().ErrorIs(staleErr, errs.ErrConflict)
	client := tdb.Client(ctx)
	s.Equal(kp.StatusPending, client.KnowledgeProposal.GetX(ctx, betaGamma.ID).Status)
	s.Equal(kp.StatusRejected, client.KnowledgeProposal.GetX(ctx, alphaGamma.ID).Status)
	s.Len(f.proposalDecisions(ctx, betaGamma.ID), 0)
	s.Len(f.proposalDecisions(ctx, alphaGamma.ID), 1)
	s.NotEqual(f.entityNamed(ctx, name, "beta"), f.entityNamed(ctx, name, "gamma"), "gamma is not merged")

	reshown, reshownErr := service.PreviewMerge(ctx, betaGamma)
	s.Require().NoError(reshownErr)
	s.Require().Len(reshown.ImpliedProposals, 1)
	s.Equal(kp.StatusRejected, reshown.ImpliedProposals[0].Status)
	_, confirmLastErr := service.ConfirmProposal(memberCtx, betaGamma.ID, reshown.Fingerprint)
	s.Require().NoError(confirmLastErr)

	for _, proposal := range f.proposals(ctx) {
		s.Equal(kp.StatusConfirmed, proposal.Status, "%s-%s", proposal.ValueA, proposal.ValueB)
	}
	alphaGammaDecisions := f.proposalDecisions(ctx, alphaGamma.ID)
	s.Require().Len(alphaGammaDecisions, 2)
	s.Equal(kpd.StatusRejected, alphaGammaDecisions[0].Status)
	implied := alphaGammaDecisions[1]
	s.Equal(kpd.StatusConfirmed, implied.Status)
	s.Equal(member.ID, implied.UserID)
	s.Equal(&betaGamma.ID, implied.ImpliedByProposalID)
}

func (s *KnowledgeGraphIngestionServiceSuite) TestMergeRefusesOtherKinds() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	userRef := func(resourceRef string, email string) *rez.KnowledgeEntityRef {
		return &rez.KnowledgeEntityRef{
			Category:            kne.CategoryActor,
			Kind:                "user",
			ProviderResourceRef: s.testProviderRef(resourceRef),
			LinkingAttributes:   testEntityLinkingAttributes{"user.email": email},
		}
	}
	aliceEvent := f.mustObserve(ctx, userRef("user-1", "alice@example.com"))
	f.mustObserve(ctx, userRef("user-2", "alice.smith@example.com"))
	proposal := f.createProposal(ctx, "user.email", "alice.smith@example.com", "alice@example.com", f.eventEvidenceID(ctx, aliceEvent))
	memberCtx, _ := f.memberContext(ctx)

	_, confirmErr := s.confirmAsShown(memberCtx, f.makeProposalService(), proposal.ID)

	s.ErrorIs(confirmErr, errs.ErrConflict)
	s.Equal(errs.CodeConflict, errs.CodeOf(confirmErr))
	s.Equal(2, client.KnowledgeEntity.Query().CountX(ctx))
	s.Equal(2, client.KnowledgeEntityLinkingAttribute.Query().Where(kela.Attribute("user.email")).CountX(ctx))
	s.Equal(kp.StatusPending, client.KnowledgeProposal.GetX(ctx, proposal.ID).Status)
	s.Empty(f.proposalDecisions(ctx, proposal.ID))
}

// TestMergeHandlesEveryEntityReference fails when the generated references and the knowledge graph's own columns
// do not cover every foreign key to knowledge entities or relationships, which means the generated code is stale.
// A missed column would keep naming the merged entity's redirect silently.
func (s *KnowledgeGraphIngestionServiceSuite) TestMergeHandlesEveryEntityReference() {
	type tableColumn struct{ table, column string }

	// The knowledge graph's own references, which the merge moves in steps of its own.
	handled := mapset.NewSet(
		tableColumn{kela.Table, kela.FieldEntityID},
		tableColumn{ksa.Table, ksa.FieldEntityID},
		tableColumn{ksa.Table, ksa.FieldRelationshipID},
		tableColumn{knr.Table, knr.FieldSourceEntityID},
		tableColumn{knr.Table, knr.FieldTargetEntityID},
		tableColumn{kne.Table, kne.FieldMergedIntoID},
		tableColumn{knr.Table, knr.FieldMergedIntoID},
	)
	for _, reference := range append(ent.KnowledgeEntityReferences, ent.KnowledgeRelationshipReferences...) {
		handled.Add(tableColumn{reference.Table, reference.Column})
	}
	referencing := mapset.NewSet[tableColumn]()
	for _, table := range migrate.Tables {
		for _, foreignKey := range table.ForeignKeys {
			if foreignKey.RefTable != migrate.KnowledgeEntitiesTable && foreignKey.RefTable != migrate.KnowledgeRelationshipsTable {
				continue
			}
			for _, column := range foreignKey.Columns {
				referencing.Add(tableColumn{table.Name, column.Name})
			}
		}
	}
	s.Require().ElementsMatch(referencing.ToSlice(), handled.ToSlice(),
		"the generated references and the knowledge graph's own columns are every foreign key to knowledge entities or relationships")
}

// TestMergeMovesHealthProfilesForFreshAttribution merges checkout into checkout-api. Both have a profile in
// production, so the merged one is retired and the survivor's kept. The merged entity's staging profile moves to the
// survivor, disabled, and needs its bindings confirmed again.
func (s *KnowledgeGraphIngestionServiceSuite) TestAMergeDuringAHealthPollDiscardsItsResult() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	proposal := f.pendingCheckoutProposal(ctx)
	name := projections.LinkingAttributeServiceName
	survivorID := f.entityNamed(ctx, name, "checkout-api")
	otherID := f.entityNamed(ctx, name, "checkout")
	health, reader := s.newEntityHealthFixture(ctx, tdb)
	health.entityID = otherID
	profile := health.mustSave(0, true, health.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	steady := s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: 5}
	})
	reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		merge := rez.MergeEntitiesParams{ProposalID: proposal.ID, EntityIDs: [2]uuid.UUID{survivorID, otherID}}
		_, mergeErr := f.makeService().MergeEntities(ctx, merge)
		s.Require().NoError(mergeErr)
		return steady(params)
	}

	wakeUp := jobs.RunEntityHealthCheck{ProfileID: profile.ID, Version: profile.Version, CheckID: check.ID, WakeAt: healthAt(12)}
	health.pollAt(ctx, wakeUp, healthAt(12))

	s.Empty(health.assessments(ctx, check.ID), "the result read for the merged entity is discarded")
	moved := health.getCheck(ctx, check.ID)
	s.Nil(moved.ClaimToken)
	s.Require().NotNil(moved.Invalidation)
	s.Equal(schematypes.EntityHealthBindingEntityMerged, *moved.Invalidation)
}

func (s *KnowledgeGraphIngestionServiceSuite) TestMergeMovesHealthProfilesForFreshAttribution() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	proposal := f.pendingCheckoutProposal(ctx)
	name := projections.LinkingAttributeServiceName
	survivorID := f.entityNamed(ctx, name, "checkout-api")
	otherID := f.entityNamed(ctx, name, "checkout")
	createStaging := tdb.Client(ctx).Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModeWatched)
	stagingID := createStaging.SaveX(ctx).ID

	survivorHealth, _ := s.newEntityHealthFixture(ctx, tdb)
	survivorHealth.entityID = survivorID
	survivorProfile := survivorHealth.mustSave(0, true, survivorHealth.check("Checkout API", "checkout-api"))
	otherHealth := *survivorHealth
	otherHealth.entityID = otherID
	retiring := otherHealth.mustSave(0, true, otherHealth.check("Checkout", "checkout"))
	movingHealth := otherHealth
	movingHealth.production = stagingID
	moving := movingHealth.mustSave(0, true, movingHealth.check("Checkout", "checkout"))
	assessment := otherHealth.recordAssessment(ctx, retiring, retiring.Edges.Checks[0], healthStart, nil)

	preview, previewErr := f.makeService().PreviewMergeEntities(ctx, [2]uuid.UUID{survivorID, otherID})
	s.Require().NoError(previewErr)
	s.Equal(1, preview.RetiredHealthProfiles, "the preview shows the profile the survivor's replaces")
	params := rez.MergeEntitiesParams{ProposalID: proposal.ID, EntityIDs: [2]uuid.UUID{survivorID, otherID}}
	result, mergeErr := f.makeService().MergeEntities(ctx, params)
	s.Require().NoError(mergeErr)
	s.Equal(1, result.RetiredHealthProfiles, "and so does the result")
	s.Equal(otherID, tdb.Client(ctx).EntityHealthAssessment.GetX(ctx, assessment.ID).SubjectEntityID,
		"an assessment keeps its original subject")

	kept := survivorHealth.profile()
	s.Equal(survivorProfile.ID, kept.ID, "the survivor keeps its profile")
	s.Equal(survivorProfile.Version, kept.Version)
	s.True(kept.Enabled)
	s.Nil(kept.Edges.Checks[0].InvalidatedAt)

	retired := tdb.Client(ctx).EntityHealthProfile.GetX(ctx, retiring.ID)
	s.NotNil(retired.RetiredAt, "the merged entity's profile in the same environment is retired")
	s.False(retired.Enabled)

	movingHealth.entityID = survivorID
	moved := movingHealth.profile()
	s.Equal(moving.ID, moved.ID, "the merged entity's other profile moves to the survivor")
	s.False(moved.Enabled)
	s.Equal(2, moved.Version)
	s.Require().NotNil(moved.Edges.Checks[0].Invalidation)
	s.Equal(schematypes.EntityHealthBindingEntityMerged, *moved.Edges.Checks[0].Invalidation)
	_, enableErr := movingHealth.save(movingHealth.adminCtx, 2, true, movingHealth.kept(moved.Edges.Checks[0]))
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(enableErr), "the moved checks need fresh attribution")
}
