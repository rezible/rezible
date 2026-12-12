package apiv1

import (
	"context"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/situation"
	"github.com/rezible/rezible/pkg/errs"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type situationsHandler struct {
	*baseHandler
	situations rez.SituationService
	briefs     rez.SituationBriefService
	notices    rez.SituationNoticeService
	outcomes   rez.OutcomeVerificationService
}

func newSituationsHandler(bh *baseHandler, situations rez.SituationService, briefs rez.SituationBriefService, notices rez.SituationNoticeService, outcomes rez.OutcomeVerificationService) *situationsHandler {
	return &situationsHandler{baseHandler: bh, situations: situations, briefs: briefs, notices: notices, outcomes: outcomes}
}

// situationID resolves a situation's UUID, or its number reference to the situation's UUID.
func (h *situationsHandler) situationID(ctx context.Context, id oapi.FlexibleId) (uuid.UUID, error) {
	if !id.IsKey {
		return id.UUID, nil
	}
	number, isReference := ent.ParseSituationReference(id.Key)
	if !isReference {
		return uuid.Nil, errs.ErrNotFound
	}
	referenced, getErr := h.situations.GetSituation(ctx, situation.Number(number))
	if getErr != nil {
		return uuid.Nil, getErr
	}
	return referenced.ID, nil
}

// describe converts the situation, with its observations described.
func (h *situationsHandler) describe(ctx context.Context, id uuid.UUID) (oapi.Situation, error) {
	detail, describeErr := h.situations.DescribeSituation(ctx, id)
	if describeErr != nil {
		return oapi.Situation{}, oapi.Error(ctx, "describe situation", describeErr)
	}
	return oapi.SituationFromRez(detail), nil
}

func (h *situationsHandler) ListSituations(ctx context.Context, request *oapi.ListSituationsRequest) (*oapi.ListSituationsResponse, error) {
	params := rez.ListSituationsParams{ListParams: request.ListParams()}
	params.Search = request.Search
	for _, stage := range request.Stage {
		params.Stages = append(params.Stages, rez.SituationStage(stage))
	}
	if request.Muted.IsSet {
		params.Muted = &request.Muted.Value
	}
	if !request.OpenedAfter.IsZero() {
		params.OpenedAfter = &request.OpenedAfter
	}
	if request.Environment != uuid.Nil {
		params.EnvironmentID = &request.Environment
	}
	result, listErr := h.situations.ListSituations(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "failed to list situations", listErr)
	}
	return &oapi.ListSituationsResponse{Body: oapi.ConvertPaginatedResultBody(result, oapi.SituationSummaryFromRez)}, nil
}

func (h *situationsHandler) GetSituation(ctx context.Context, request *oapi.GetSituationRequest) (*oapi.GetSituationResponse, error) {
	var response oapi.GetSituationResponse
	id, idErr := h.situationID(ctx, request.Id)
	if idErr != nil {
		return nil, oapi.Error(ctx, "failed to get situation", idErr)
	}
	described, describeErr := h.describe(ctx, id)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) GetSituationBrief(ctx context.Context, request *oapi.GetSituationBriefRequest) (*oapi.GetSituationBriefResponse, error) {
	brief, getErr := h.briefs.GetSituationBrief(ctx, request.Id)
	if getErr != nil {
		return nil, oapi.Error(ctx, "failed to get situation brief", getErr)
	}
	var response oapi.GetSituationBriefResponse
	response.Body.Data = oapi.SituationBriefFromRez(brief)
	return &response, nil
}

func (h *situationsHandler) ReportSituation(ctx context.Context, request *oapi.ReportSituationRequest) (*oapi.ReportSituationResponse, error) {
	attributes := request.Body.Attributes
	params := rez.ReportSituationParams{
		Title:           attributes.Title,
		Description:     attributes.Description,
		EnvironmentID:   attributes.EnvironmentId,
		ServiceEntityID: attributes.ServiceId,
	}
	reported, reportErr := h.situations.ReportSituation(ctx, params)
	if reportErr != nil {
		return nil, oapi.Error(ctx, "failed to report situation", reportErr)
	}
	var response oapi.ReportSituationResponse
	described, describeErr := h.describe(ctx, reported.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) RaiseSituation(ctx context.Context, request *oapi.RaiseSituationRequest) (*oapi.RaiseSituationResponse, error) {
	params := rez.RaiseSituationParams{StartInvestigation: true}
	raised, raiseErr := h.situations.RaiseSituation(ctx, request.Id, params)
	if raiseErr != nil {
		return nil, oapi.Error(ctx, "failed to raise situation", raiseErr)
	}
	var response oapi.RaiseSituationResponse
	described, describeErr := h.describe(ctx, raised.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) StartSituationInvestigation(ctx context.Context, request *oapi.StartSituationInvestigationRequest) (*oapi.StartSituationInvestigationResponse, error) {
	started, startErr := h.situations.StartSituationInvestigation(ctx, request.Id)
	if startErr != nil {
		return nil, oapi.Error(ctx, "failed to start situation investigation", startErr)
	}
	var response oapi.StartSituationInvestigationResponse
	described, describeErr := h.describe(ctx, started.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) SetSituationMute(ctx context.Context, request *oapi.SetSituationMuteRequest) (*oapi.SetSituationMuteResponse, error) {
	updated, changeErr := h.situations.SetSituationMute(ctx, request.Id, &rez.SituationMute{Reason: request.Body.Attributes.Reason})
	if changeErr != nil {
		return nil, oapi.Error(ctx, "set situation mute", changeErr)
	}
	var response oapi.SetSituationMuteResponse
	described, describeErr := h.describe(ctx, updated.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) ClearSituationMute(ctx context.Context, request *oapi.ClearSituationMuteRequest) (*oapi.ClearSituationMuteResponse, error) {
	updated, changeErr := h.situations.SetSituationMute(ctx, request.Id, nil)
	if changeErr != nil {
		return nil, oapi.Error(ctx, "clear situation mute", changeErr)
	}
	var response oapi.ClearSituationMuteResponse
	described, describeErr := h.describe(ctx, updated.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) SetSituationHold(ctx context.Context, request *oapi.SetSituationHoldRequest) (*oapi.SetSituationHoldResponse, error) {
	updated, changeErr := h.situations.SetSituationHold(ctx, request.Id, &rez.SituationHold{Until: request.Body.Attributes.Until})
	if changeErr != nil {
		return nil, oapi.Error(ctx, "set situation hold", changeErr)
	}
	var response oapi.SetSituationHoldResponse
	described, describeErr := h.describe(ctx, updated.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) ClearSituationHold(ctx context.Context, request *oapi.ClearSituationHoldRequest) (*oapi.ClearSituationHoldResponse, error) {
	updated, changeErr := h.situations.SetSituationHold(ctx, request.Id, nil)
	if changeErr != nil {
		return nil, oapi.Error(ctx, "clear situation hold", changeErr)
	}
	var response oapi.ClearSituationHoldResponse
	described, describeErr := h.describe(ctx, updated.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) CloseSituation(ctx context.Context, request *oapi.CloseSituationRequest) (*oapi.CloseSituationResponse, error) {
	params := rez.CloseSituationParams{Note: request.Body.Attributes.Note}
	updated, changeErr := h.situations.CloseSituation(ctx, request.Id, params)
	if changeErr != nil {
		return nil, oapi.Error(ctx, "close situation", changeErr)
	}
	var response oapi.CloseSituationResponse
	described, describeErr := h.describe(ctx, updated.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) MergeSituation(ctx context.Context, request *oapi.MergeSituationRequest) (*oapi.MergeSituationResponse, error) {
	params := rez.MergeSituationsParams{
		SourceID:    request.Id,
		TargetID:    request.Body.Attributes.TargetId,
		Explanation: request.Body.Attributes.Explanation,
	}
	updated, changeErr := h.situations.MergeSituations(ctx, params)
	if changeErr != nil {
		return nil, oapi.Error(ctx, "merge situation", changeErr)
	}
	var response oapi.MergeSituationResponse
	described, describeErr := h.describe(ctx, updated.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) RetrySituationNotice(ctx context.Context, request *oapi.RetrySituationNoticeRequest) (*oapi.RetrySituationNoticeResponse, error) {
	if retryErr := h.notices.RetrySituationNotices(ctx, request.Id); retryErr != nil {
		return nil, oapi.Error(ctx, "retry situation notice", retryErr)
	}
	updated, getErr := h.situations.GetSituation(ctx, situation.ID(request.Id))
	if getErr != nil {
		return nil, oapi.Error(ctx, "get situation", getErr)
	}
	var response oapi.RetrySituationNoticeResponse
	described, describeErr := h.describe(ctx, updated.ID)
	if describeErr != nil {
		return nil, describeErr
	}
	response.Body.Data = described
	return &response, nil
}

func (h *situationsHandler) ListSituationJudgments(ctx context.Context, request *oapi.ListSituationJudgmentsRequest) (*oapi.ListSituationJudgmentsResponse, error) {
	params := rez.ListSituationJudgmentsParams{ListParams: request.ListParams(), SituationID: request.Id}
	result, listErr := h.situations.ListSituationJudgments(ctx, params)
	if listErr != nil {
		return nil, oapi.Error(ctx, "list situation judgments", listErr)
	}
	return &oapi.ListSituationJudgmentsResponse{Body: oapi.ConvertPaginatedResultBody(result, oapi.SituationJudgmentHistoryItemFromEnt)}, nil
}

func (h *situationsHandler) ListSituationActions(ctx context.Context, request *oapi.ListSituationActionsRequest) (*oapi.ListSituationActionsResponse, error) {
	actions, listErr := h.situations.ListSituationActions(ctx, request.Id)
	if listErr != nil {
		return nil, oapi.Error(ctx, "list situation actions", listErr)
	}
	var response oapi.ListSituationActionsResponse
	response.Body.Data = oapi.ConvertSlice(actions, oapi.SituationActionFromEnt)
	return &response, nil
}

func (h *situationsHandler) RecordSituationAction(ctx context.Context, request *oapi.RecordSituationActionRequest) (*oapi.RecordSituationActionResponse, error) {
	attrs := request.Body.Attributes
	params := rez.RecordSituationActionParams{
		Reference:        attrs.Reference,
		Kind:             attrs.Kind,
		Title:            attrs.Title,
		Body:             attrs.Body,
		OccurredAt:       attrs.OccurredAt,
		Remedial:         attrs.Remedial,
		SubjectEntityIDs: attrs.SubjectEntityIds,
	}
	recorded, recordErr := h.situations.RecordSituationAction(ctx, request.Id, params)
	if recordErr != nil {
		return nil, oapi.Error(ctx, "record situation action", recordErr)
	}
	var response oapi.RecordSituationActionResponse
	response.Body.Data = oapi.SituationActionFromEnt(recorded)
	return &response, nil
}

func (h *situationsHandler) MarkSituationActionRemedial(ctx context.Context, request *oapi.MarkSituationActionRemedialRequest) (*oapi.MarkSituationActionRemedialResponse, error) {
	marked, markErr := h.situations.MarkSituationActionRemedial(ctx, request.Id, request.ActionId)
	if markErr != nil {
		return nil, oapi.Error(ctx, "mark situation action remedial", markErr)
	}
	var response oapi.MarkSituationActionRemedialResponse
	response.Body.Data = oapi.SituationActionFromEnt(marked)
	return &response, nil
}

func (h *situationsHandler) ListSituationOutcomes(ctx context.Context, request *oapi.ListSituationOutcomesRequest) (*oapi.ListSituationOutcomesResponse, error) {
	listed, listErr := h.outcomes.ListSituationOutcomes(ctx, request.Id)
	if listErr != nil {
		return nil, oapi.Error(ctx, "list situation outcomes", listErr)
	}
	var response oapi.ListSituationOutcomesResponse
	response.Body = oapi.SituationOutcomesFromRez(listed)
	return &response, nil
}

func (h *situationsHandler) SetSituationOutcome(ctx context.Context, request *oapi.SetSituationOutcomeRequest) (*oapi.SetSituationOutcomeResponse, error) {
	attrs := request.Body.Attributes
	params := rez.SetSituationOutcomeParams{Verdict: attrs.RecoveryVerdict, Summary: attrs.Summary}
	stated, setErr := h.outcomes.SetSituationOutcome(ctx, request.Id, params)
	if setErr != nil {
		return nil, oapi.Error(ctx, "set situation outcome", setErr)
	}
	var response oapi.SetSituationOutcomeResponse
	response.Body.Data = oapi.SituationOutcomeFromEnt(stated)
	return &response, nil
}
