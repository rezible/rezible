package eventprojection

import (
	"context"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	kela "github.com/rezible/rezible/ent/knowledgeentitylinkingattribute"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/normalizedevent"
	"github.com/rezible/rezible/pkg/projections"
)

var linkingTestTime = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

// alertServiceObservation is the service observation an alerting installation makes for a label value.
func (s *ProjectionServiceSuite) alertServiceObservation(installation string, label string) projections.EntityObservation {
	name := projections.NormalizeString(label)
	return projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "provider-a",
			ProviderNamespace: installation,
			ResourceRef:       "service:" + name,
		},
		Category:    kne.CategoryContainer,
		Kind:        "service",
		DisplayName: label,
		LinkingAttributes: projections.LinkingAttributes{
			projections.LinkingAttributeServiceName: name,
		},
	}
}

func (f *projectionServiceFixture) projectServiceAlert(ctx context.Context, service *ProjectionService, installation string, label string) {
	attrs := projections.AlertInstanceEventAttributes{
		Title:            "HighErrorRate",
		State:            projections.AlertStateFiring,
		Severity:         "critical",
		StartedAt:        linkingTestTime,
		ObservedEntities: []projections.EntityObservation{f.s.alertServiceObservation(installation, label)},
	}
	event := f.createAlertProjectionEvent(ctx, installation+":HighErrorRate", linkingTestTime, attrs)

	_, projectErr := f.s.runProjection(ctx, service, event)
	f.s.Require().NoError(projectErr)
}

// githubRepositoryObservation is the repository observation GitHub makes for a repository ID and full name.
func (s *ProjectionServiceSuite) githubRepositoryObservation(repositoryID string, fullName string, linkingValue string) projections.EntityObservation {
	return projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "github",
			ProviderNamespace: "installation-1",
			ResourceRef:       repositoryID,
		},
		Category:    kne.CategoryCode,
		Kind:        knowledgegraph.EntityKindRepository,
		DisplayName: fullName,
		LinkingAttributes: projections.LinkingAttributes{
			projections.LinkingAttributeRepositoryFullName: linkingValue,
		},
	}
}

func (f *projectionServiceFixture) projectGithubChange(ctx context.Context, service *ProjectionService, changeRef string, repository projections.EntityObservation) error {
	attrs := projections.CodeChangeEventAttributes{
		Repository:  repository,
		DisplayName: "refs/heads/main",
	}
	event := f.createNormalizedEvent(ctx, projections.KindCodeChange, changeRef, linkingTestTime, attrs)

	_, projectErr := f.s.runProjection(ctx, service, event)
	return projectErr
}

// projectFixtureRepository observes a repository from the test provider, as a provider other than GitHub would.
func (f *projectionServiceFixture) projectFixtureRepository(ctx context.Context, service *ProjectionService, fullName string) {
	attrs := projections.CodeForgeEventAttributes{
		DisplayName: fullName,
		LinkingAttributes: projections.LinkingAttributes{
			projections.LinkingAttributeRepositoryFullName: fullName,
		},
	}
	event := f.createNormalizedEvent(ctx, projections.KindCodeForge, "repository:"+fullName, linkingTestTime, attrs)

	_, projectErr := f.s.runProjection(ctx, service, event)
	f.s.Require().NoError(projectErr)
}

func (f *projectionServiceFixture) entitiesOfKind(ctx context.Context, category kne.Category, kind string) []*ent.KnowledgeEntity {
	queryEntities := f.tdb.Client(ctx).KnowledgeEntity.Query().
		Where(kne.CategoryEQ(category), kne.Kind(kind))
	entities, queryErr := queryEntities.All(ctx)
	f.s.Require().NoError(queryErr)
	return entities
}

func (f *projectionServiceFixture) relationshipsOf(ctx context.Context, predicate knr.Predicate) []*ent.KnowledgeRelationship {
	queryRelationships := f.tdb.Client(ctx).KnowledgeRelationship.Query().
		Where(knr.PredicateEQ(predicate))
	relationships, queryErr := queryRelationships.All(ctx)
	f.s.Require().NoError(queryErr)
	return relationships
}

func (s *ProjectionServiceSuite) TestAlertsFromTwoInstallationsObserveOneService() {
	s.Run("Checkout_API first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.projectServiceAlert(ctx, service, "installation-a", "Checkout_API")
		f.projectServiceAlert(ctx, service, "installation-b", "checkout-api")

		f.assertAlertsObserveOneService(ctx)
	})

	s.Run("checkout-api first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.projectServiceAlert(ctx, service, "installation-b", "checkout-api")
		f.projectServiceAlert(ctx, service, "installation-a", "Checkout_API")

		f.assertAlertsObserveOneService(ctx)
	})
}

func (f *projectionServiceFixture) assertAlertsObserveOneService(ctx context.Context) {
	services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
	f.s.Require().Len(services, 1)
	observes := f.relationshipsOf(ctx, knr.PredicateObserves)
	f.s.Require().Len(observes, 2, "each installation's alert observes the service")
	for _, relationship := range observes {
		f.s.Equal(services[0].ID, relationship.TargetEntityID)
	}
}

// projectServiceComponent projects the service observation an installation that lists the services it observes
// makes for a name.
func (f *projectionServiceFixture) projectServiceComponent(ctx context.Context, service *ProjectionService, name string) {
	attrs := projections.SystemComponentEventAttributes{
		Category:    kne.CategoryContainer,
		Kind:        "service",
		DisplayName: name,
		LinkingAttributes: projections.LinkingAttributes{
			projections.LinkingAttributeServiceName: projections.NormalizeString(name),
		},
	}
	encoded, encodeErr := projections.EncodeAttributes(attrs)
	f.s.Require().NoError(encodeErr)
	create := f.tdb.Client(ctx).NormalizedEvent.Create().
		SetProvider("provider-b").
		SetProviderNamespace("installation-b").
		SetProviderResourceRef("service:" + name).
		SetProviderEventSource("services").
		SetProviderEventRef("listing-" + uuid.NewString()).
		SetKind(projections.KindSystemComponent).
		SetOccurredAt(linkingTestTime).
		SetLastOccurredAt(linkingTestTime).
		SetReceivedAt(linkingTestTime).
		SetAttributes(encoded)
	event, createErr := create.Save(ctx)
	f.s.Require().NoError(createErr)

	_, projectErr := f.s.runProjection(ctx, service, event)
	f.s.Require().NoError(projectErr)
}

func (s *ProjectionServiceSuite) TestServiceComponentLinksToAnotherProvidersService() {
	s.Run("component first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.projectServiceComponent(ctx, service, "checkout-api")
		f.projectServiceComponent(ctx, service, "checkout")
		f.projectServiceAlert(ctx, service, "installation-a", "checkout-api")

		f.assertServiceComponentLinks(ctx)
	})

	s.Run("alert first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.projectServiceAlert(ctx, service, "installation-a", "checkout-api")
		f.projectServiceComponent(ctx, service, "checkout-api")
		f.projectServiceComponent(ctx, service, "checkout")

		f.assertServiceComponentLinks(ctx)
	})
}

// TestAlertNamesDoNotOverrideDeclaredServices projects a topology snapshot and a Grafana-style listing, then a
// later alert labelling each service.
func (s *ProjectionServiceSuite) TestAlertNamesDoNotOverrideDeclaredServices() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	component := func(name, serviceName string, listing bool) {
		attrs := projections.SystemComponentEventAttributes{
			Category:          kne.CategoryContainer,
			Kind:              "service",
			DisplayName:       name,
			LinkingAttributes: projections.LinkingAttributes{projections.LinkingAttributeServiceName: serviceName},
			Listing:           listing,
		}
		if listing {
			attrs.ValidFor = 3 * time.Hour
		}
		event := f.createNormalizedEvent(ctx, projections.KindSystemComponent, "service:"+serviceName, linkingTestTime, attrs)
		_, projectErr := s.runProjection(ctx, service, event)
		s.Require().NoError(projectErr)
	}
	component("Checkout API", "checkout", false)
	component("payments", "payments", true)

	attrs := projections.AlertInstanceEventAttributes{
		Title:     "HighErrorRate",
		State:     projections.AlertStateFiring,
		Severity:  "critical",
		StartedAt: linkingTestTime.Add(time.Hour),
		ObservedEntities: []projections.EntityObservation{
			s.alertServiceObservation("installation-a", "checkout"),
			s.alertServiceObservation("installation-a", "Payments"),
		},
	}
	alert := f.createAlertProjectionEvent(ctx, "installation-a:HighErrorRate", linkingTestTime.Add(time.Hour), attrs)
	_, projectErr := s.runProjection(ctx, service, alert)
	s.Require().NoError(projectErr)

	names := []string{}
	for _, entity := range f.entitiesOfKind(ctx, kne.CategoryContainer, "service") {
		names = append(names, entity.State.DisplayName)
	}
	s.ElementsMatch([]string{"Checkout API", "Payments"}, names,
		"the topology's name survives the later alert label, and the listing-only service takes the alert's name")
}

// assertServiceComponentLinks requires checkout-api to hold both providers' aliases, and checkout, a different
// name, to stay a separate service.
func (f *projectionServiceFixture) assertServiceComponentLinks(ctx context.Context) {
	aliasesByName := map[string][]string{}
	for _, entity := range f.entitiesOfKind(ctx, kne.CategoryContainer, "service") {
		queryAliases := f.tdb.Client(ctx).KnowledgeSubjectAlias.Query().
			Where(ksa.EntityID(entity.ID)).
			Order(ksa.ByProvider())
		aliases, queryErr := queryAliases.All(ctx)
		f.s.Require().NoError(queryErr)
		for _, alias := range aliases {
			aliasesByName[entity.State.DisplayName] = append(aliasesByName[entity.State.DisplayName], alias.Provider+"/"+alias.ProviderResourceRef)
		}
	}
	f.s.Equal(map[string][]string{
		"checkout-api": {"provider-a/service:checkout-api", "provider-b/service:checkout-api"},
		"checkout":     {"provider-b/service:checkout"},
	}, aliasesByName)
}

// topologyObservation is an entity observed by a topology fixture provider, linked when a service name is given.
func (s *ProjectionServiceSuite) topologyObservation(resourceRef string, kind string, serviceName string) projections.EntityObservation {
	observation := projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "test",
			ProviderNamespace: "topology",
			ResourceRef:       resourceRef,
		},
		Category:    kne.CategoryContainer,
		Kind:        kind,
		DisplayName: resourceRef,
	}
	if serviceName != "" {
		observation.LinkingAttributes = projections.LinkingAttributes{
			projections.LinkingAttributeServiceName: serviceName,
		}
	}
	return observation
}

func (f *projectionServiceFixture) projectUsesRelationship(ctx context.Context, service *ProjectionService, source projections.EntityObservation, target projections.EntityObservation) {
	relationship := projections.SystemRelationshipEventAttributes{
		Predicate: knr.PredicateDependsOn,
		Source:    source,
		Target:    target,
	}
	relationshipRef := source.Ref.ResourceRef + "-uses-" + target.Ref.ResourceRef
	event := f.createNormalizedEvent(ctx, projections.KindSystemRelationship, relationshipRef, linkingTestTime, relationship)

	_, projectErr := f.s.runProjection(ctx, service, event)
	f.s.Require().NoError(projectErr)
}

func (s *ProjectionServiceSuite) TestSystemRelationshipEndpointsLandOnLinkedService() {
	s.Run("source", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()
		f.projectServiceAlert(ctx, service, "installation-a", "checkout-api")

		checkout := s.topologyObservation("checkout", "service", "checkout-api")
		database := s.topologyObservation("checkout-db", "database", "")
		f.projectUsesRelationship(ctx, service, checkout, database)

		services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
		s.Require().Len(services, 1)
		uses := f.relationshipsOf(ctx, knr.PredicateDependsOn)
		s.Require().Len(uses, 1)
		s.Equal(services[0].ID, uses[0].SourceEntityID)
	})

	s.Run("target", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()
		f.projectServiceAlert(ctx, service, "installation-a", "checkout-api")

		storefront := s.topologyObservation("storefront", "web_app", "")
		checkout := s.topologyObservation("checkout", "service", "checkout-api")
		f.projectUsesRelationship(ctx, service, storefront, checkout)

		services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
		s.Require().Len(services, 1)
		uses := f.relationshipsOf(ctx, knr.PredicateDependsOn)
		s.Require().Len(uses, 1)
		s.Equal(services[0].ID, uses[0].TargetEntityID)
	})
}

func (s *ProjectionServiceSuite) TestCodeChangeImpactLandsOnLinkedService() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	f.projectServiceAlert(ctx, service, "installation-a", "checkout-api")

	change := projections.CodeChangeEventAttributes{
		Repository:       s.githubRepositoryObservation("42", "Acme/Checkout", "acme/checkout"),
		DisplayName:      "refs/heads/main",
		ImpactedEntities: []projections.EntityObservation{s.topologyObservation("checkout", "service", "checkout-api")},
	}
	event := f.createNormalizedEvent(ctx, projections.KindCodeChange, "change:42:abc123", linkingTestTime, change)
	_, projectErr := s.runProjection(ctx, service, event)
	s.Require().NoError(projectErr)

	services := f.entitiesOfKind(ctx, kne.CategoryContainer, "service")
	s.Require().Len(services, 1)
	f.assertInvolvement(ctx, projections.AssertionChangeImpacted, services[0].ID, 1)
}

func (s *ProjectionServiceSuite) TestRepositoryObservationsFromTwoProvidersResolveToOneRepository() {
	githubCheckout := s.githubRepositoryObservation("42", "Acme/Checkout", "acme/checkout")

	s.Run("fixture first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		f.projectFixtureRepository(ctx, service, "acme/checkout")
		s.Require().NoError(f.projectGithubChange(ctx, service, "change:42:abc123", githubCheckout))

		f.assertChangeTouchesOneRepository(ctx)
	})

	s.Run("GitHub first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newProjectionServiceFixture(ctx, tdb)
		service := f.projectionService()

		s.Require().NoError(f.projectGithubChange(ctx, service, "change:42:abc123", githubCheckout))
		f.projectFixtureRepository(ctx, service, "acme/checkout")

		f.assertChangeTouchesOneRepository(ctx)
	})
}

func (f *projectionServiceFixture) assertChangeTouchesOneRepository(ctx context.Context) {
	repositories := f.entitiesOfKind(ctx, kne.CategoryCode, knowledgegraph.EntityKindRepository)
	f.s.Require().Len(repositories, 1)
	f.assertInvolvement(ctx, projections.AssertionChangeRepository, repositories[0].ID, 1)
}

func (s *ProjectionServiceSuite) TestRenamedRepositoryStaysOnItsAliasAndProposesTheMatch() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProjectionServiceFixture(ctx, tdb)
	service := f.projectionService()
	checkout := s.githubRepositoryObservation("42", "Acme/Checkout", "acme/checkout")
	s.Require().NoError(f.projectGithubChange(ctx, service, "change:42:abc123", checkout))
	f.projectFixtureRepository(ctx, service, "acme/payments")

	// GitHub repository 42 is renamed to a name another provider already observed.
	renamed := s.githubRepositoryObservation("42", "Acme/Payments", "acme/payments")
	projectErr := f.projectGithubChange(ctx, service, "change:42:def456", renamed)

	s.Require().NoError(projectErr)
	s.Len(f.entitiesOfKind(ctx, kne.CategoryCode, knowledgegraph.EntityKindRepository), 2)
	checkoutQuery := tdb.Client(ctx).KnowledgeEntityLinkingAttribute.Query().
		Where(kela.Value("acme/checkout"))
	checkoutRepository := checkoutQuery.OnlyX(ctx)
	renamedEvidenceQuery := tdb.Client(ctx).KnowledgeEvidence.Query().
		Where(
			ke.HasEventWith(normalizedevent.ProviderResourceRef("change:42:def456")),
			ke.HasSubjectAliasWith(ksa.ProviderResourceRef("42")),
		).
		WithSubjectAlias()
	renamedEvidence := renamedEvidenceQuery.OnlyX(ctx)
	s.Equal(checkoutRepository.EntityID, *renamedEvidence.Edges.SubjectAlias.EntityID)
	proposals := tdb.Client(ctx).KnowledgeProposal.Query().AllX(ctx)
	s.Require().Len(proposals, 1)
	s.Equal(renamedEvidence.ID, proposals[0].EvidenceID)
	s.Equal(kp.OriginIdentityConflict, proposals[0].Origin)
	s.Equal(kp.StatusPending, proposals[0].Status)
	s.Equal("acme/checkout", proposals[0].ValueA)
	s.Equal("acme/payments", proposals[0].ValueB)
}
