package apiv1

import (
	"context"

	rez "github.com/rezible/rezible"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type observationSourcesHandler struct {
	situations rez.SituationService
}

func newObservationSourcesHandler(situations rez.SituationService) *observationSourcesHandler {
	return &observationSourcesHandler{situations: situations}
}

func (h *observationSourcesHandler) SetObservationSourceAttention(ctx context.Context, request *oapi.SetObservationSourceAttentionRequest) (*oapi.SetObservationSourceAttentionResponse, error) {
	updated, setErr := h.situations.SetObservationSourceAttention(ctx, request.Id, request.Body.Attributes.Level)
	if setErr != nil {
		return nil, oapi.Error(ctx, "set observation source attention", setErr)
	}
	var response oapi.SetObservationSourceAttentionResponse
	response.Body.Data = oapi.ObservationSourceFromEnt(updated)
	return &response, nil
}
