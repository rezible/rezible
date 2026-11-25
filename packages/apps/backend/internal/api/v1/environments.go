package apiv1

import (
	"context"

	"github.com/rezible/rezible/ent/environment"

	rez "github.com/rezible/rezible"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type environmentsHandler struct {
	environments rez.EnvironmentService
}

func newEnvironmentsHandler(environments rez.EnvironmentService) *environmentsHandler {
	return &environmentsHandler{environments: environments}
}

func (h *environmentsHandler) ListEnvironments(ctx context.Context, _ *oapi.ListEnvironmentsRequest) (*oapi.ListEnvironmentsResponse, error) {
	var resp oapi.ListEnvironmentsResponse

	environments, listErr := h.environments.ListEnvironments(ctx)
	if listErr != nil {
		return nil, oapi.Error(ctx, "failed to list environments", listErr)
	}
	resp.Body.Data = oapi.ConvertSlice(environments, oapi.EnvironmentFromEnt)

	return &resp, nil
}

func (h *environmentsHandler) CreateEnvironment(ctx context.Context, req *oapi.CreateEnvironmentRequest) (*oapi.CreateEnvironmentResponse, error) {
	var resp oapi.CreateEnvironmentResponse

	attrs := req.Body.Attributes
	params := rez.CreateEnvironmentParams{
		DisplayName:  attrs.DisplayName,
		IsProduction: attrs.IsProduction,
		WatchMode:    environment.WatchMode(attrs.WatchMode),
		Aliases:      attrs.Aliases,
	}
	created, createErr := h.environments.CreateEnvironment(ctx, params)
	if createErr != nil {
		return nil, oapi.Error(ctx, "failed to create environment", createErr)
	}
	resp.Body.Data = oapi.EnvironmentFromEnt(created)

	return &resp, nil
}

func (h *environmentsHandler) UpdateEnvironment(ctx context.Context, req *oapi.UpdateEnvironmentRequest) (*oapi.UpdateEnvironmentResponse, error) {
	var resp oapi.UpdateEnvironmentResponse

	attrs := req.Body.Attributes
	params := rez.UpdateEnvironmentParams{
		DisplayName:  attrs.DisplayName,
		IsProduction: attrs.IsProduction,
	}
	if attrs.WatchMode != nil {
		watchMode := environment.WatchMode(*attrs.WatchMode)
		params.WatchMode = &watchMode
	}
	updated, updateErr := h.environments.UpdateEnvironment(ctx, req.Id, params)
	if updateErr != nil {
		return nil, oapi.Error(ctx, "failed to update environment", updateErr)
	}
	resp.Body.Data = oapi.EnvironmentFromEnt(updated)

	return &resp, nil
}

func (h *environmentsHandler) ArchiveEnvironment(ctx context.Context, req *oapi.ArchiveEnvironmentRequest) (*oapi.ArchiveEnvironmentResponse, error) {
	var resp oapi.ArchiveEnvironmentResponse

	if archiveErr := h.environments.ArchiveEnvironment(ctx, req.Id); archiveErr != nil {
		return nil, oapi.Error(ctx, "failed to archive environment", archiveErr)
	}

	return &resp, nil
}

func (h *environmentsHandler) GetIntegrationEnvironmentSettings(ctx context.Context, req *oapi.GetIntegrationEnvironmentSettingsRequest) (*oapi.GetIntegrationEnvironmentSettingsResponse, error) {
	var resp oapi.GetIntegrationEnvironmentSettingsResponse

	settings, getErr := h.environments.GetIntegrationEnvironmentSettings(ctx, req.Id)
	if getErr != nil {
		return nil, oapi.Error(ctx, "failed to get integration environment settings", getErr)
	}
	resp.Body.Data = oapi.IntegrationEnvironmentSettingsFromRez(settings)

	return &resp, nil
}

func (h *environmentsHandler) AddEnvironmentAlias(ctx context.Context, req *oapi.AddEnvironmentAliasRequest) (*oapi.AddEnvironmentAliasResponse, error) {
	var resp oapi.AddEnvironmentAliasResponse

	updated, addErr := h.environments.AddEnvironmentAlias(ctx, req.Id, req.Body.Attributes.Value)
	if addErr != nil {
		return nil, oapi.Error(ctx, "failed to add environment alias", addErr)
	}
	resp.Body.Data = oapi.EnvironmentFromEnt(updated)

	return &resp, nil
}

func (h *environmentsHandler) RemoveEnvironmentAlias(ctx context.Context, req *oapi.RemoveEnvironmentAliasRequest) (*oapi.RemoveEnvironmentAliasResponse, error) {
	var resp oapi.RemoveEnvironmentAliasResponse

	if removeErr := h.environments.RemoveEnvironmentAlias(ctx, req.Id); removeErr != nil {
		return nil, oapi.Error(ctx, "failed to remove environment alias", removeErr)
	}

	return &resp, nil
}

func (h *environmentsHandler) CreateEnvironmentSegment(ctx context.Context, req *oapi.CreateEnvironmentSegmentRequest) (*oapi.CreateEnvironmentSegmentResponse, error) {
	var resp oapi.CreateEnvironmentSegmentResponse

	attrs := req.Body.Attributes
	params := rez.CreateEnvironmentSegmentParams{
		EnvironmentID: req.Id,
		ParentID:      attrs.ParentId,
		DisplayName:   attrs.DisplayName,
		Aliases:       attrs.Aliases,
	}
	created, createErr := h.environments.CreateEnvironmentSegment(ctx, params)
	if createErr != nil {
		return nil, oapi.Error(ctx, "failed to create environment segment", createErr)
	}
	resp.Body.Data = oapi.EnvironmentSegmentFromEnt(created)

	return &resp, nil
}

func (h *environmentsHandler) RenameEnvironmentSegment(ctx context.Context, req *oapi.RenameEnvironmentSegmentRequest) (*oapi.RenameEnvironmentSegmentResponse, error) {
	var resp oapi.RenameEnvironmentSegmentResponse

	renamed, renameErr := h.environments.RenameEnvironmentSegment(ctx, req.Id, req.Body.Attributes.DisplayName)
	if renameErr != nil {
		return nil, oapi.Error(ctx, "failed to rename environment segment", renameErr)
	}
	resp.Body.Data = oapi.EnvironmentSegmentFromEnt(renamed)

	return &resp, nil
}

func (h *environmentsHandler) ArchiveEnvironmentSegment(ctx context.Context, req *oapi.ArchiveEnvironmentSegmentRequest) (*oapi.ArchiveEnvironmentSegmentResponse, error) {
	var resp oapi.ArchiveEnvironmentSegmentResponse

	if archiveErr := h.environments.ArchiveEnvironmentSegment(ctx, req.Id); archiveErr != nil {
		return nil, oapi.Error(ctx, "failed to archive environment segment", archiveErr)
	}

	return &resp, nil
}

func (h *environmentsHandler) AddEnvironmentSegmentAlias(ctx context.Context, req *oapi.AddEnvironmentSegmentAliasRequest) (*oapi.AddEnvironmentSegmentAliasResponse, error) {
	var resp oapi.AddEnvironmentSegmentAliasResponse

	updated, addErr := h.environments.AddEnvironmentSegmentAlias(ctx, req.Id, req.Body.Attributes.Value)
	if addErr != nil {
		return nil, oapi.Error(ctx, "failed to add environment segment alias", addErr)
	}
	resp.Body.Data = oapi.EnvironmentSegmentFromEnt(updated)

	return &resp, nil
}

func (h *environmentsHandler) SetIntegrationDefaultEnvironment(ctx context.Context, req *oapi.SetIntegrationDefaultEnvironmentRequest) (*oapi.SetIntegrationDefaultEnvironmentResponse, error) {
	var resp oapi.SetIntegrationDefaultEnvironmentResponse

	settings, setErr := h.environments.SetIntegrationDefaultEnvironment(ctx, req.Id, req.Body.Attributes.EnvironmentId)
	if setErr != nil {
		return nil, oapi.Error(ctx, "failed to set integration default environment", setErr)
	}
	resp.Body.Data = oapi.IntegrationEnvironmentSettingsFromRez(settings)

	return &resp, nil
}
