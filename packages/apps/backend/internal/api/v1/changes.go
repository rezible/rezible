package apiv1

import (
	"context"

	rez "github.com/rezible/rezible"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type changesHandler struct {
	changePoints rez.ChangePointService
	proposals    rez.ChangeProposalService
}

func newChangesHandler(changePoints rez.ChangePointService, proposals rez.ChangeProposalService) *changesHandler {
	return &changesHandler{changePoints: changePoints, proposals: proposals}
}

func (h *changesHandler) ListChangeProposals(ctx context.Context, req *oapi.ListChangeProposalsRequest) (*oapi.ListChangeProposalsResponse, error) {
	params := rez.ListChangeProposalsParams{
		ListParams: req.ListParams(),
		State:      req.State,
	}
	results, listErr := h.proposals.ListProposals(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "failed to list change proposals", listErr)
	}
	return &oapi.ListChangeProposalsResponse{Body: oapi.ConvertPaginatedResultBody(results, oapi.ChangeProposalFromEnt)}, nil
}

func (h *changesHandler) GetChangeProposal(ctx context.Context, req *oapi.GetChangeProposalRequest) (*oapi.GetChangeProposalResponse, error) {
	proposal, getErr := h.proposals.GetProposal(ctx, req.Id)
	if getErr != nil {
		return nil, oapi.Error(ctx, "failed to get change proposal", getErr)
	}
	var resp oapi.GetChangeProposalResponse
	resp.Body.Data = oapi.ChangeProposalDetailFromEnt(proposal)
	return &resp, nil
}

func (h *changesHandler) ListRuntimeChanges(ctx context.Context, req *oapi.ListRuntimeChangesRequest) (*oapi.ListRuntimeChangesResponse, error) {
	params := rez.ListRuntimeChangesParams{
		ListParams: req.ListParams(),
		Kind:       req.Kind,
	}
	results, listErr := h.changePoints.ListRuntimeChanges(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "failed to list runtime changes", listErr)
	}
	return &oapi.ListRuntimeChangesResponse{Body: oapi.ConvertPaginatedResultBody(results, oapi.RuntimeChangeFromEnt)}, nil
}

func (h *changesHandler) GetRuntimeChange(ctx context.Context, req *oapi.GetRuntimeChangeRequest) (*oapi.GetRuntimeChangeResponse, error) {
	point, getErr := h.changePoints.GetRuntimeChange(ctx, req.Id)
	if getErr != nil {
		return nil, oapi.Error(ctx, "failed to get runtime change", getErr)
	}
	var resp oapi.GetRuntimeChangeResponse
	resp.Body.Data = oapi.RuntimeChangeDetailFromEnt(point)
	return &resp, nil
}
