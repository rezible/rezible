package apiv1

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	kp "github.com/rezible/rezible/ent/knowledgeproposal"
	kpd "github.com/rezible/rezible/ent/knowledgeproposaldecision"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type KnowledgeGraphHandlerSuite struct {
	test.Suite
}

func TestKnowledgeGraphHandlerSuite(t *testing.T) {
	suite.Run(t, &KnowledgeGraphHandlerSuite{Suite: test.NewSuite()})
}

// knowledgeFixture is a service named `checkout` by one alias and `checkout-api` by another, which a pending
// proposal says may be one.
type knowledgeFixture struct {
	recordedAt  time.Time
	member      *ent.User
	checkout    *ent.KnowledgeEntity
	checkoutAPI *ent.KnowledgeEntity
	proposal    *ent.KnowledgeProposal
	rejected    *ent.KnowledgeProposal
}

func newKnowledgeFixture() *knowledgeFixture {
	f := &knowledgeFixture{
		recordedAt: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC),
		member:     &ent.User{ID: uuid.New(), Name: "Member"},
	}
	f.checkout = &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryContainer,
		Kind:     "service",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout"},
	}
	f.checkout.Edges.LinkingAttributes = []*ent.KnowledgeEntityLinkingAttribute{
		{Attribute: "service.name", Value: "checkout"},
	}
	f.checkoutAPI = &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryContainer,
		Kind:     "service",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout-api"},
	}
	evidenceAlias := &ent.KnowledgeSubjectAlias{
		ID:                  uuid.New(),
		Provider:            "provider-b",
		ProviderResourceRef: "deployment:checkout",
		EntityID:            &f.checkout.ID,
	}
	evidence := &ent.KnowledgeEvidence{
		ID:           uuid.New(),
		Assertion:    "deployment_observed",
		EffectiveAt:  f.recordedAt,
		SubjectState: schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout"},
	}
	evidence.Edges.SubjectAlias = evidenceAlias
	f.proposal = &ent.KnowledgeProposal{
		ID:        uuid.New(),
		Category:  kp.CategoryContainer,
		Kind:      "service",
		Attribute: "service.name",
		ValueA:    "checkout",
		ValueB:    "checkout-api",
		Status:    kp.StatusPending,
		Origin:    kp.OriginNameSimilarity,
		Rationale: "`checkout` and `checkout-api` differ only by the generic term `api`, so they may name the same service.",
	}
	f.proposal.Edges.Evidence = evidence
	f.rejected = &ent.KnowledgeProposal{
		ID:        uuid.New(),
		Attribute: "service.name",
		ValueA:    "checkout",
		ValueB:    "checkout-svc",
		Status:    kp.StatusRejected,
	}
	rejection := &ent.KnowledgeProposalDecision{Status: kpd.StatusRejected, CreatedAt: f.recordedAt}
	rejection.Edges.User = f.member
	f.rejected.Edges.Decisions = []*ent.KnowledgeProposalDecision{rejection}
	return f
}

// withAliases is an entity with one alias, as the knowledge services load it.
func (f *knowledgeFixture) withAliases(entity *ent.KnowledgeEntity, provider, integration, name string) *rez.KnowledgeEntityWithAliases {
	alias := rez.KnowledgeEntityAlias{
		Alias:                  &ent.KnowledgeSubjectAlias{ID: uuid.New(), SubjectKind: ksa.SubjectKindEntity, Provider: provider, ProviderResourceRef: "service:" + name},
		IntegrationDisplayName: integration,
		Name:                   name,
		LastRecordedAt:         f.recordedAt,
	}
	return &rez.KnowledgeEntityWithAliases{Entity: entity, Aliases: []rez.KnowledgeEntityAlias{alias}}
}

func (f *knowledgeFixture) proposalWithValues() *rez.KnowledgeProposalWithValues {
	return &rez.KnowledgeProposalWithValues{
		Proposal: f.proposal,
		ValueA: rez.KnowledgeProposalValue{
			Value:  "checkout",
			Holder: f.withAliases(f.checkout, "provider-b", "Provider B", "checkout"),
		},
		ValueB: rez.KnowledgeProposalValue{
			Value:  "checkout-api",
			Holder: f.withAliases(f.checkoutAPI, "provider-a", "Provider A", "checkout-api"),
		},
		EvidenceIntegrationDisplayName: "Provider B",
	}
}

func (s *KnowledgeGraphHandlerSuite) TestListKnowledgeProposals() {
	f := newKnowledgeFixture()
	proposals := mocks.NewMockKnowledgeProposalService(s.T())
	proposals.EXPECT().ListProposalsWithValues(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.ListProposalsParams) (*ent.ListResult[rez.KnowledgeProposalWithValues], error) {
			s.Require().Equal([]kp.Status{kp.StatusPending, kp.StatusRejected}, params.Statuses)
			s.Require().Equal([]uuid.UUID{f.checkout.ID, f.checkoutAPI.ID}, params.EntityIDs)
			listed := []*rez.KnowledgeProposalWithValues{f.proposalWithValues()}
			return &ent.ListResult[rez.KnowledgeProposalWithValues]{Data: listed, Total: 1}, nil
		})
	_, api := humatest.New(s.T())
	handler := newKnowledgeGraphHandler(nil, nil, proposals)
	huma.Register(api, oapi.ListKnowledgeProposals, handler.ListKnowledgeProposals)

	response := api.Get("/knowledge/proposals?status=pending,rejected&entityId=" + f.checkout.ID.String() + "," + f.checkoutAPI.ID.String())

	s.Require().Equal(http.StatusOK, response.Code, response.Body.String())
	var body oapi.ListKnowledgeProposalsResponse
	s.Require().NoError(json.Unmarshal(response.Body.Bytes(), &body.Body))
	s.Require().Len(body.Body.Data, 1)
	values := body.Body.Data[0].Attributes.Values
	s.Require().Len(values, 2)
	s.Require().Equal("checkout", values[0].Value)
	s.Require().Equal(f.checkout.ID, values[0].Entity.Id)
	s.Require().Equal("Provider B", values[0].Entity.Aliases[0].IntegrationDisplayName)
	s.Require().Equal(f.checkoutAPI.ID, values[1].Entity.Id)
	s.Require().Empty(body.Body.Data[0].Attributes.Implies)

	s.Run("an unknown status", func() {
		invalid := api.Get("/knowledge/proposals?status=maybe")

		s.Require().Equal(http.StatusUnprocessableEntity, invalid.Code, invalid.Body.String())
	})
}

func (s *KnowledgeGraphHandlerSuite) TestGetKnowledgeProposal() {
	f := newKnowledgeFixture()
	proposals := mocks.NewMockKnowledgeProposalService(s.T())
	proposals.EXPECT().GetProposalWithValues(mock.Anything, f.proposal.ID).Return(f.proposalWithValues(), nil)
	merged := &ent.KnowledgeEntity{ID: uuid.New(), State: f.checkout.State}
	merged.State.DisplayName = "checkout-svc"
	preview := &rez.MergeEntitiesPreview{
		Survivor:         f.checkout,
		Merged:           merged,
		LearningSubjects: 2,
		ImpliedProposals: []*ent.KnowledgeProposal{f.rejected},
	}
	proposals.EXPECT().PreviewMerge(mock.Anything, f.proposal).Return(preview, nil)
	_, api := humatest.New(s.T())
	handler := newKnowledgeGraphHandler(nil, nil, proposals)
	huma.Register(api, oapi.GetKnowledgeProposal, handler.GetKnowledgeProposal)

	response := api.Get("/knowledge/proposals/" + f.proposal.ID.String())

	s.Require().Equal(http.StatusOK, response.Code, response.Body.String())
	var body oapi.GetKnowledgeProposalResponse
	s.Require().NoError(json.Unmarshal(response.Body.Bytes(), &body.Body))
	attrs := body.Body.Data.Attributes
	s.Require().Equal("pending", attrs.Status)
	s.Require().Equal("name_similarity", attrs.Origin)
	s.Require().Equal(f.proposal.Rationale, attrs.Rationale)

	s.Require().Len(attrs.Values, 2)
	s.Require().Equal("checkout", attrs.Values[0].Entity.DisplayName)
	s.Require().Equal("checkout", attrs.Values[0].Entity.Aliases[0].Name)
	s.Require().Equal(f.recordedAt, *attrs.Values[0].Entity.Aliases[0].LastRecordedAt)
	s.Require().Equal("Provider A", attrs.Values[1].Entity.Aliases[0].IntegrationDisplayName)

	evidence := attrs.Evidence
	s.Require().Equal(f.proposal.Edges.Evidence.ID, evidence.Id)
	s.Require().Equal(f.checkout.ID, *evidence.SubjectEntityId)
	s.Require().Equal("Provider B", evidence.IntegrationDisplayName)
	s.Require().Equal("deployment:checkout", evidence.ResourceRef)
	s.Require().Equal("deployment_observed", evidence.Assertion)
	s.Require().Equal(f.recordedAt, evidence.EffectiveAt)
	s.Require().Equal("checkout", evidence.DisplayName)

	s.Require().Len(attrs.Implies, 1)
	implied := attrs.Implies[0]
	s.Require().Equal(f.rejected.ID, implied.Id)
	s.Require().Equal([]string{"checkout", "checkout-svc"}, implied.Values)
	s.Require().Equal("rejected", implied.Status)
	s.Require().Equal(f.member.ID, implied.RejectedBy.Id)
	s.Require().Equal(f.recordedAt, *implied.RejectedAt)

	impact := attrs.MergeImpact
	s.Require().NotNil(impact)
	s.Require().Equal("checkout", impact.SurvivorName)
	s.Require().Equal("checkout-svc", impact.MergedName)
	s.Require().Equal(2, impact.LearningSubjects)
}

func (s *KnowledgeGraphHandlerSuite) TestConfirmKnowledgeProposalConflict() {
	f := newKnowledgeFixture()
	proposals := mocks.NewMockKnowledgeProposalService(s.T())
	refused := errs.Wrap(errs.ErrConflict, errs.CodeConflict, "This proposal is already confirmed.")
	proposals.EXPECT().ConfirmProposal(mock.Anything, f.proposal.ID, "shown").Return(nil, refused)
	_, api := humatest.New(s.T())
	handler := newKnowledgeGraphHandler(nil, nil, proposals)
	huma.Register(api, oapi.ConfirmKnowledgeProposal, handler.ConfirmKnowledgeProposal)

	response := api.Post("/knowledge/proposals/"+f.proposal.ID.String()+"/confirm",
		map[string]any{"attributes": map[string]any{"expectedMergeImpact": "shown"}})

	s.Require().Equal(http.StatusConflict, response.Code, response.Body.String())
	s.Require().Contains(response.Body.String(), "This proposal is already confirmed.")
}

func (s *KnowledgeGraphHandlerSuite) TestListKnowledgeGraphEntitiesSearchAndAliases() {
	f := newKnowledgeFixture()
	aliases := mocks.NewMockKnowledgeEntityAliasService(s.T())
	aliases.EXPECT().ListEntitiesWithAliases(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.ListKnowledgeEntitiesParams) (*ent.ListResult[rez.KnowledgeEntityWithAliases], error) {
			s.Require().Equal("check", params.Search)
			s.Require().True(params.WithLinkingAttributes)
			listed := []*rez.KnowledgeEntityWithAliases{f.withAliases(f.checkout, "provider-b", "Provider B", "checkout")}
			return &ent.ListResult[rez.KnowledgeEntityWithAliases]{Data: listed, Total: 1}, nil
		})
	_, api := humatest.New(s.T())
	handler := newKnowledgeGraphHandler(nil, aliases, nil)
	huma.Register(api, oapi.ListKnowledgeGraphEntities, handler.ListKnowledgeGraphEntities)

	response := api.Get("/knowledge/entities?search=check")

	s.Require().Equal(http.StatusOK, response.Code, response.Body.String())
	var body oapi.ListKnowledgeGraphEntitiesResponse
	s.Require().NoError(json.Unmarshal(response.Body.Bytes(), &body.Body))
	s.Require().Len(body.Body.Data, 1)
	attrs := body.Body.Data[0].Attributes
	s.Require().Equal("checkout", attrs.DisplayName)
	s.Require().Equal([]oapi.KnowledgeGraphLinkingAttribute{{Attribute: "service.name", Value: "checkout"}}, attrs.LinkingAttributes)
	s.Require().Len(attrs.Aliases, 1)
	s.Require().NotEqual(uuid.Nil, attrs.Aliases[0].Id)
	s.Require().Equal("entity", attrs.Aliases[0].Attributes.Kind)
	s.Require().Equal("provider-b", attrs.Aliases[0].Attributes.ResourceRef.Provider)
	s.Require().Equal("service:checkout", attrs.Aliases[0].Attributes.ResourceRef.ResourceRef)
	s.Require().Equal("Provider B", attrs.Aliases[0].IntegrationDisplayName)
	s.Require().Equal("provider-b", attrs.Aliases[0].Provider)
	s.Require().Equal("checkout", attrs.Aliases[0].Name)

	var raw struct {
		Data []struct {
			Attributes struct {
				State struct {
					Properties map[string]any `json:"properties"`
				} `json:"state"`
			} `json:"attributes"`
		} `json:"data"`
	}
	s.Require().NoError(json.Unmarshal(response.Body.Bytes(), &raw))
	s.Require().Len(raw.Data, 1)
	s.NotNil(raw.Data[0].Attributes.State.Properties, "clients read an entity's properties as an object: %s", response.Body.String())
}
