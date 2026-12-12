package apiv1

import (
	"context"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/autowatchdefinition"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type watchesHandler struct {
	definitions rez.AutoWatchDefinitionService
	watches     rez.WatchService
}

func newWatchesHandler(definitions rez.AutoWatchDefinitionService, watches rez.WatchService) *watchesHandler {
	return &watchesHandler{definitions: definitions, watches: watches}
}

func (h *watchesHandler) ListAutoWatchDefinitions(ctx context.Context, req *oapi.ListAutoWatchDefinitionsRequest) (*oapi.ListAutoWatchDefinitionsResponse, error) {
	var resp oapi.ListAutoWatchDefinitionsResponse

	params := rez.ListAutoWatchDefinitionsParams{
		EntityID:      optionalID(req.EntityId),
		EnvironmentID: optionalID(req.EnvironmentId),
	}
	definitions, listErr := h.definitions.ListAutoWatchDefinitions(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "list auto watch definitions", listErr)
	}
	eligibility := h.definitions.AutoWatchDefinitionReadEligibility(ctx, definitions)
	resp.Body.Data = make([]oapi.AutoWatchDefinition, len(definitions))
	for i, definition := range definitions {
		resp.Body.Data[i] = oapi.AutoWatchDefinitionFromEnt(definition, eligibility[definition.ID])
	}
	resp.Body.ReadEstimate = oapi.AutoWatchReadEstimateFromWatches()

	return &resp, nil
}

func (h *watchesHandler) CreateAutoWatchDefinition(ctx context.Context, req *oapi.CreateAutoWatchDefinitionRequest) (*oapi.CreateAutoWatchDefinitionResponse, error) {
	var resp oapi.CreateAutoWatchDefinitionResponse

	attrs := req.Body.Attributes
	params := rez.CreateAutoWatchDefinitionParams{
		Title:     attrs.Title,
		Reasoning: attrs.Reasoning,
		Scope:     h.scopeParams(attrs.Scope),
		Check:     attrs.Check.DefinitionCheck(),
	}
	created, createErr := h.definitions.CreateAutoWatchDefinition(ctx, params)
	if createErr != nil {
		return nil, oapi.Error(ctx, "create auto watch definition", createErr)
	}
	resp.Body.Data = h.convertDefinition(ctx, created)

	return &resp, nil
}

func (h *watchesHandler) UpdateAutoWatchDefinition(ctx context.Context, req *oapi.UpdateAutoWatchDefinitionRequest) (*oapi.UpdateAutoWatchDefinitionResponse, error) {
	var resp oapi.UpdateAutoWatchDefinitionResponse

	attrs := req.Body.Attributes
	params := rez.UpdateAutoWatchDefinitionParams{
		Title:     attrs.Title,
		Reasoning: attrs.Reasoning,
		Scope:     h.scopeParams(attrs.Scope),
		Check:     attrs.Check.DefinitionCheck(),
	}
	updated, updateErr := h.definitions.UpdateAutoWatchDefinition(ctx, req.Id, params)
	if updateErr != nil {
		return nil, oapi.Error(ctx, "update auto watch definition", updateErr)
	}
	resp.Body.Data = h.convertDefinition(ctx, updated)

	return &resp, nil
}

func (h *watchesHandler) VerifyAutoWatchDefinition(ctx context.Context, req *oapi.VerifyAutoWatchDefinitionRequest) (*oapi.VerifyAutoWatchDefinitionResponse, error) {
	var resp oapi.VerifyAutoWatchDefinitionResponse

	verified, verifyErr := h.definitions.VerifyAutoWatchDefinition(ctx, req.Id)
	if verifyErr != nil {
		return nil, oapi.Error(ctx, "verify auto watch definition", verifyErr)
	}
	resp.Body.Data = h.convertDefinition(ctx, verified)

	return &resp, nil
}

func (h *watchesHandler) SetAutoWatchDefinitionMode(ctx context.Context, req *oapi.SetAutoWatchDefinitionModeRequest) (*oapi.SetAutoWatchDefinitionModeResponse, error) {
	var resp oapi.SetAutoWatchDefinitionModeResponse

	updated, setErr := h.definitions.SetAutoWatchDefinitionMode(ctx, req.Id, autowatchdefinition.Mode(req.Body.Attributes.Mode))
	if setErr != nil {
		return nil, oapi.Error(ctx, "set auto watch definition mode", setErr)
	}
	resp.Body.Data = h.convertDefinition(ctx, updated)

	return &resp, nil
}

func (h *watchesHandler) SetAutoWatchDefinitionEnabled(ctx context.Context, req *oapi.SetAutoWatchDefinitionEnabledRequest) (*oapi.SetAutoWatchDefinitionEnabledResponse, error) {
	var resp oapi.SetAutoWatchDefinitionEnabledResponse

	updated, setErr := h.definitions.SetAutoWatchDefinitionEnabled(ctx, req.Id, req.Body.Attributes.Enabled)
	if setErr != nil {
		return nil, oapi.Error(ctx, "set auto watch definition enabled", setErr)
	}
	resp.Body.Data = h.convertDefinition(ctx, updated)

	return &resp, nil
}

func (h *watchesHandler) convertDefinition(ctx context.Context, definition *ent.AutoWatchDefinition) oapi.AutoWatchDefinition {
	eligibility := h.definitions.AutoWatchDefinitionReadEligibility(ctx, []*ent.AutoWatchDefinition{definition})
	return oapi.AutoWatchDefinitionFromEnt(definition, eligibility[definition.ID])
}

func (h *watchesHandler) scopeParams(scope oapi.WatchScope) rez.WatchScopeParams {
	return rez.WatchScopeParams{EnvironmentID: scope.EnvironmentId, EntityID: scope.EntityId}
}

func (h *watchesHandler) ListWatches(ctx context.Context, req *oapi.ListWatchesRequest) (*oapi.ListWatchesResponse, error) {
	var resp oapi.ListWatchesResponse

	params := rez.ListWatchesParams{
		ListParams:            req.ListParams(),
		AutoWatchDefinitionID: optionalID(req.AutoWatchDefinitionId),
		EntityID:              optionalID(req.EntityId),
		EnvironmentID:         optionalID(req.EnvironmentId),
	}
	result, listErr := h.watches.ListWatches(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "list watches", listErr)
	}
	resp.Body = oapi.ConvertPaginatedResultBody(result, oapi.WatchFromEnt)

	return &resp, nil
}

func (h *watchesHandler) GetWatch(ctx context.Context, req *oapi.GetWatchRequest) (*oapi.GetWatchResponse, error) {
	var resp oapi.GetWatchResponse

	detail, getErr := h.watches.GetWatch(ctx, req.Id)
	if getErr != nil {
		return nil, oapi.Error(ctx, "get watch", getErr)
	}
	resp.Body.Data = oapi.WatchDetailFromRez(detail)

	return &resp, nil
}
