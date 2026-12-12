package db

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	kela "github.com/rezible/rezible/ent/knowledgeentitylinkingattribute"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/projections"
)

// proposalServiceRef is a service as a provider names it, linked by its normalized name.
func (s *KnowledgeGraphIngestionServiceSuite) proposalServiceRef(provider string, resourceRef string, name string) *rez.KnowledgeEntityRef {
	return &rez.KnowledgeEntityRef{
		Category: kne.CategoryContainer,
		Kind:     "service",
		ProviderResourceRef: rez.ProviderResourceRef{
			Provider:          provider,
			ProviderNamespace: "installation-1",
			ResourceRef:       resourceRef,
		},
		LinkingAttributes: projections.LinkingAttributes{
			projections.LinkingAttributeServiceName: projections.NormalizeString(name),
		},
	}
}

// observe ingests one event observing the entity and returns the event.
func (f *knowledgeGraphIngestionServiceFixture) observe(ctx context.Context, ref *rez.KnowledgeEntityRef) (*ent.NormalizedEvent, error) {
	now := time.Now().UTC()
	event := f.createEvent(ctx, "event:"+uuid.NewString(), now)
	evidence := rez.KnowledgeEvidenceRef{
		Authority:    schematypes.KnowledgeAuthorityDeclared,
		Kind:         ke.KindObserved,
		Assertion:    "entity_observed",
		EffectiveAt:  now,
		SubjectState: schematypes.KnowledgeGraphSubjectState{DisplayName: ref.ProviderResourceRef.ResourceRef},
		Subject:      rez.KnowledgeSubjectRef{Entity: ref},
	}
	return event, f.makeService().IngestEvidence(ctx, event, evidence)
}

func (f *knowledgeGraphIngestionServiceFixture) mustObserve(ctx context.Context, ref *rez.KnowledgeEntityRef) *ent.NormalizedEvent {
	event, ingestErr := f.observe(ctx, ref)
	f.s.Require().NoError(ingestErr)
	return event
}

func (f *knowledgeGraphIngestionServiceFixture) proposals(ctx context.Context) []*ent.KnowledgeProposal {
	queryProposals := f.tdb.Client(ctx).KnowledgeProposal.Query().
		Order(kp.ByValueA(), kp.ByValueB())
	return queryProposals.AllX(ctx)
}

func (f *knowledgeGraphIngestionServiceFixture) eventEvidenceID(ctx context.Context, event *ent.NormalizedEvent) uuid.UUID {
	evidenceQuery := f.tdb.Client(ctx).KnowledgeEvidence.Query().
		Where(ke.EventID(event.ID))
	return evidenceQuery.OnlyIDX(ctx)
}

func (f *knowledgeGraphIngestionServiceFixture) entityNamed(ctx context.Context, attribute string, value string) uuid.UUID {
	valueQuery := f.tdb.Client(ctx).KnowledgeEntityLinkingAttribute.Query().
		Where(kela.Attribute(attribute), kela.Value(value))
	return valueQuery.OnlyX(ctx).EntityID
}

func (s *KnowledgeGraphIngestionServiceSuite) TestSimilarNameBecomesProposal() {
	orders := []struct {
		name          string
		first, second *rez.KnowledgeEntityRef
	}{
		{
			name:   "checkout-api first",
			first:  s.proposalServiceRef("provider-a", "service:checkout-api", "checkout-api"),
			second: s.proposalServiceRef("provider-b", "service:checkout", "checkout"),
		},
		{
			name:   "checkout first",
			first:  s.proposalServiceRef("provider-b", "service:checkout", "checkout"),
			second: s.proposalServiceRef("provider-a", "service:checkout-api", "checkout-api"),
		},
	}
	for _, order := range orders {
		s.Run(order.name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
			f.mustObserve(ctx, order.first)

			secondEvent := f.mustObserve(ctx, order.second)

			s.Equal(2, tdb.Client(ctx).KnowledgeEntity.Query().CountX(ctx))
			proposals := f.proposals(ctx)
			s.Require().Len(proposals, 1)
			proposal := proposals[0]
			s.Equal(kp.StatusPending, proposal.Status)
			s.Equal(kp.OriginNameSimilarity, proposal.Origin)
			s.Equal(kp.CategoryContainer, proposal.Category)
			s.Equal("service", proposal.Kind)
			s.Equal(projections.LinkingAttributeServiceName, proposal.Attribute)
			s.Equal("checkout", proposal.ValueA)
			s.Equal("checkout-api", proposal.ValueB)
			s.Contains(proposal.Rationale, "differ only by the generic term `api`")
			s.Equal(f.eventEvidenceID(ctx, secondEvent), proposal.EvidenceID)

			// The second event again, and a third provider naming an existing name, add nothing.
			ingestAgainErr := f.makeService().IngestEvidence(ctx, secondEvent, rez.KnowledgeEvidenceRef{
				Authority:   schematypes.KnowledgeAuthorityDeclared,
				Kind:        ke.KindObserved,
				Assertion:   "entity_observed",
				EffectiveAt: time.Now().UTC(),
				Subject:     rez.KnowledgeSubjectRef{Entity: order.second},
			})
			s.Require().NoError(ingestAgainErr)
			f.mustObserve(ctx, s.proposalServiceRef("provider-c", "service:checkout", "checkout"))
			s.Len(f.proposals(ctx), 1)
		})
	}

	s.Run("a different process of the same product is not proposed", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service:payments-api", "payments-api"))

		f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:payments-worker", "payments-worker"))

		s.Empty(f.proposals(ctx))
	})

	s.Run("a name whose stem matches nothing is not proposed", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service:checkout-api", "checkout-api"))

		f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:inventory-api", "inventory-api"))

		s.Empty(f.proposals(ctx))
	})

	s.Run("an entity holding both names is not proposed against itself", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service-1", "checkout"))

		f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service-1", "checkout-api"))

		s.Equal(1, tdb.Client(ctx).KnowledgeEntity.Query().CountX(ctx))
		s.Equal(2, tdb.Client(ctx).KnowledgeEntityLinkingAttribute.Query().CountX(ctx))
		s.Empty(f.proposals(ctx))
	})

	s.Run("a rejected pair is not proposed again", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		firstEvent := f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service:checkout-api", "checkout-api"))
		createRejected := tdb.Client(ctx).KnowledgeProposal.Create().
			SetCategory(kp.CategoryContainer).
			SetKind("service").
			SetAttribute(projections.LinkingAttributeServiceName).
			SetValueA("checkout").
			SetValueB("checkout-api").
			SetStatus(kp.StatusRejected).
			SetOrigin(kp.OriginNameSimilarity).
			SetRationale("Rejected earlier.").
			SetEvidenceID(f.eventEvidenceID(ctx, firstEvent))
		createRejected.ExecX(ctx)

		f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:checkout", "checkout"))

		proposals := f.proposals(ctx)
		s.Require().Len(proposals, 1)
		s.Equal(kp.StatusRejected, proposals[0].Status)
	})

	s.Run("a repository named like another is not proposed", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		repositoryRef := func(fullName string) *rez.KnowledgeEntityRef {
			return &rez.KnowledgeEntityRef{
				Category:            kne.CategoryCode,
				Kind:                "repository",
				ProviderResourceRef: s.testProviderRef("repository:" + fullName),
				LinkingAttributes: projections.LinkingAttributes{
					projections.LinkingAttributeRepositoryFullName: fullName,
				},
			}
		}
		f.mustObserve(ctx, repositoryRef("acme/checkout"))

		f.mustObserve(ctx, repositoryRef("acme/checkout-api"))

		s.Empty(f.proposals(ctx))
	})

	s.Run("similar names ingested concurrently are proposed once", func() {
		for range 5 {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
			refs := []*rez.KnowledgeEntityRef{
				s.proposalServiceRef("provider-a", "service:checkout-api", "checkout-api"),
				s.proposalServiceRef("provider-b", "service:checkout", "checkout"),
			}
			ingestErrs := make([]error, len(refs))

			var wg sync.WaitGroup
			for i, ref := range refs {
				wg.Go(func() {
					_, ingestErrs[i] = f.observe(ctx, ref)
				})
			}
			wg.Wait()

			for _, ingestErr := range ingestErrs {
				s.Require().NoError(ingestErr)
			}
			s.Len(f.proposals(ctx), 1)
		}
	})
}

func (s *KnowledgeGraphIngestionServiceSuite) TestIdentityConflictBecomesProposal() {
	s.Run("an alias naming another service's name stays on its entity", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		client := tdb.Client(ctx)
		f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service-1", "checkout"))
		f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:payments", "payments"))
		checkoutID := f.entityNamed(ctx, projections.LinkingAttributeServiceName, "checkout")
		paymentsID := f.entityNamed(ctx, projections.LinkingAttributeServiceName, "payments")

		renamed := s.proposalServiceRef("provider-a", "service-1", "payments")
		conflictEvent := f.mustObserve(ctx, renamed)

		conflictEvidenceQuery := client.KnowledgeEvidence.Query().
			Where(ke.EventID(conflictEvent.ID)).
			WithSubjectAlias()
		conflictEvidence := conflictEvidenceQuery.OnlyX(ctx)
		s.Equal(checkoutID, *conflictEvidence.Edges.SubjectAlias.EntityID)
		checkoutValuesQuery := client.KnowledgeEntityLinkingAttribute.Query().
			Where(kela.EntityID(checkoutID))
		s.Equal(1, checkoutValuesQuery.CountX(ctx))
		s.Equal(paymentsID, f.entityNamed(ctx, projections.LinkingAttributeServiceName, "payments"))

		proposals := f.proposals(ctx)
		s.Require().Len(proposals, 1)
		s.Equal(kp.StatusPending, proposals[0].Status)
		s.Equal(kp.OriginIdentityConflict, proposals[0].Origin)
		s.Equal("checkout", proposals[0].ValueA)
		s.Equal("payments", proposals[0].ValueB)
		s.Equal(conflictEvidence.ID, proposals[0].EvidenceID)

		againErr := f.makeService().IngestEvidence(ctx, conflictEvent, rez.KnowledgeEvidenceRef{
			Authority:   schematypes.KnowledgeAuthorityDeclared,
			Kind:        ke.KindObserved,
			Assertion:   "entity_observed",
			EffectiveAt: time.Now().UTC(),
			Subject:     rez.KnowledgeSubjectRef{Entity: renamed},
		})
		s.Require().NoError(againErr)
		s.Len(f.proposals(ctx), 1)
		aliasEvidenceQuery := client.KnowledgeEvidence.Query().
			Where(ke.HasSubjectAliasWith(ksa.ProviderResourceRef("service-1")))
		s.Equal(2, aliasEvidenceQuery.CountX(ctx))
	})

	s.Run("an alias whose entity holds no name still fails", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		unnamed := s.proposalServiceRef("provider-a", "service-1", "checkout")
		unnamed.LinkingAttributes = nil
		f.mustObserve(ctx, unnamed)
		f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:payments", "payments"))

		_, conflictErr := f.observe(ctx, s.proposalServiceRef("provider-a", "service-1", "payments"))

		s.ErrorIs(conflictErr, errs.ErrConflict)
		s.Empty(f.proposals(ctx))
	})

	s.Run("a conflict on a user still fails", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
		userRef := func(resourceRef string, email string) *rez.KnowledgeEntityRef {
			return &rez.KnowledgeEntityRef{
				Category:            kne.CategoryActor,
				Kind:                "user",
				ProviderResourceRef: s.testProviderRef(resourceRef),
				LinkingAttributes:   testEntityLinkingAttributes{"user.email": email},
			}
		}
		f.mustObserve(ctx, userRef("user-1", "alice@example.com"))
		f.mustObserve(ctx, userRef("user-2", "bob@example.com"))

		_, conflictErr := f.observe(ctx, userRef("user-1", "bob@example.com"))

		s.ErrorIs(conflictErr, errs.ErrConflict)
		s.Empty(f.proposals(ctx))
	})
}

func (s *KnowledgeGraphIngestionServiceSuite) TestListProposals() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newKnowledgeGraphIngestionServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	proposalService := f.makeProposalService()
	f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service:checkout-api", "checkout-api"))
	f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:checkout", "checkout"))
	f.mustObserve(ctx, s.proposalServiceRef("provider-a", "service:payments-api", "payments-api"))
	f.mustObserve(ctx, s.proposalServiceRef("provider-b", "service:payments-svc", "payments-svc"))
	rejectPayments := client.KnowledgeProposal.Update().
		Where(kp.ValueA("payments-api")).
		SetStatus(kp.StatusRejected)
	rejectPayments.ExecX(ctx)
	checkoutID := f.entityNamed(ctx, projections.LinkingAttributeServiceName, "checkout")
	checkoutAPIID := f.entityNamed(ctx, projections.LinkingAttributeServiceName, "checkout-api")
	list := func(params rez.ListProposalsParams) *ent.ListResult[ent.KnowledgeProposal] {
		result, listErr := proposalService.ListProposals(ctx, params)
		s.Require().NoError(listErr)
		return result
	}

	s.Run("by status", func() {
		pending := list(rez.ListProposalsParams{Statuses: []kp.Status{kp.StatusPending}})
		s.Require().Len(pending.Data, 1)
		s.Equal("checkout", pending.Data[0].ValueA)

		rejected := list(rez.ListProposalsParams{Statuses: []kp.Status{kp.StatusRejected}})
		s.Require().Len(rejected.Data, 1)
		s.Equal("payments-api", rejected.Data[0].ValueA)
	})

	s.Run("by entity, with evidence", func() {
		forCheckout := list(rez.ListProposalsParams{EntityIDs: []uuid.UUID{checkoutID}})

		s.Require().Len(forCheckout.Data, 1)
		proposal := forCheckout.Data[0]
		s.Equal("checkout", proposal.ValueA)
		evidence, evidenceErr := proposal.Edges.EvidenceOrErr()
		s.Require().NoError(evidenceErr)
		alias, aliasErr := evidence.Edges.SubjectAliasOrErr()
		s.Require().NoError(aliasErr)
		s.Equal("provider-b", alias.Provider)
	})

	s.Run("paged", func() {
		firstPage := list(rez.ListProposalsParams{ListParams: ent.ListParams{PageSize: 1}})

		s.Len(firstPage.Data, 1)
		s.Equal(2, firstPage.Total)
	})

	s.Run("a value moved to another entity is listed for the entity holding it", func() {
		moveCheckout := client.KnowledgeEntityLinkingAttribute.Delete().
			Where(kela.Value("checkout"))
		moveCheckout.ExecX(ctx)
		addCheckout := client.KnowledgeEntityLinkingAttribute.Create().
			SetEntityID(checkoutAPIID).
			SetAttribute(projections.LinkingAttributeServiceName).
			SetValue("checkout")
		addCheckout.ExecX(ctx)

		forSurvivor := list(rez.ListProposalsParams{EntityIDs: []uuid.UUID{checkoutAPIID}})
		forMergedAway := list(rez.ListProposalsParams{EntityIDs: []uuid.UUID{checkoutID}})

		s.Require().Len(forSurvivor.Data, 1)
		s.Equal("checkout", forSurvivor.Data[0].ValueA)
		s.Empty(forMergedAway.Data)
	})
}
