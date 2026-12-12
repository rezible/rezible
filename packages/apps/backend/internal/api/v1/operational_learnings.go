package apiv1

import (
	"context"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	ol "github.com/rezible/rezible/ent/operationallearning"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type operationalLearningsHandler struct {
	learnings rez.OperationalLearningService
}

func newOperationalLearningsHandler(learnings rez.OperationalLearningService) *operationalLearningsHandler {
	return &operationalLearningsHandler{learnings: learnings}
}

func (h *operationalLearningsHandler) ListOperationalLearnings(ctx context.Context, req *oapi.ListOperationalLearningsRequest) (*oapi.ListOperationalLearningsResponse, error) {
	var resp oapi.ListOperationalLearningsResponse

	params := rez.ListOperationalLearningsParams{
		ListParams:     req.ListParams(),
		EntityID:       optionalID(req.EntityId),
		RelationshipID: optionalID(req.RelationshipId),
		SituationID:    optionalID(req.SituationId),
		Statuses:       req.Status,
	}
	result, listErr := h.learnings.ListOperationalLearnings(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "failed to list operational learnings", listErr)
	}
	resp.Body = oapi.ConvertPaginatedResultBody(result, oapi.OperationalLearningFromEnt)

	return &resp, nil
}

func (h *operationalLearningsHandler) CreateOperationalLearning(ctx context.Context, req *oapi.CreateOperationalLearningRequest) (*oapi.CreateOperationalLearningResponse, error) {
	var resp oapi.CreateOperationalLearningResponse

	params := rez.CreateOperationalLearningParams{
		OperationalLearningContent: operationalLearningContent(req.Body.Attributes),
		Origin:                     ol.OriginHuman,
	}
	created, createErr := h.learnings.CreateOperationalLearning(ctx, params)
	if createErr != nil {
		return nil, oapi.Error(ctx, "failed to create operational learning", createErr)
	}
	resp.Body.Data = oapi.OperationalLearningFromEnt(created)

	return &resp, nil
}

func (h *operationalLearningsHandler) GetOperationalLearning(ctx context.Context, req *oapi.GetOperationalLearningRequest) (*oapi.GetOperationalLearningResponse, error) {
	var resp oapi.GetOperationalLearningResponse

	learning, getErr := h.learnings.GetOperationalLearning(ctx, req.Id)
	if getErr != nil {
		return nil, oapi.Error(ctx, "failed to get operational learning", getErr)
	}
	resp.Body.Data = oapi.OperationalLearningFromEnt(learning)

	return &resp, nil
}

func (h *operationalLearningsHandler) ConfirmOperationalLearning(ctx context.Context, req *oapi.ConfirmOperationalLearningRequest) (*oapi.ConfirmOperationalLearningResponse, error) {
	var resp oapi.ConfirmOperationalLearningResponse

	confirmed, confirmErr := h.learnings.ConfirmOperationalLearning(ctx, req.Id)
	if confirmErr != nil {
		return nil, oapi.Error(ctx, "failed to confirm operational learning", confirmErr)
	}
	resp.Body.Data = oapi.OperationalLearningFromEnt(confirmed)

	return &resp, nil
}

func (h *operationalLearningsHandler) SupersedeOperationalLearning(ctx context.Context, req *oapi.SupersedeOperationalLearningRequest) (*oapi.SupersedeOperationalLearningResponse, error) {
	var resp oapi.SupersedeOperationalLearningResponse

	params := rez.SupersedeOperationalLearningParams{
		ID:      req.Id,
		Content: operationalLearningContent(req.Body.Attributes),
	}
	replacement, supersedeErr := h.learnings.SupersedeOperationalLearning(ctx, params)
	if supersedeErr != nil {
		return nil, oapi.Error(ctx, "failed to supersede operational learning", supersedeErr)
	}
	resp.Body.Data = oapi.OperationalLearningFromEnt(replacement)

	return &resp, nil
}

func (h *operationalLearningsHandler) RetireOperationalLearning(ctx context.Context, req *oapi.RetireOperationalLearningRequest) (*oapi.RetireOperationalLearningResponse, error) {
	var resp oapi.RetireOperationalLearningResponse

	params := rez.RetireOperationalLearningParams{ID: req.Id, Reason: req.Body.Attributes.Reason}
	retired, retireErr := h.learnings.RetireOperationalLearning(ctx, params)
	if retireErr != nil {
		return nil, oapi.Error(ctx, "failed to retire operational learning", retireErr)
	}
	resp.Body.Data = oapi.OperationalLearningFromEnt(retired)

	return &resp, nil
}

func (h *operationalLearningsHandler) AcceptProposedOperationalLearning(ctx context.Context, req *oapi.AcceptProposedOperationalLearningRequest) (*oapi.AcceptProposedOperationalLearningResponse, error) {
	var resp oapi.AcceptProposedOperationalLearningResponse

	params := rez.AcceptProposedOperationalLearningParams{ID: req.Id, ExpectedBody: req.Body.Attributes.ProposedBody}
	replacement, acceptErr := h.learnings.AcceptProposedOperationalLearning(ctx, params)
	if acceptErr != nil {
		return nil, oapi.Error(ctx, "failed to accept proposed operational learning", acceptErr)
	}
	resp.Body.Data = oapi.OperationalLearningFromEnt(replacement)

	return &resp, nil
}

func (h *operationalLearningsHandler) FlagOperationalLearning(ctx context.Context, req *oapi.FlagOperationalLearningRequest) (*oapi.FlagOperationalLearningResponse, error) {
	var resp oapi.FlagOperationalLearningResponse

	params := rez.FlagOperationalLearningParams{
		ID:           req.Id,
		Rationale:    req.Body.Attributes.Rationale,
		ProposedBody: req.Body.Attributes.ProposedBody,
	}
	flagged, flagErr := h.learnings.FlagOperationalLearning(ctx, params)
	if flagErr != nil {
		return nil, oapi.Error(ctx, "failed to flag operational learning", flagErr)
	}
	resp.Body.Data = oapi.OperationalLearningFromEnt(flagged)

	return &resp, nil
}

func (h *operationalLearningsHandler) RecallOperationalMemory(ctx context.Context, req *oapi.RecallOperationalMemoryRequest) (*oapi.RecallOperationalMemoryResponse, error) {
	var resp oapi.RecallOperationalMemoryResponse

	attrs := req.Body.Attributes
	params := rez.RecallOperationalMemoryParams{
		EntityIDs:           attrs.KnowledgeEntityIds,
		IncludeDependencies: attrs.IncludeDependencies,
		RelationshipIDs:     attrs.KnowledgeRelationshipIds,
		EnvironmentID:       attrs.EnvironmentId,
		Query:               attrs.Query,
		Kinds:               attrs.Kinds,
		IncludeInactive:     attrs.IncludeInactive,
		Limit:               attrs.Limit,
	}
	recalled, recallErr := h.learnings.RecallOperationalMemory(ctx, params)
	if recallErr != nil {
		return nil, oapi.Error(ctx, "failed to recall operational memory", recallErr)
	}
	resp.Body.Data = oapi.ConvertSlice(recalled.Learnings, oapi.RecalledOperationalLearningFromRez)
	resp.Body.Cut = recalled.Cut

	return &resp, nil
}

func operationalLearningContent(attrs oapi.OperationalLearningContentAttributes) rez.OperationalLearningContent {
	content := rez.OperationalLearningContent{
		Kind:                    attrs.Kind,
		Body:                    attrs.Body,
		EnvironmentID:           attrs.EnvironmentId,
		ApplicabilityConditions: attrs.ApplicabilityConditions,
		PlaybookID:              attrs.PlaybookId,
		Subjects:                make([]rez.OperationalLearningSubjectRef, len(attrs.Subjects)),
	}
	for index, subject := range attrs.Subjects {
		content.Subjects[index] = rez.OperationalLearningSubjectRef{EntityID: subject.KnowledgeEntityId, RelationshipID: subject.KnowledgeRelationshipId}
	}
	return content
}

func optionalID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
