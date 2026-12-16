package apiv1

import (
	"context"

	rez "github.com/rezible/rezible"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type entityHealthHandler struct {
	health rez.EntityHealthService
}

func newEntityHealthHandler(health rez.EntityHealthService) *entityHealthHandler {
	return &entityHealthHandler{health: health}
}

func (h *entityHealthHandler) GetEntityHealth(ctx context.Context, req *oapi.GetEntityHealthRequest) (*oapi.GetEntityHealthResponse, error) {
	var resp oapi.GetEntityHealthResponse

	scope := rez.EntityHealthScopeParams{EntityID: req.Id, EnvironmentID: req.EnvironmentId}
	health, getErr := h.health.GetEntityHealth(ctx, scope)
	if getErr != nil {
		return nil, oapi.Error(ctx, "get entity health", getErr)
	}
	resp.Body.Data = oapi.EntityHealthFromRez(health)

	return &resp, nil
}

func (h *entityHealthHandler) ListEntityHealthAssessments(ctx context.Context, req *oapi.ListEntityHealthAssessmentsRequest) (*oapi.ListEntityHealthAssessmentsResponse, error) {
	var resp oapi.ListEntityHealthAssessmentsResponse

	params := rez.ListEntityHealthAssessmentsParams{
		ListParams: req.ListParams(),
		Scope:      rez.EntityHealthScopeParams{EntityID: req.Id, EnvironmentID: req.EnvironmentId},
		CheckID:    optionalID(req.CheckId),
	}
	result, listErr := h.health.ListEntityHealthAssessments(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "list entity health assessments", listErr)
	}
	resp.Body = oapi.ConvertPaginatedResultBody(result, oapi.EntityHealthAssessmentFromEnt)

	return &resp, nil
}

func (h *entityHealthHandler) GetEntityHealthAssessment(ctx context.Context, req *oapi.GetEntityHealthAssessmentRequest) (*oapi.GetEntityHealthAssessmentResponse, error) {
	var resp oapi.GetEntityHealthAssessmentResponse

	detail, getErr := h.health.GetEntityHealthAssessment(ctx, req.Id)
	if getErr != nil {
		return nil, oapi.Error(ctx, "get entity health assessment", getErr)
	}
	resp.Body.Data = oapi.EntityHealthAssessmentDetailFromRez(detail)

	return &resp, nil
}

func (h *entityHealthHandler) GetEntityHealthProfile(ctx context.Context, req *oapi.GetEntityHealthProfileRequest) (*oapi.GetEntityHealthProfileResponse, error) {
	var resp oapi.GetEntityHealthProfileResponse

	scope := rez.EntityHealthScopeParams{EntityID: req.Id, EnvironmentID: req.EnvironmentId}
	view, getErr := h.health.GetEntityHealthProfile(ctx, scope)
	if getErr != nil {
		return nil, oapi.Error(ctx, "get entity health profile", getErr)
	}
	resp.Body.Data = oapi.EntityHealthProfileViewFromRez(view)

	return &resp, nil
}

func (h *entityHealthHandler) VerifyEntityHealthBinding(ctx context.Context, req *oapi.VerifyEntityHealthBindingRequest) (*oapi.VerifyEntityHealthBindingResponse, error) {
	var resp oapi.VerifyEntityHealthBindingResponse

	attrs := req.Body.Attributes
	params := rez.PreviewEntityHealthBindingParams{
		Scope:         rez.EntityHealthScopeParams{EntityID: req.Id, EnvironmentID: attrs.EnvironmentId},
		SegmentID:     attrs.SegmentId,
		IntegrationID: attrs.IntegrationId,
		Read:          attrs.Read.RequestErrorRatioRead(),
	}
	preview, previewErr := h.health.PreviewEntityHealthBinding(ctx, params)
	if previewErr != nil {
		return nil, oapi.Error(ctx, "verify entity health binding", previewErr)
	}
	resp.Body.Data = oapi.EntityHealthBindingPreviewFromRez(preview)

	return &resp, nil
}

func (h *entityHealthHandler) SaveEntityHealthProfile(ctx context.Context, req *oapi.SaveEntityHealthProfileRequest) (*oapi.SaveEntityHealthProfileResponse, error) {
	var resp oapi.SaveEntityHealthProfileResponse

	attrs := req.Body.Attributes
	params := rez.SaveEntityHealthProfileParams{
		Scope:           rez.EntityHealthScopeParams{EntityID: req.Id, EnvironmentID: attrs.EnvironmentId},
		ExpectedVersion: attrs.ExpectedVersion,
		Enabled:         attrs.Enabled,
		Checks:          make([]rez.SaveEntityHealthCheckParams, len(attrs.Checks)),
	}
	for i, check := range attrs.Checks {
		params.Checks[i] = rez.SaveEntityHealthCheckParams{
			ID:             check.Id,
			Name:           check.Name,
			Responsibility: check.Responsibility,
			SegmentID:      check.SegmentId,
			Config:         check.Config.HealthCheckConfig(),
			ScopeConfirmed: check.ScopeConfirmed,
		}
	}
	saved, saveErr := h.health.SaveEntityHealthProfile(ctx, params)
	if saveErr != nil {
		return nil, oapi.Error(ctx, "save entity health profile", saveErr)
	}
	resp.Body.Data = *oapi.EntityHealthProfileFromEnt(saved)

	return &resp, nil
}
