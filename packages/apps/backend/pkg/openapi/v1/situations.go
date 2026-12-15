package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	entincident "github.com/rezible/rezible/ent/incident"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/situation"
	"github.com/rezible/rezible/ent/situationaction"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/pkg/openapi"
)

type SituationsHandler interface {
	ListSituations(context.Context, *ListSituationsRequest) (*ListSituationsResponse, error)
	GetSituation(context.Context, *GetSituationRequest) (*GetSituationResponse, error)
	GetSituationBrief(context.Context, *GetSituationBriefRequest) (*GetSituationBriefResponse, error)
	ReportSituation(context.Context, *ReportSituationRequest) (*ReportSituationResponse, error)
	RaiseSituation(context.Context, *RaiseSituationRequest) (*RaiseSituationResponse, error)
	StartSituationInvestigation(context.Context, *StartSituationInvestigationRequest) (*StartSituationInvestigationResponse, error)
	ListSituationJudgments(context.Context, *ListSituationJudgmentsRequest) (*ListSituationJudgmentsResponse, error)
	CloseSituation(context.Context, *CloseSituationRequest) (*CloseSituationResponse, error)
	MergeSituation(context.Context, *MergeSituationRequest) (*MergeSituationResponse, error)
	RetrySituationNotice(context.Context, *RetrySituationNoticeRequest) (*RetrySituationNoticeResponse, error)

	SetSituationMute(context.Context, *SetSituationMuteRequest) (*SetSituationMuteResponse, error)
	ClearSituationMute(context.Context, *ClearSituationMuteRequest) (*ClearSituationMuteResponse, error)

	SetSituationHold(context.Context, *SetSituationHoldRequest) (*SetSituationHoldResponse, error)
	ClearSituationHold(context.Context, *ClearSituationHoldRequest) (*ClearSituationHoldResponse, error)

	// What was done during a situation and whether it recovered after it: its recorded actions and its measured
	// or stated recovery, each apart from the other.
	ListSituationActions(context.Context, *ListSituationActionsRequest) (*ListSituationActionsResponse, error)
	RecordSituationAction(context.Context, *RecordSituationActionRequest) (*RecordSituationActionResponse, error)
	MarkSituationActionRemedial(context.Context, *MarkSituationActionRemedialRequest) (*MarkSituationActionRemedialResponse, error)
	ListSituationOutcomes(context.Context, *ListSituationOutcomesRequest) (*ListSituationOutcomesResponse, error)
	SetSituationOutcome(context.Context, *SetSituationOutcomeRequest) (*SetSituationOutcomeResponse, error)
}

func (o operations) RegisterSituations(api huma.API) {
	huma.Register(api, ListSituations, o.ListSituations)
	huma.Register(api, GetSituation, o.GetSituation)
	huma.Register(api, GetSituationBrief, o.GetSituationBrief)
	huma.Register(api, ReportSituation, o.ReportSituation)
	huma.Register(api, RaiseSituation, o.RaiseSituation)
	huma.Register(api, StartSituationInvestigation, o.StartSituationInvestigation)
	huma.Register(api, ListSituationJudgments, o.ListSituationJudgments)
	huma.Register(api, CloseSituation, o.CloseSituation)
	huma.Register(api, MergeSituation, o.MergeSituation)
	huma.Register(api, RetrySituationNotice, o.RetrySituationNotice)

	huma.Register(api, SetSituationMute, o.SetSituationMute)
	huma.Register(api, ClearSituationMute, o.ClearSituationMute)

	huma.Register(api, SetSituationHold, o.SetSituationHold)
	huma.Register(api, ClearSituationHold, o.ClearSituationHold)

	huma.Register(api, ListSituationActions, o.ListSituationActions)
	huma.Register(api, RecordSituationAction, o.RecordSituationAction)
	huma.Register(api, MarkSituationActionRemedial, o.MarkSituationActionRemedial)
	huma.Register(api, ListSituationOutcomes, o.ListSituationOutcomes)
	huma.Register(api, SetSituationOutcome, o.SetSituationOutcome)
}

type (
	Situation struct {
		Id         uuid.UUID           `json:"id"`
		Attributes SituationAttributes `json:"attributes"`
	}

	SituationAttributes struct {
		SituationSummaryAttributes
		Observations      []SituationObservation      `json:"observations"`
		ObservationGroups []SituationObservationGroup `json:"observationGroups"`
		LatestJudgment    *SituationJudgment          `json:"latestJudgment,omitempty" doc:"Set when getting one situation"`
		Notices           []SituationNotice           `json:"notices"`
	}

	// SituationSummary is a situation as listed: its observations are counted, not included.
	SituationSummary struct {
		Id         uuid.UUID                  `json:"id"`
		Attributes SituationSummaryAttributes `json:"attributes"`
	}

	SituationSummaryAttributes struct {
		Reference                     string                `json:"reference"`
		Title                         string                `json:"title"`
		Summary                       string                `json:"summary"`
		Environment                   SituationEnvironment  `json:"environment" doc:"The environment of every one of its observations"`
		Stage                         string                `json:"stage" enum:"candidate,raised,closed"`
		OpenedAt                      time.Time             `json:"openedAt"`
		CreatedAt                     time.Time             `json:"createdAt" doc:"When watching began"`
		RaisedBy                      *SituationRaisedBy    `json:"raisedBy,omitempty"`
		RaisedAt                      *time.Time            `json:"raisedAt,omitempty"`
		MutedAt                       *time.Time            `json:"mutedAt,omitempty"`
		MuteReason                    *string               `json:"muteReason,omitempty" enum:"not_noteworthy,expected"`
		HoldUntil                     *time.Time            `json:"holdUntil,omitempty"`
		ClosedAt                      *time.Time            `json:"closedAt,omitempty"`
		CloseReason                   *string               `json:"closeReason,omitempty" enum:"closed,stabilized,expired,merged,dismissed"`
		MergedInto                    *SituationMergeTarget `json:"mergedInto,omitempty" doc:"Set when the situation was merged"`
		UpdatedAt                     time.Time             `json:"updatedAt"`
		LinkedIncidents               []SituationIncident   `json:"linkedIncidents"`
		InvestigationId               *uuid.UUID            `json:"investigationId,omitempty"`
		InvestigationNotStartedReason *string               `json:"investigationNotStartedReason,omitempty" enum:"automatic_limit,budget" doc:"Why it was raised without an investigation; set only while it has none"`
		ObservationCount              int                   `json:"observationCount"`
		DeclaredIncidentId            *uuid.UUID            `json:"declaredIncidentId,omitempty" doc:"The incident it was created for, when that incident was declared without a situation"`
	}

	SituationEnvironment struct {
		Id          uuid.UUID `json:"id"`
		DisplayName string    `json:"displayName"`
	}

	// SituationIncident is an incident linked to a situation.
	SituationIncident struct {
		Id        uuid.UUID `json:"id"`
		Reference string    `json:"reference"`
		Resolved  bool      `json:"resolved"`
	}

	// SituationMergeTarget is the situation a merged situation was merged into.
	SituationMergeTarget struct {
		Id        uuid.UUID `json:"id"`
		Reference string    `json:"reference"`
		Title     string    `json:"title"`
	}

	// SituationNotice is the chat message announcing the situation in one installation's channel.
	SituationNotice struct {
		ChannelId     string     `json:"channelId"`
		ChannelName   string     `json:"channelName,omitempty" doc:"The channel's name, once it is known"`
		Status        string     `json:"status" enum:"sending,posted,failed,skipped" doc:"sending while a post or edit is queued or running"`
		Permalink     string     `json:"permalink,omitempty"`
		Error         string     `json:"error,omitempty" doc:"Why delivery failed, or why the notice was skipped"`
		LastAttemptAt *time.Time `json:"lastAttemptAt,omitempty"`
	}

	SituationRaisedBy struct {
		UserId *uuid.UUID `json:"userId,omitempty"`
		Reason string     `json:"reason"`
	}

	SituationJudgmentHistoryItem struct {
		Id         uuid.UUID                          `json:"id"`
		Attributes SituationJudgmentHistoryAttributes `json:"attributes"`
	}

	SituationJudgmentHistoryAttributes struct {
		SituationJudgment
		Facts schematypes.SituationFacts `json:"facts"`
	}

	SituationJudgment struct {
		JudgedAt     time.Time         `json:"judgedAt"`
		Outcome      string            `json:"outcome" enum:"no_reason,needs_decision,raise"`
		Decision     string            `json:"decision" enum:"hold,raise"`
		Reasons      []SituationReason `json:"reasons"`
		CitedReasons []string          `json:"citedReasons"`
		Explanation  string            `json:"explanation"`
		Judge        string            `json:"judge"`
	}

	SituationReason struct {
		Reason string `json:"reason" enum:"linked_incident,watch_finding,breadth,novelty,persistence,past_incident"`
		Met    bool   `json:"met"`
		Hard   bool   `json:"hard"`
		Detail string `json:"detail"`
	}

	SituationObservationGroup struct {
		Id         uuid.UUID                           `json:"id"`
		Attributes SituationObservationGroupAttributes `json:"attributes"`
	}

	SituationObservationGroupAttributes struct {
		SituationId uuid.UUID `json:"situationId"`
		Title       string    `json:"title"`
		Body        string    `json:"body,omitempty"`
	}

	SituationObservation struct {
		Id                 uuid.UUID                   `json:"id"`
		ObservationGroupId *uuid.UUID                  `json:"observationGroupId,omitempty"`
		AttachedAt         time.Time                   `json:"attachedAt"`
		MatchExplanation   string                      `json:"matchExplanation,omitempty"`
		Kind               string                      `json:"kind" enum:"alert_episode,watch_finding,human_report"`
		RefId              uuid.UUID                   `json:"refId" doc:"The ID of what the observation is of, within its kind"`
		Title              string                      `json:"title"`
		Source             *SituationObservationSource `json:"source,omitempty" doc:"The observation source that produced it; absent for a one-off observation"`
		Severity           string                      `json:"severity" enum:"unknown,info,warning,critical"`
		Active             bool                        `json:"active"`
		StartedAt          time.Time                   `json:"startedAt"`
		FinishedAt         *time.Time                  `json:"finishedAt,omitempty"`
		EnvironmentId      uuid.UUID                   `json:"environmentId" doc:"The environment it happened in, which is its situation's"`
		SegmentId          *uuid.UUID                  `json:"segmentId" nullable:"true" doc:"The segment of its environment it happened in; null when none was stated"`
		Summary            string                      `json:"summary" doc:"One line describing its latest state"`
		Link               *SituationObservationLink   `json:"link,omitempty" doc:"The page describing its kind-specific detail"`
	}

	SituationObservationSource struct {
		Id        uuid.UUID                  `json:"id"`
		Attention ObservationSourceAttention `json:"attention"`
	}

	SituationObservationLink struct {
		Kind string    `json:"kind" enum:"alert_definition,service"`
		Id   uuid.UUID `json:"id"`
	}
)

// situationStage derives the stage from stored times.
func situationStage(s *ent.Situation) string {
	if s.ClosedAt != nil {
		return "closed"
	}
	if s.RaisedAt != nil {
		return "raised"
	}
	return "candidate"
}

func SituationObservationGroupFromEnt(g *ent.SituationObservationGroup) SituationObservationGroup {
	attrs := SituationObservationGroupAttributes{
		SituationId: g.SituationID,
		Title:       g.Title,
		Body:        g.Body,
	}
	return SituationObservationGroup{Id: g.ID, Attributes: attrs}
}

func SituationObservationFromRez(described rez.SituationDetailObservation) SituationObservation {
	o := described.Observation
	envelope := described.Envelope
	observation := SituationObservation{
		Id:                 o.ID,
		ObservationGroupId: o.ObservationGroupID,
		AttachedAt:         o.AttachedAt,
		MatchExplanation:   o.MatchExplanation,
		Kind:               string(envelope.Ref.Kind()),
		RefId:              envelope.Ref.ID(),
		Title:              envelope.Title,
		Severity:           string(envelope.Severity),
		Active:             envelope.Active,
		StartedAt:          envelope.StartedAt,
		FinishedAt:         envelope.FinishedAt,
		EnvironmentId:      envelope.EnvironmentID,
		SegmentId:          envelope.EnvironmentSegmentID,
		Summary:            envelope.Summary,
	}
	if source := envelope.Source; source != nil {
		observation.Source = &SituationObservationSource{
			Id:        source.ID,
			Attention: ObservationSourceAttention{Level: envelope.Attention.String(), SetAt: envelope.AttentionSetAt},
		}
	}
	if link := envelope.Link; link != nil {
		observation.Link = &SituationObservationLink{Kind: string(link.Kind), Id: link.ID}
	}
	return observation
}

func SituationFromRez(detail *rez.SituationDetail) Situation {
	s := detail.Situation
	attrs := SituationAttributes{
		SituationSummaryAttributes: situationSummaryAttributesFromEnt(s, len(detail.Observations)),
		Observations:               ConvertSlice(detail.Observations, SituationObservationFromRez),
		ObservationGroups:          ConvertSlice(s.Edges.ObservationGroups, SituationObservationGroupFromEnt),
		Notices:                    ConvertSlice(s.Edges.Notices, SituationNoticeFromEnt),
	}
	if len(s.Edges.Judgments) > 0 {
		attrs.LatestJudgment = new(SituationJudgmentFromEnt(s.Edges.Judgments[0]))
	}
	return Situation{Id: s.ID, Attributes: attrs}
}

func SituationSummaryFromRez(listed *rez.ListedSituation) SituationSummary {
	attrs := situationSummaryAttributesFromEnt(listed.Situation, listed.ObservationCount)
	return SituationSummary{Id: listed.Situation.ID, Attributes: attrs}
}

func situationSummaryAttributesFromEnt(s *ent.Situation, observationCount int) SituationSummaryAttributes {
	attrs := SituationSummaryAttributes{
		DeclaredIncidentId: s.DeclaredIncidentID,
		Reference:          s.Reference(),
		Title:              s.Title,
		Summary:            s.Summary,
		Environment:        SituationEnvironment{Id: s.EnvironmentID},
		Stage:              situationStage(s),
		OpenedAt:           s.OpenedAt,
		CreatedAt:          s.CreatedAt,
		RaisedAt:           s.RaisedAt,
		MutedAt:            s.MutedAt,
		HoldUntil:          s.HoldUntil,
		ClosedAt:           s.ClosedAt,
		UpdatedAt:          s.UpdatedAt,
		InvestigationId:    s.InvestigationID,
		LinkedIncidents:    make([]SituationIncident, len(s.Edges.Incidents)),
		ObservationCount:   observationCount,
	}
	for i, incident := range s.Edges.Incidents {
		attrs.LinkedIncidents[i] = SituationIncident{
			Id:        incident.ID,
			Reference: incident.Reference(),
			Resolved:  incident.ResponseState == entincident.ResponseStateResolved,
		}
	}
	if s.MuteReason != nil {
		attrs.MuteReason = new(s.MuteReason.String())
	}
	if s.CloseReason != nil {
		attrs.CloseReason = new(s.CloseReason.String())
	}
	if s.InvestigationNotStartedReason != nil && s.InvestigationID == nil {
		attrs.InvestigationNotStartedReason = new(s.InvestigationNotStartedReason.String())
	}
	if environment := s.Edges.Environment; environment != nil {
		attrs.Environment.DisplayName = environment.DisplayName
	}
	if target := s.Edges.MergedInto; target != nil {
		attrs.MergedInto = &SituationMergeTarget{Id: target.ID, Reference: target.Reference(), Title: target.Title}
	}
	if s.RaisedAt != nil {
		for _, action := range s.Edges.Actions {
			if action.Action == situationaction.ActionRaised {
				attrs.RaisedBy = &SituationRaisedBy{UserId: action.UserID, Reason: action.Reason}
				break
			}
		}
	}
	return attrs
}

func SituationNoticeFromEnt(n *ent.SituationNotice) SituationNotice {
	return SituationNotice{
		ChannelId:     n.ChannelID,
		ChannelName:   n.ChannelName,
		Status:        n.Status.String(),
		Permalink:     n.Permalink,
		Error:         n.Error,
		LastAttemptAt: n.LastAttemptAt,
	}
}

func SituationJudgmentFromEnt(j *ent.SituationJudgment) SituationJudgment {
	judgment := SituationJudgment{
		JudgedAt:     j.JudgedAt,
		Outcome:      j.Outcome.String(),
		Decision:     j.Decision.String(),
		Reasons:      make([]SituationReason, len(j.Reasons)),
		CitedReasons: make([]string, len(j.CitedReasons)),
		Explanation:  j.Explanation,
		Judge:        j.Judge,
	}
	for i, reason := range j.Reasons {
		judgment.Reasons[i] = SituationReason{
			Reason: string(reason.Reason),
			Met:    reason.Met,
			Hard:   reason.Hard,
			Detail: reason.Detail,
		}
	}
	for i, reason := range j.CitedReasons {
		judgment.CitedReasons[i] = string(reason)
	}
	return judgment
}

func SituationJudgmentHistoryItemFromEnt(j *ent.SituationJudgment) SituationJudgmentHistoryItem {
	attrs := SituationJudgmentHistoryAttributes{
		SituationJudgment: SituationJudgmentFromEnt(j),
		Facts:             j.Facts,
	}
	return SituationJudgmentHistoryItem{Id: j.ID, Attributes: attrs}
}

var situationsTags = []string{"Situations"}

var ListSituations = openapi.Operation{
	OperationID: "list-situations",
	Method:      http.MethodGet,
	Path:        "/situations",
	Summary:     "List Situations",
	Tags:        situationsTags,
	Errors:      ErrorCodes(),
}

type ListSituationsRequest struct {
	PaginationRequest
	Search      string              `query:"search" required:"false" nullable:"false"`
	Stage       []string            `query:"stage" required:"false" enum:"candidate,raised,closed"`
	Muted       OptionalParam[bool] `query:"muted" required:"false"`
	OpenedAfter time.Time           `query:"openedAfter" required:"false" format:"date-time"`
	Environment uuid.UUID           `query:"environment" required:"false" doc:"Only situations in this environment"`
}

type ListSituationsResponse PaginatedResponse[SituationSummary]

var GetSituation = openapi.Operation{
	OperationID: "get-situation",
	Method:      http.MethodGet,
	Path:        "/situations/{id}",
	Summary:     "Get Situation",
	Tags:        situationsTags,
	Errors:      ErrorCodes(),
}

type GetSituationRequest = FlexibleIdRequest
type GetSituationResponse ItemResponse[Situation]

// GetSituationBrief returns what Rezible states about a situation: its services, the changes before and after
// it opened, and what Rezible cannot see.
var GetSituationBrief = openapi.Operation{
	OperationID: "get-situation-brief",
	Method:      http.MethodGet,
	Path:        "/situations/{id}/brief",
	Summary:     "Get Situation Brief",
	Tags:        situationsTags,
	Errors:      ErrorCodes(),
}

type GetSituationBriefRequest IdRequest
type GetSituationBriefResponse ItemResponse[SituationBrief]

type (
	SituationBrief struct {
		Services    []SituationBriefService `json:"services" doc:"Matching services first, then by name, at most 10"`
		Environment SituationEnvironment    `json:"environment" doc:"The situation's environment"`
		Segments    []SituationSegment      `json:"segments" doc:"The distinct segments the situation's observations stated, sorted by path"`
		Changes     SituationBriefChanges   `json:"changes"`
		Unseen      []SituationBriefUnseen  `json:"unseen"`
	}

	SituationBriefService struct {
		EntityId           uuid.UUID                   `json:"entityId"`
		DisplayName        string                      `json:"displayName"`
		UnconfirmedMatches []SituationUnconfirmedMatch `json:"unconfirmedMatches"`
	}

	// SituationUnconfirmedMatch is a pending proposal that the service may be another one under another value of its
	// linking attribute.
	SituationUnconfirmedMatch struct {
		ProposalId  uuid.UUID `json:"proposalId"`
		Value       string    `json:"value"`
		EntityId    uuid.UUID `json:"entityId"`
		DisplayName string    `json:"displayName"`
		Rationale   string    `json:"rationale"`
	}

	SituationBriefChanges struct {
		Available         bool                           `json:"available" doc:"Whether any integration reports deployments"`
		UnavailableReason string                         `json:"unavailableReason"`
		Start             time.Time                      `json:"start"`
		OpenedAt          time.Time                      `json:"openedAt"`
		End               time.Time                      `json:"end"`
		Services          []SituationBriefServiceChanges `json:"services"`
	}

	SituationBriefServiceChanges struct {
		ServiceId         uuid.UUID                  `json:"serviceId"`
		UnavailableReason string                     `json:"unavailableReason" doc:"Why the service's changes could not be looked up; empty when they were"`
		Deployments       []SituationBriefDeployment `json:"deployments" doc:"In the situation's environment: same segment first, then may overlap, then other segment; within each, after the situation opened, then before it, each newest first"`
		OtherEnvironments []SituationBriefDeployment `json:"otherEnvironments" doc:"In other environments: after the situation opened, then before it, each newest first"`
		Limits            []string                   `json:"limits"`
	}

	SituationBriefDeployment struct {
		Id                       uuid.UUID            `json:"id" doc:"The deployment's change point"`
		DeployedAt               time.Time            `json:"deployedAt"`
		AfterOpened              bool                 `json:"afterOpened"`
		Environment              SituationEnvironment `json:"environment"`
		Segment                  *SituationSegment    `json:"segment,omitempty" doc:"Where in its environment it landed; absent when none was stated"`
		EnvironmentScopeRelation string               `json:"environmentScopeRelation" enum:"same,may_overlap,other_segment,different" doc:"How its environment and segment relate to the situation's environment and the segments the service was observed in; only same is the same running copy"`
		Status                   string               `json:"status"`
		Sha                      string               `json:"sha"`
		Version                  string               `json:"version"`
		Url                      string               `json:"url"`
		LatestEvidenceId         uuid.UUID            `json:"latestEvidenceId" doc:"The deployment's involvement evidence on the service, to cite"`
		RepositoryName           string               `json:"repositoryName"`
		// MergedChangesUnlinked says why merged changes cannot be linked; empty when they can.
		MergedChangesUnlinked string                       `json:"mergedChangesUnlinked" enum:",no_repository,repository_not_from_code_forge"`
		MergedChanges         []SituationBriefMergedChange `json:"mergedChanges"`
		MergedChangesCut      bool                         `json:"mergedChangesCut"`
		LinkageCoverage       string                       `json:"linkageCoverage" enum:",complete,partial_no_previous_deploy,partial_no_revision,partial_uninstalled,partial_truncated,rollback" doc:"How completely merged changes were attributed; empty until they were, or with no repository"`
	}

	SituationBriefMergedChange struct {
		Id       uuid.UUID `json:"id" doc:"The merged change's proposal"`
		Number   int       `json:"number"`
		Title    string    `json:"title"`
		Author   string    `json:"author"`
		MergedAt time.Time `json:"mergedAt"`
		Url      string    `json:"url"`
		Link     string    `json:"link" enum:"compare_range,exact_sha,window_fallback" doc:"compare_range: PR in the deployed commit range; exact_sha: deployed merge commit; window_fallback: merged into the default branch since the previous deployment"`
	}

	SituationBriefUnseen struct {
		Kind string `json:"kind" enum:"source_unavailable,services_cut,not_read"`
		Text string `json:"text"`
	}
)

// SituationSegment is a segment as facts show it.
type SituationSegment struct {
	Id   uuid.UUID `json:"id"`
	Path []string  `json:"path" doc:"The display names from the top segment down to this one"`
}

func SituationSegmentFromRez(segment rez.EnvironmentScopeSegment) SituationSegment {
	return SituationSegment{Id: segment.ID, Path: append([]string{}, segment.Path...)}
}

func situationSegmentFromRez(segment *rez.EnvironmentScopeSegment) *SituationSegment {
	if segment == nil {
		return nil
	}
	converted := SituationSegmentFromRez(*segment)
	return &converted
}

func SituationBriefFromRez(brief *rez.SituationBrief) SituationBrief {
	converted := SituationBrief{
		Services:    make([]SituationBriefService, len(brief.Services)),
		Environment: SituationEnvironment{Id: brief.Environment.ID, DisplayName: brief.Environment.DisplayName},
		Segments:    ConvertSlice(brief.Segments, SituationSegmentFromRez),
		Changes: SituationBriefChanges{
			Available:         brief.Changes.Available,
			UnavailableReason: brief.Changes.UnavailableReason,
			Start:             brief.Changes.Start,
			OpenedAt:          brief.Changes.OpenedAt,
			End:               brief.Changes.End,
			Services:          make([]SituationBriefServiceChanges, len(brief.Changes.Services)),
		},
		Unseen: make([]SituationBriefUnseen, len(brief.Unseen)),
	}
	for index, service := range brief.Services {
		converted.Services[index] = situationBriefServiceFromRez(service)
	}
	for index, changes := range brief.Changes.Services {
		converted.Changes.Services[index] = situationBriefServiceChangesFromRez(changes)
	}
	for index, unseen := range brief.Unseen {
		converted.Unseen[index] = SituationBriefUnseen{Kind: string(unseen.Kind), Text: unseen.Text}
	}
	return converted
}

func situationBriefServiceFromRez(service rez.BriefService) SituationBriefService {
	converted := SituationBriefService{
		EntityId:           service.Entity.ID,
		DisplayName:        service.Entity.State.DisplayName,
		UnconfirmedMatches: make([]SituationUnconfirmedMatch, len(service.UnconfirmedMatches)),
	}
	for index, match := range service.UnconfirmedMatches {
		converted.UnconfirmedMatches[index] = SituationUnconfirmedMatch{
			ProposalId:  match.ProposalID,
			Value:       match.Value,
			EntityId:    match.Entity.ID,
			DisplayName: match.Entity.State.DisplayName,
			Rationale:   match.Rationale,
		}
	}
	return converted
}

func situationBriefServiceChangesFromRez(changes rez.SituationBriefServiceChanges) SituationBriefServiceChanges {
	converted := SituationBriefServiceChanges{
		ServiceId:         changes.ServiceEntityID,
		UnavailableReason: changes.UnavailableReason,
		Deployments:       situationBriefDeploymentsFromRez(changes.Deployments),
		OtherEnvironments: situationBriefDeploymentsFromRez(changes.OtherEnvironments),
		Limits:            changes.Limits,
	}
	if converted.Limits == nil {
		converted.Limits = []string{}
	}
	return converted
}

func situationBriefDeploymentsFromRez(deployments []rez.ServiceDeployment) []SituationBriefDeployment {
	converted := make([]SituationBriefDeployment, len(deployments))
	for index, deployment := range deployments {
		converted[index] = situationBriefDeploymentFromRez(deployment)
	}
	return converted
}

func situationBriefDeploymentFromRez(deployment rez.ServiceDeployment) SituationBriefDeployment {
	converted := SituationBriefDeployment{
		Id:                       deployment.Deployment.ChangePoint.ID,
		DeployedAt:               deployment.DeployedAt,
		AfterOpened:              deployment.AfterOpened,
		Segment:                  situationSegmentFromRez(deployment.Segment),
		EnvironmentScopeRelation: string(deployment.Relation),
		Status:                   deployment.Status,
		Sha:                      deployment.Sha,
		Version:                  deployment.Version,
		Url:                      deployment.URL,
		LatestEvidenceId:         deployment.Deployment.Involvement.EvidenceID,
		RepositoryName:           deployment.RepositoryName,
		MergedChangesUnlinked:    string(deployment.MergedChangesUnlinked),
		MergedChanges:            make([]SituationBriefMergedChange, len(deployment.MergedChanges)),
		MergedChangesCut:         deployment.MergedChangesCut,
	}
	if coverage := deployment.LinkageCoverage; coverage != nil {
		converted.LinkageCoverage = string(*coverage)
	}
	if environment := deployment.Deployment.ChangePoint.Edges.Environment; environment != nil {
		converted.Environment = SituationEnvironment{Id: environment.ID, DisplayName: environment.DisplayName}
	}
	for index, change := range deployment.MergedChanges {
		proposal := change.Proposal
		converted.MergedChanges[index] = SituationBriefMergedChange{
			Id:     proposal.ID,
			Number: proposal.Number,
			Title:  proposal.Title,
			Author: proposal.Author,
			Link:   string(change.Link),
		}
		if proposal.MergedAt != nil {
			converted.MergedChanges[index].MergedAt = *proposal.MergedAt
		}
		if proposal.ExternalURL != nil {
			converted.MergedChanges[index].Url = *proposal.ExternalURL
		}
	}
	return converted
}

// ReportSituation opens a situation from a person's report, raised by them, without waiting for an alert.
var ReportSituation = openapi.Operation{
	OperationID: "report-situation",
	Method:      http.MethodPost,
	Path:        "/situations",
	Summary:     "Report Situation",
	Description: "Records the current user's report and opens a situation observing it, raised by them with its investigation started.",
	Tags:        situationsTags,
	Errors:      ErrorCodes(),
}

type ReportSituationAttributes struct {
	Title         string     `json:"title" minLength:"1" maxLength:"200"`
	Description   string     `json:"description,omitempty" maxLength:"4000"`
	EnvironmentId *uuid.UUID `json:"environmentId,omitempty" doc:"Any active environment; when absent, the organization's only production environment"`
	ServiceId     *uuid.UUID `json:"serviceId,omitempty" doc:"The service it is about, if known"`
}
type ReportSituationRequest RequestWithBodyAttributes[ReportSituationAttributes]
type ReportSituationResponse ItemResponse[Situation]

var RaiseSituation = openapi.Operation{
	OperationID: "raise-situation",
	Method:      http.MethodPost,
	Path:        "/situations/{id}/raise",
	Summary:     "Raise Situation",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type RaiseSituationRequest IdRequest
type RaiseSituationResponse ItemResponse[Situation]

var StartSituationInvestigation = openapi.Operation{
	OperationID: "start-situation-investigation",
	Method:      http.MethodPost,
	Path:        "/situations/{id}/investigation",
	Summary:     "Start Situation Investigation",
	Description: "Starts the investigation of an open, unmuted situation without raising it.",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type StartSituationInvestigationRequest IdRequest
type StartSituationInvestigationResponse ItemResponse[Situation]

var SetSituationMute = openapi.Operation{
	OperationID: "set-situation-mute",
	Method:      http.MethodPut,
	Path:        "/situations/{id}/mute",
	Summary:     "Set Situation Mute",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type SetSituationMuteAttributes struct {
	Reason situation.MuteReason `json:"reason" enum:"not_noteworthy,expected"`
}
type SetSituationMuteRequest IdRequestWithBody[SetSituationMuteAttributes]
type SetSituationMuteResponse ItemResponse[Situation]

var ClearSituationMute = openapi.Operation{
	OperationID: "clear-situation-mute",
	Method:      http.MethodDelete,
	Path:        "/situations/{id}/mute",
	Summary:     "Clear Situation Mute",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type ClearSituationMuteRequest IdRequest
type ClearSituationMuteResponse ItemResponse[Situation]

var SetSituationHold = openapi.Operation{
	OperationID: "set-situation-hold",
	Method:      http.MethodPut,
	Path:        "/situations/{id}/hold",
	Summary:     "Set Situation Hold",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type SetSituationHoldAttributes struct {
	Until *time.Time `json:"until,omitempty"`
}
type SetSituationHoldRequest IdRequestWithBody[SetSituationHoldAttributes]
type SetSituationHoldResponse ItemResponse[Situation]

var ClearSituationHold = openapi.Operation{
	OperationID: "clear-situation-hold",
	Method:      http.MethodDelete,
	Path:        "/situations/{id}/hold",
	Summary:     "Clear Situation Hold",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type ClearSituationHoldRequest IdRequest
type ClearSituationHoldResponse ItemResponse[Situation]

var CloseSituation = openapi.Operation{
	OperationID: "close-situation",
	Method:      http.MethodPost,
	Path:        "/situations/{id}/close",
	Summary:     "Close Situation",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type CloseSituationAttributes struct {
	Note string `json:"note,omitempty"`
}
type CloseSituationRequest IdRequestWithBody[CloseSituationAttributes]
type CloseSituationResponse ItemResponse[Situation]

var MergeSituation = openapi.Operation{
	OperationID: "merge-situation",
	Method:      http.MethodPost,
	Path:        "/situations/{id}/merge",
	Summary:     "Merge Situation",
	Tags:        situationsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type MergeSituationAttributes struct {
	TargetId    uuid.UUID `json:"targetId"`
	Explanation string    `json:"explanation,omitempty"`
}
type MergeSituationRequest IdRequestWithBody[MergeSituationAttributes]
type MergeSituationResponse ItemResponse[Situation]

// RetrySituationNotice delivers the situation's failed notices again. Any member may: it only repeats what
// the situation's state already asks for.
var RetrySituationNotice = openapi.Operation{
	OperationID: "retry-situation-notice",
	Method:      http.MethodPost,
	Path:        "/situations/{id}/notices/retry",
	Summary:     "Retry Situation Notice",
	Tags:        situationsTags,
	Errors:      ErrorCodes(),
}

type RetrySituationNoticeRequest IdRequest
type RetrySituationNoticeResponse ItemResponse[Situation]

var ListSituationJudgments = openapi.Operation{
	OperationID: "list-situation-judgments",
	Method:      http.MethodGet,
	Path:        "/situations/{id}/judgments",
	Summary:     "List Situation Judgments",
	Tags:        situationsTags,
	Errors:      ErrorCodes(),
}

type ListSituationJudgmentsRequest PaginatedIdRequest
type ListSituationJudgmentsResponse PaginatedResponse[SituationJudgmentHistoryItem]

func (o operations) RegisterSituationEnums(api huma.API) {
	registerEnumAlias[sae.ActionKind, situationActionKindSchema](api)
	registerEnumAlias[sae.ActionOrigin, situationActionOriginSchema](api)
	registerEnumAlias[sae.RemedialIntent, situationActionRemedialIntentSchema](api)
	registerEnumAlias[ov.RecoveryVerdict, situationRecoveryVerdictSchema](api)
}

type situationActionKindSchema sae.ActionKind

func (situationActionKindSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(sae.ActionKindValues)
}

type situationActionOriginSchema sae.ActionOrigin

func (situationActionOriginSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(sae.ActionOriginValues)
}

type situationActionRemedialIntentSchema sae.RemedialIntent

func (situationActionRemedialIntentSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(sae.RemedialIntentValues)
}

type situationRecoveryVerdictSchema ov.RecoveryVerdict

func (situationRecoveryVerdictSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(ov.RecoveryVerdictValues)
}

var situationOutcomesTags = []string{"Situations"}

type (
	SituationAction struct {
		Id         uuid.UUID                 `json:"id"`
		Attributes SituationActionAttributes `json:"attributes"`
	}

	SituationActionAttributes struct {
		Title          string                      `json:"title"`
		Body           string                      `json:"body,omitempty"`
		OccurredAt     time.Time                   `json:"occurredAt"`
		Kind           sae.ActionKind              `json:"kind"`
		Origin         sae.ActionOrigin            `json:"origin"`
		RemedialIntent sae.RemedialIntent          `json:"remedialIntent"`
		ChangePointId  *uuid.UUID                  `json:"changePointId,omitempty" doc:"The deployment an observed action is"`
		Author         *Expandable[UserAttributes] `json:"author,omitempty"`
		Subjects       []SituationActionSubject    `json:"subjects"`
	}

	SituationActionSubject struct {
		KnowledgeEntityId uuid.UUID `json:"knowledgeEntityId"`
		Label             string    `json:"label"`
	}

	SituationOutcome struct {
		Id         uuid.UUID                  `json:"id"`
		Attributes SituationOutcomeAttributes `json:"attributes"`
	}

	SituationOutcomeAttributes struct {
		// WatchId is the watch the verdict was measured from; unset for a stated verdict.
		WatchId         *uuid.UUID         `json:"watchId,omitempty"`
		ServiceEntityId *uuid.UUID         `json:"serviceEntityId,omitempty" doc:"The watched service of a measured verdict"`
		RecoveryVerdict ov.RecoveryVerdict `json:"recoveryVerdict"`
		Summary         string             `json:"summary"`
		EvaluatedAt     time.Time          `json:"evaluatedAt"`
	}
)

func SituationActionFromEnt(entry *ent.SystemAnalysisEntry) SituationAction {
	attrs := SituationActionAttributes{
		Title:         entry.Title,
		Body:          entry.Body,
		ChangePointId: entry.ChangePointID,
		Subjects:      []SituationActionSubject{},
	}
	if entry.OccurredAt != nil {
		attrs.OccurredAt = *entry.OccurredAt
	}
	if entry.ActionKind != nil {
		attrs.Kind = *entry.ActionKind
	}
	if entry.ActionOrigin != nil {
		attrs.Origin = *entry.ActionOrigin
	}
	if entry.RemedialIntent != nil {
		attrs.RemedialIntent = *entry.RemedialIntent
	}
	if entry.AuthorID != nil {
		attrs.Author = &Expandable[UserAttributes]{Id: *entry.AuthorID}
		if author := entry.Edges.Author; author != nil {
			attrs.Author.Attributes = new(UserFromEnt(author).Attributes)
		}
	}
	for _, subject := range entry.Edges.Subjects {
		if subject.KnowledgeEntityID == nil {
			continue
		}
		converted := SituationActionSubject{KnowledgeEntityId: *subject.KnowledgeEntityID}
		if entity := subject.Edges.KnowledgeEntity; entity != nil {
			converted.Label = entity.State.DisplayName
		}
		attrs.Subjects = append(attrs.Subjects, converted)
	}
	return SituationAction{Id: entry.ID, Attributes: attrs}
}

func SituationOutcomeFromEnt(verification *ent.OutcomeVerification) SituationOutcome {
	attrs := SituationOutcomeAttributes{
		WatchId:         verification.WatchID,
		RecoveryVerdict: verification.RecoveryVerdict,
		Summary:         verification.Summary,
		EvaluatedAt:     verification.EvaluatedAt,
	}
	if watch := verification.Edges.Watch; watch != nil {
		attrs.ServiceEntityId = watch.KnowledgeEntityID
	}
	return SituationOutcome{Id: verification.ID, Attributes: attrs}
}

var ListSituationActions = openapi.Operation{
	OperationID: "list-situation-actions",
	Method:      http.MethodGet,
	Path:        "/situations/{id}/actions",
	Summary:     "List Situation Actions",
	Description: "Lists the actions recorded during the situation, observed deployments and those responders recorded, each once, by when they were taken.",
	Tags:        situationOutcomesTags,
	Errors:      ErrorCodes(),
}

type ListSituationActionsRequest IdRequest
type ListSituationActionsResponse CollectionResponse[SituationAction]

var RecordSituationAction = openapi.Operation{
	OperationID: "record-situation-action",
	Method:      http.MethodPost,
	Path:        "/situations/{id}/actions",
	Summary:     "Record Situation Action",
	Description: "Records an action a responder took during the situation. A retry with the same reference records it once.",
	Tags:        situationOutcomesTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type RecordSituationActionAttributes struct {
	Kind       sae.ActionKind `json:"kind"`
	Title      string         `json:"title" minLength:"1"`
	Body       string         `json:"body,omitempty"`
	OccurredAt time.Time      `json:"occurredAt"`
	Remedial   bool           `json:"remedial,omitempty" doc:"Recorded as a fix for the situation"`
	Reference  *string        `json:"reference,omitempty" doc:"Identifies the request, so a retry records the action once"`
	// SubjectEntityIds are the entities the action affected.
	SubjectEntityIds []uuid.UUID `json:"subjectEntityIds,omitempty"`
}
type RecordSituationActionRequest IdRequestWithBody[RecordSituationActionAttributes]
type RecordSituationActionResponse ItemResponse[SituationAction]

var MarkSituationActionRemedial = openapi.Operation{
	OperationID: "mark-situation-action-remedial",
	Method:      http.MethodPost,
	Path:        "/situations/{id}/actions/{actionId}/remedial",
	Summary:     "Mark Situation Action Remedial",
	Description: "Records, in place, that a responder states the action was a fix.",
	Tags:        situationOutcomesTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type MarkSituationActionRemedialRequest struct {
	Id       uuid.UUID `path:"id"`
	ActionId uuid.UUID `path:"actionId"`
}
type MarkSituationActionRemedialResponse ItemResponse[SituationAction]

var ListSituationOutcomes = openapi.Operation{
	OperationID: "list-situation-outcomes",
	Method:      http.MethodGet,
	Path:        "/situations/{id}/outcomes",
	Summary:     "List Situation Outcomes",
	Description: "Lists the situation's recovery verdicts, those measured from its watches then one a responder stated, with where its verdict comes from. An unwatched situation nobody stated an outcome for is unknown by default, with no stored verdict.",
	Tags:        situationOutcomesTags,
	Errors:      ErrorCodes(),
}

type ListSituationOutcomesRequest IdRequest
type ListSituationOutcomesResponse struct {
	Body ListSituationOutcomesResponseBody
}
type ListSituationOutcomesResponseBody struct {
	Data                   []SituationOutcome  `json:"data" nullable:"false"`
	RecoverySource         string              `json:"recoverySource" enum:"measured,watch_pending,stated,default_unknown" doc:"Where the recovery verdict comes from: measured by the situation's watch, pending until the watch decides it, stated by a responder, or unknown by default"`
	DefaultRecoveryVerdict *ov.RecoveryVerdict `json:"defaultRecoveryVerdict,omitempty" doc:"Set only with the default_unknown source: the verdict no stored record states"`
}

func SituationOutcomesFromRez(listed *rez.SituationOutcomes) ListSituationOutcomesResponseBody {
	body := ListSituationOutcomesResponseBody{
		Data:           ConvertSlice(listed.Verifications, SituationOutcomeFromEnt),
		RecoverySource: string(listed.RecoverySource),
	}
	if body.Data == nil {
		body.Data = []SituationOutcome{}
	}
	if listed.RecoverySource == rez.SituationRecoveryDefaultUnknown {
		body.DefaultRecoveryVerdict = new(ov.RecoveryVerdictUnknown)
	}
	return body
}

var SetSituationOutcome = openapi.Operation{
	OperationID: "set-situation-outcome",
	Method:      http.MethodPut,
	Path:        "/situations/{id}/outcome",
	Summary:     "Set Situation Outcome",
	Description: "Records the recovery a responder states for a situation without a watch.",
	Tags:        situationOutcomesTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type SetSituationOutcomeAttributes struct {
	RecoveryVerdict ov.RecoveryVerdict `json:"recoveryVerdict"`
	Summary         string             `json:"summary,omitempty"`
}
type SetSituationOutcomeRequest IdRequestWithBody[SetSituationOutcomeAttributes]
type SetSituationOutcomeResponse ItemResponse[SituationOutcome]

type (
	SituationDigest struct {
		Situation SituationDigestHeader     `json:"situation"`
		Summary   string                    `json:"summary"`
		ClosedAt  *time.Time                `json:"closedAt,omitempty"`
		Brief     SituationBrief            `json:"brief" doc:"The situation's brief, with the same runtime changes in the same order as its page"`
		Report    *SituationDigestReport    `json:"report,omitempty" doc:"The investigation's latest completed report"`
		Findings  []SituationDigestFinding  `json:"findings"`
		Actions   []SituationAction         `json:"actions" doc:"The situation's actions, those of situations merged into it included, each once, oldest first"`
		Proposals []SituationDigestProposal `json:"proposals" doc:"Merged proposals linked to the brief's deployments, with the files their latest revision changed"`
		Learnings []LearningRef             `json:"learnings" doc:"Active learnings whose evidence is the situation"`
	}

	SituationDigestHeader struct {
		Id          uuid.UUID            `json:"id"`
		Reference   string               `json:"reference"`
		Title       string               `json:"title"`
		Stage       string               `json:"stage"`
		OpenedAt    time.Time            `json:"openedAt"`
		Environment SituationEnvironment `json:"environment"`
		Segments    []SituationSegment   `json:"segments"`
	}

	SituationDigestReport struct {
		Id         uuid.UUID                `json:"id"`
		Text       string                   `json:"text"`
		References []InvestigationReference `json:"references" doc:"The evidence, provider reads and learnings the report cites"`
	}

	SituationDigestFinding struct {
		Id         uuid.UUID                `json:"id"`
		Title      string                   `json:"title"`
		Body       string                   `json:"body"`
		References []InvestigationReference `json:"references" doc:"The evidence, provider reads and learnings the finding cites"`
	}

	SituationDigestProposal struct {
		Id           uuid.UUID `json:"id"`
		Number       int       `json:"number"`
		Title        string    `json:"title"`
		Url          string    `json:"url,omitempty"`
		BaseSha      string    `json:"baseSha"`
		HeadSha      string    `json:"headSha"`
		ChangedFiles []string  `json:"changedFiles"`
		FilesCut     bool      `json:"filesCut" doc:"Set when the provider reported more changed files than are listed"`
		TotalFiles   int       `json:"totalFiles"`
		RecordedAt   time.Time `json:"recordedAt"`
	}

	LearningRef struct {
		Id   uuid.UUID `json:"id"`
		Kind string    `json:"kind"`
		Body string    `json:"body"`
	}

	WatchOutcome struct {
		Id            uuid.UUID            `json:"id"`
		ChangePointId uuid.UUID            `json:"changePointId"`
		Mode          string               `json:"mode"`
		Status        string               `json:"status" doc:"The watch's current assessment, including a confirmed regression's recovery"`
		Environment   SituationEnvironment `json:"environment"`
		Outcome       *WatchOutcomeVerdict `json:"outcome,omitempty" doc:"The verified outcome; absent until one is verified"`
	}

	WatchOutcomeVerdict struct {
		RecoveryVerdict string    `json:"recoveryVerdict"`
		Summary         string    `json:"summary"`
		EvaluatedAt     time.Time `json:"evaluatedAt"`
	}
)

func SituationDigestFromRez(summary *rez.SituationSummary) SituationDigest {
	situation := summary.Situation
	converted := SituationDigest{
		Situation: situationDigestHeader(situation, summary.Brief.Segments),
		Summary:   situation.Summary,
		ClosedAt:  situation.ClosedAt,
		Brief:     SituationBriefFromRez(summary.Brief),
		Findings:  make([]SituationDigestFinding, len(summary.Findings)),
		Actions:   ConvertSlice(summary.Actions, SituationActionFromEnt),
		Proposals: make([]SituationDigestProposal, len(summary.Proposals)),
		Learnings: make([]LearningRef, len(summary.Learnings)),
	}
	if report := summary.Report; report != nil {
		converted.Report = &SituationDigestReport{Id: report.ID, Text: report.Text, References: investigationReferencesFromEnt(report.Edges.OutputReferences)}
	}
	for index, finding := range summary.Findings {
		converted.Findings[index] = SituationDigestFinding{
			Id:         finding.FindingID,
			Title:      finding.Title,
			Body:       finding.Body,
			References: investigationReferencesFromEnt(finding.Edges.OutputReferences),
		}
	}
	for index, revision := range summary.Proposals {
		converted.Proposals[index] = situationDigestProposal(revision)
	}
	for index, learning := range summary.Learnings {
		converted.Learnings[index] = LearningRef{Id: learning.ID, Kind: learning.Kind.String(), Body: learning.Body}
	}
	return converted
}

func situationDigestHeader(situation *ent.Situation, segments []rez.EnvironmentScopeSegment) SituationDigestHeader {
	converted := SituationDigestHeader{
		Id:          situation.ID,
		Reference:   situation.Reference(),
		Title:       situation.Title,
		Stage:       situationStage(situation),
		OpenedAt:    situation.OpenedAt,
		Environment: SituationEnvironment{Id: situation.EnvironmentID},
		Segments:    ConvertSlice(segments, SituationSegmentFromRez),
	}
	if environment := situation.Edges.Environment; environment != nil {
		converted.Environment.DisplayName = environment.DisplayName
	}
	return converted
}

func situationDigestProposal(revision *ent.ChangeProposalRevision) SituationDigestProposal {
	files := revision.ChangedFilesSummary
	converted := SituationDigestProposal{
		BaseSha:      revision.BaseSha,
		HeadSha:      revision.HeadSha,
		ChangedFiles: make([]string, len(files.Files)),
		FilesCut:     files.Truncated,
		TotalFiles:   files.TotalFiles,
		RecordedAt:   revision.RecordedAt,
		Id:           revision.ChangeProposalID,
	}
	for index, file := range files.Files {
		converted.ChangedFiles[index] = file.Path
	}
	if proposal := revision.Edges.ChangeProposal; proposal != nil {
		converted.Number, converted.Title = proposal.Number, proposal.Title
		if proposal.ExternalURL != nil {
			converted.Url = *proposal.ExternalURL
		}
	}
	return converted
}

func watchOutcome(outcome rez.WatchOutcome) WatchOutcome {
	watch := outcome.Watch
	converted := WatchOutcome{
		Id:     watch.ID,
		Mode:   watch.Mode.String(),
		Status: string(watch.Status),
	}
	if watch.ChangePointID != nil {
		converted.ChangePointId = *watch.ChangePointID
	}
	if watch.EnvironmentID != nil {
		converted.Environment.Id = *watch.EnvironmentID
	}
	if environment := watch.Edges.Environment; environment != nil {
		converted.Environment.DisplayName = environment.DisplayName
	}
	if verification := outcome.Verification; verification != nil {
		converted.Outcome = &WatchOutcomeVerdict{
			RecoveryVerdict: verification.RecoveryVerdict.String(),
			Summary:         verification.Summary,
			EvaluatedAt:     verification.EvaluatedAt,
		}
	}
	return converted
}
