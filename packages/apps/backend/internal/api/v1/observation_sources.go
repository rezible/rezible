package apiv1

import (
	"context"

	rez "github.com/rezible/rezible"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type observationSourcesHandler struct {
	sources rez.ObservationSourceService
}

func newObservationSourcesHandler(sources rez.ObservationSourceService) *observationSourcesHandler {
	return &observationSourcesHandler{sources: sources}
}

func (h *observationSourcesHandler) SetObservationSourceAttention(ctx context.Context, request *oapi.SetObservationSourceAttentionRequest) (*oapi.SetObservationSourceAttentionResponse, error) {
	updated, setErr := h.sources.SetObservationSourceAttention(ctx, request.Id, request.Body.Attributes.Level)
	if setErr != nil {
		return nil, oapi.Error(ctx, "set observation source attention", setErr)
	}
	var response oapi.SetObservationSourceAttentionResponse
	response.Body.Data = oapi.ObservationSourceFromEnt(updated)
	return &response, nil
}
