package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	ic "github.com/rezible/rezible/ent/incidentchange"
	"github.com/rezible/rezible/pkg/openapi"
)

type IncidentsHandler interface {
	ListIncidents(context.Context, *ListIncidentsRequest) (*ListIncidentsResponse, error)
	CreateIncident(context.Context, *CreateIncidentRequest) (*CreateIncidentResponse, error)
	GetIncident(context.Context, *GetIncidentRequest) (*GetIncidentResponse, error)
	UpdateIncident(context.Context, *UpdateIncidentRequest) (*UpdateIncidentResponse, error)
	ArchiveIncident(context.Context, *ArchiveIncidentRequest) (*ArchiveIncidentResponse, error)

	ListIncidentMilestones(context.Context, *ListIncidentMilestonesRequest) (*ListIncidentMilestonesResponse, error)
	CreateIncidentMilestone(context.Context, *CreateIncidentMilestoneRequest) (*CreateIncidentMilestoneResponse, error)
	UpdateIncidentMilestone(context.Context, *UpdateIncidentMilestoneRequest) (*UpdateIncidentMilestoneResponse, error)

	CreateIncidentRoleAssignment(context.Context, *CreateIncidentRoleAssignmentRequest) (*CreateIncidentRoleAssignmentResponse, error)
	DeleteIncidentRoleAssignment(context.Context, *DeleteIncidentRoleAssignmentRequest) (*DeleteIncidentRoleAssignmentResponse, error)

	LinkIncidentSituation(context.Context, *LinkIncidentSituationRequest) (*LinkIncidentSituationResponse, error)
	UnlinkIncidentSituation(context.Context, *UnlinkIncidentSituationRequest) (*UnlinkIncidentSituationResponse, error)

	ListIncidentUpdates(context.Context, *ListIncidentUpdatesRequest) (*ListIncidentUpdatesResponse, error)
	CreateIncidentUpdate(context.Context, *CreateIncidentUpdateRequest) (*CreateIncidentUpdateResponse, error)

	// What helps resolve an incident: its live brief, the actions recorded on it and its linked situations, and its
	// links to the changes that may have caused or fixed it.
	GetIncidentBrief(context.Context, *GetIncidentBriefRequest) (*GetIncidentBriefResponse, error)
	ListIncidentActions(context.Context, *ListIncidentActionsRequest) (*ListIncidentActionsResponse, error)
	RecordIncidentAction(context.Context, *RecordIncidentActionRequest) (*RecordIncidentActionResponse, error)
	SetIncidentChange(context.Context, *SetIncidentChangeRequest) (*SetIncidentChangeResponse, error)
	RemoveIncidentChange(context.Context, *RemoveIncidentChangeRequest) (*RemoveIncidentChangeResponse, error)
}

func (o operations) RegisterIncidents(api huma.API) {
	huma.Register(api, ListIncidents, o.ListIncidents)
	huma.Register(api, CreateIncident, o.CreateIncident)
	huma.Register(api, GetIncident, o.GetIncident)
	huma.Register(api, UpdateIncident, o.UpdateIncident)
	huma.Register(api, ArchiveIncident, o.ArchiveIncident)

	huma.Register(api, ListIncidentMilestones, o.ListIncidentMilestones)
	huma.Register(api, CreateIncidentMilestone, o.CreateIncidentMilestone)
	huma.Register(api, UpdateIncidentMilestone, o.UpdateIncidentMilestone)

	huma.Register(api, CreateIncidentRoleAssignment, o.CreateIncidentRoleAssignment)
	huma.Register(api, DeleteIncidentRoleAssignment, o.DeleteIncidentRoleAssignment)

	huma.Register(api, LinkIncidentSituation, o.LinkIncidentSituation)
	huma.Register(api, UnlinkIncidentSituation, o.UnlinkIncidentSituation)

	huma.Register(api, ListIncidentUpdates, o.ListIncidentUpdates)
	huma.Register(api, CreateIncidentUpdate, o.CreateIncidentUpdate)

	huma.Register(api, GetIncidentBrief, o.GetIncidentBrief)
	huma.Register(api, ListIncidentActions, o.ListIncidentActions)
	huma.Register(api, RecordIncidentAction, o.RecordIncidentAction)
	huma.Register(api, SetIncidentChange, o.SetIncidentChange)
	huma.Register(api, RemoveIncidentChange, o.RemoveIncidentChange)
}

type (
	Incident struct {
		Id         uuid.UUID          `json:"id"`
		Attributes IncidentAttributes `json:"attributes"`
	}

	IncidentAttributes struct {
		Title         string                      `json:"title"`
		Summary       string                      `json:"summary"`
		Reference     string                      `json:"reference"`
		ResponseState incident.ResponseState      `json:"responseState"`
		OpenedAt      time.Time                   `json:"openedAt"`
		UpdatedAt     time.Time                   `json:"updatedAt"`
		ResolvedAt    *time.Time                  `json:"resolvedAt"`
		DeclaredBy    *Expandable[UserAttributes] `json:"declaredBy,omitempty"`
		// Ref is the external incident tool's reference to an observed incident. An incident managed in Rezible has
		// none.
		Ref *ProviderResourceRef `json:"ref,omitempty"`
		// SystemAnalysisId is the incident's analysis: its actions and timeline, which its retrospective reads.
		SystemAnalysisId uuid.UUID                               `json:"systemAnalysisId"`
		Milestones       []IncidentMilestone                     `json:"milestones"`
		Severity         *Expandable[IncidentSeverityAttributes] `json:"severity,omitempty"`
		Type             *Expandable[IncidentTypeAttributes]     `json:"type,omitempty"`

		Tags            []IncidentTag                `json:"tags"`
		Situations      []IncidentSituation          `json:"situations"`
		RoleAssignments []IncidentUserRoleAssignment `json:"roles"`
		FieldSelections []IncidentFieldSelection     `json:"fieldSelections"`

		LinkedTeams     []IncidentTeamLink `json:"teams"`
		LinkedIncidents []IncidentLink     `json:"linkedIncidents"`
		Impacts         []IncidentImpact   `json:"impacts"`
		Tasks           []Task             `json:"tasks"`

		Retrospective *Expandable[RetrospectiveAttributes] `json:"retrospective,omitempty"`

		ExternalTicket         *ExternalTicket      `json:"externalTicket,omitempty"`
		ChatChannel            *IncidentChatChannel `json:"chatChannel,omitempty"`
		PrimaryVideoConference *VideoConference     `json:"primaryVideoConference,omitempty"`
	}

	IncidentMilestone struct {
		Id         uuid.UUID                   `json:"id"`
		Attributes IncidentMilestoneAttributes `json:"attributes"`
	}
	IncidentMilestoneAttributes struct {
		Kind        string                      `json:"kind" enum:"impact,detection,investigation,mitigation,resolution"`
		Description string                      `json:"description"`
		Timestamp   time.Time                   `json:"timestamp"`
		Source      string                      `json:"source"`
		User        *Expandable[UserAttributes] `json:"user"`
	}

	IncidentLink struct {
		IncidentId      uuid.UUID `json:"incidentId"`
		IncidentTitle   string    `json:"incidentTitle"`
		IncidentSummary string    `json:"incidentSummary"`
		LinkType        string    `json:"linkType" enum:"parent,child,similar"`
	}

	IncidentUserRoleAssignment struct {
		Id         uuid.UUID                            `json:"id"`
		Attributes IncidentUserRoleAssignmentAttributes `json:"attributes"`
	}

	IncidentUserRoleAssignmentAttributes struct {
		User Expandable[UserAttributes]         `json:"user"`
		Role Expandable[IncidentRoleAttributes] `json:"role"`
	}

	IncidentTeamLink struct {
		Team Team   `json:"team"`
		Link string `json:"link"`
	}

	IncidentChatChannel struct {
		Provider string `json:"provider" enum:"slack,ms_teams"`
		Id       string `json:"id"`
		Url      string `json:"url"`
		Private  bool   `json:"private"`
	}

	IncidentFieldSelection struct {
		FieldId   uuid.UUID           `json:"fieldId"`
		FieldName string              `json:"fieldName"`
		Option    IncidentFieldOption `json:"option"`
	}

	IncidentSituation struct {
		Id       uuid.UUID  `json:"id"`
		Title    string     `json:"title"`
		Summary  string     `json:"summary"`
		Stage    string     `json:"stage" enum:"candidate,raised,closed"`
		ClosedAt *time.Time `json:"closedAt,omitempty"`
		// CreatedForIncident is set on the situation created when the incident was declared without one.
		CreatedForIncident bool `json:"createdForIncident"`
	}

	IncidentImpact struct {
		Id              uuid.UUID                                  `json:"id"`
		KnowledgeEntity Expandable[KnowledgeGraphEntityAttributes] `json:"knowledgeEntity"`
		Source          string                                     `json:"source"`
		Note            string                                     `json:"note"`
	}
)

func (o operations) RegisterIncidentEnums(api huma.API) {
	registerEnumAlias[incident.ResponseState, incidentResponseStateSchema](api)
	registerEnumAlias[ic.Role, incidentChangeRoleSchema](api)
}

type incidentResponseStateSchema incident.ResponseState

func (incidentResponseStateSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(incident.ResponseStateValues)
}

func IncidentFromEnt(inc *ent.Incident) Incident {
	attr := IncidentAttributes{
		Title:            inc.Title,
		Summary:          inc.Summary,
		Reference:        inc.Reference(),
		SystemAnalysisId: inc.SystemAnalysisID,
		OpenedAt:         inc.OpenedAt,
		UpdatedAt:        inc.UpdatedAt,
		Milestones:       make([]IncidentMilestone, 0),
		Tags:             make([]IncidentTag, 0),
		Situations:       make([]IncidentSituation, 0),
		FieldSelections:  make([]IncidentFieldSelection, 0),
		LinkedTeams:      make([]IncidentTeamLink, 0),
		LinkedIncidents:  make([]IncidentLink, 0),
		Impacts:          make([]IncidentImpact, 0),
		Tasks:            make([]Task, 0),
	}

	attr.ResponseState = inc.ResponseState
	attr.ResolvedAt = inc.ResolvedAt
	attr.Milestones = ConvertSlice(inc.Edges.Milestones, IncidentMilestoneFromEnt)

	if inc.DeclaredByID != nil {
		attr.DeclaredBy = &Expandable[UserAttributes]{Id: *inc.DeclaredByID}
		if declarer := inc.Edges.DeclaredBy; declarer != nil {
			attr.DeclaredBy.Attributes = new(UserFromEnt(declarer).Attributes)
		}
	}

	if inc.IsExternalResource() {
		attr.Ref = &ProviderResourceRef{
			Provider:          *inc.Provider,
			ProviderNamespace: *inc.ProviderNamespace,
			ResourceRef:       *inc.ProviderResourceRef,
		}
	}

	if retro := inc.Edges.Retrospective; retro != nil {
		attr.Retrospective = &Expandable[RetrospectiveAttributes]{Id: retro.ID}
	}

	if inc.SeverityID != nil {
		attr.Severity = &Expandable[IncidentSeverityAttributes]{Id: *inc.SeverityID}
		if sev := inc.Edges.Severity; sev != nil {
			attr.Severity.Attributes = new(IncidentSeverityFromEnt(sev).Attributes)
		}
	}

	if inc.TypeID != nil {
		attr.Type = &Expandable[IncidentTypeAttributes]{Id: *inc.TypeID}
		if t := inc.Edges.Type; t != nil {
			attr.Type.Attributes = new(IncidentTypeFromEnt(t).Attributes)
		}
	}

	if sits, sitsErr := inc.Edges.SituationsOrErr(); sitsErr == nil {
		attr.Situations = make([]IncidentSituation, len(sits))
		for i, s := range sits {
			attr.Situations[i] = IncidentSituation{
				Id:       s.ID,
				Title:    s.Title,
				Summary:  s.Summary,
				Stage:    situationStage(s),
				ClosedAt: s.ClosedAt,

				CreatedForIncident: s.DeclaredIncidentID != nil && *s.DeclaredIncidentID == inc.ID,
			}
		}
	}

	if tags, tagsErr := inc.Edges.TagAssignmentsOrErr(); tagsErr == nil {
		attr.Tags = make([]IncidentTag, len(tags))
		for i, ta := range tags {
			attr.Tags[i] = IncidentTagFromEnt(ta)
		}
	}

	if selections, selectionsErr := inc.Edges.FieldSelectionsOrErr(); selectionsErr == nil {
		attr.FieldSelections = make([]IncidentFieldSelection, len(selections))
		for i, selection := range selections {
			attr.FieldSelections[i] = IncidentFieldSelectionFromEnt(selection)
		}
	}

	if roles, rolesErr := inc.Edges.RoleAssignmentsOrErr(); rolesErr == nil {
		attr.RoleAssignments = make([]IncidentUserRoleAssignment, len(roles))
		for i, assignment := range roles {
			attr.RoleAssignments[i] = IncidentUserRoleAssignmentFromEnt(assignment)
		}
	}
	if impacts, impactsErr := inc.Edges.ImpactsOrErr(); impactsErr == nil {
		attr.Impacts = ConvertSlice(impacts, IncidentImpactFromEnt)
	}
	if primaryVc := inc.Edges.GetPrimaryVideoConference(); primaryVc != nil {
		attr.PrimaryVideoConference = new(VideoConferenceFromEnt(primaryVc))
	}

	return Incident{Id: inc.ID, Attributes: attr}
}

func IncidentMilestoneFromEnt(m *ent.IncidentMilestone) IncidentMilestone {
	attrs := IncidentMilestoneAttributes{
		Kind:        m.Kind.String(),
		Description: m.Description,
		Timestamp:   m.Timestamp,
		Source:      m.Source,
	}
	if m.UserID != nil {
		attrs.User = &Expandable[UserAttributes]{Id: *m.UserID}
		if m.Edges.User != nil {
			attrs.User.Attributes = new(UserFromEnt(m.Edges.User).Attributes)
		}
	}
	return IncidentMilestone{Id: m.ID, Attributes: attrs}
}

func IncidentFieldSelectionFromEnt(opt *ent.IncidentFieldOption) IncidentFieldSelection {
	field := opt.Edges.IncidentField
	if field == nil {
		field = &ent.IncidentField{}
	}

	return IncidentFieldSelection{
		FieldId:   opt.IncidentFieldID,
		FieldName: field.Name,
		Option:    IncidentFieldOptionFromEnt(opt),
	}
}

func IncidentUserRoleAssignmentFromEnt(ra *ent.IncidentRoleAssignment) IncidentUserRoleAssignment {
	attrs := IncidentUserRoleAssignmentAttributes{
		Role: Expandable[IncidentRoleAttributes]{Id: ra.RoleID},
		User: Expandable[UserAttributes]{Id: ra.UserID},
	}
	if ra.Edges.Role != nil {
		attrs.Role.Attributes = new(IncidentRoleFromEnt(ra.Edges.Role).Attributes)
	}
	if ra.Edges.User != nil {
		attrs.User.Attributes = new(UserFromEnt(ra.Edges.User).Attributes)
	}
	return IncidentUserRoleAssignment{Id: ra.ID, Attributes: attrs}
}

func IncidentImpactFromEnt(impact *ent.IncidentImpact) IncidentImpact {
	result := IncidentImpact{
		Id:              impact.ID,
		KnowledgeEntity: Expandable[KnowledgeGraphEntityAttributes]{Id: impact.KnowledgeEntityID},
		Source:          impact.Source,
		Note:            impact.Note,
	}
	if kent := impact.Edges.KnowledgeEntity; kent != nil {
		result.KnowledgeEntity.Attributes = new(KnowledgeGraphEntityFromEnt(kent, nil).Attributes)
	}
	return result
}

// Operations

var incidentsTags = []string{"Incidents"}

var ListIncidents = huma.Operation{
	OperationID: "list-incidents",
	Method:      http.MethodGet,
	Path:        "/incidents",
	Summary:     "List Incidents",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type ListIncidentsRequest struct {
	PaginationRequest
	Search     string              `query:"search" required:"false" nullable:"false"`
	Resolved   OptionalParam[bool] `query:"resolved" required:"false"`
	SeverityId uuid.UUID           `query:"severityId" required:"false"`
}

type ListIncidentsResponse PaginatedResponse[Incident]

var CreateIncident = huma.Operation{
	OperationID: "create-incident",
	Method:      http.MethodPost,
	Path:        "/incidents",
	Summary:     "Declare an Incident",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type CreateIncidentAttributes struct {
	Title             string      `json:"title"`
	Summary           *string     `json:"summary,omitempty" required:"false"`
	SeverityId        *uuid.UUID  `json:"severityId,omitempty" required:"false"`
	TypeId            *uuid.UUID  `json:"typeId,omitempty" required:"false"`
	TagIds            []uuid.UUID `json:"tagIds,omitempty"`
	FieldSelectionIds []uuid.UUID `json:"fieldSelectionIds,omitempty"`
	SituationIds      []uuid.UUID `json:"situationIds,omitempty"`
	// EnvironmentId and ServiceId describe the situation created for an incident declared without one. Without an
	// environment, the organization's only production environment is used.
	EnvironmentId *uuid.UUID `json:"environmentId,omitempty" required:"false"`
	ServiceId     *uuid.UUID `json:"serviceId,omitempty" required:"false"`
}

// CreatedIncident identifies a newly declared incident, so its page can be opened.
type CreatedIncident struct {
	Id        uuid.UUID `json:"id"`
	Reference string    `json:"reference"`
}

type CreateIncidentRequest RequestWithBodyAttributes[CreateIncidentAttributes]
type CreateIncidentResponse ItemResponse[CreatedIncident]

var GetIncident = huma.Operation{
	OperationID: "get-incident",
	Method:      http.MethodGet,
	Path:        "/incidents/{id}",
	Summary:     "Get Incident",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type GetIncidentRequest = FlexibleIdRequest
type GetIncidentResponse ItemResponse[Incident]

var UpdateIncident = huma.Operation{
	OperationID: "update-incident",
	Method:      http.MethodPatch,
	Path:        "/incidents/{id}",
	Summary:     "Update an Incident's Details",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

// UpdateIncidentAttributes replaces each attribute that is present. A null severity or type clears it.
type UpdateIncidentAttributes struct {
	Title             *string                      `json:"title,omitempty" required:"false"`
	Summary           *string                      `json:"summary,omitempty" required:"false"`
	SeverityId        OmittableNullable[uuid.UUID] `json:"severityId,omitempty" required:"false" nullable:"true"`
	TypeId            OmittableNullable[uuid.UUID] `json:"typeId,omitempty" required:"false" nullable:"true"`
	TagIds            *[]uuid.UUID                 `json:"tagIds,omitempty" required:"false"`
	FieldSelectionIds *[]uuid.UUID                 `json:"fieldSelectionIds,omitempty" required:"false"`
}

type UpdateIncidentRequest IdRequestWithBody[UpdateIncidentAttributes]
type UpdateIncidentResponse EmptyResponse

var ArchiveIncident = huma.Operation{
	OperationID: "archive-incident",
	Method:      http.MethodDelete,
	Path:        "/incidents/{id}",
	Summary:     "Archive an Incident",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type ArchiveIncidentRequest IdRequest
type ArchiveIncidentResponse EmptyResponse

var ListIncidentMilestones = huma.Operation{
	OperationID: "list-incident-milestones",
	Method:      http.MethodGet,
	Path:        "/incidents/{id}/milestones",
	Summary:     "List Milestones for Incident",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type ListIncidentMilestonesRequest IdRequest
type ListIncidentMilestonesResponse CollectionResponse[IncidentMilestone]

var CreateIncidentMilestone = huma.Operation{
	OperationID: "create-incident-milestone",
	Method:      http.MethodPost,
	Path:        "/incidents/{id}/milestones",
	Summary:     "Record an Incident Milestone",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type CreateIncidentMilestoneAttributes struct {
	Kind string `json:"kind" enum:"impact,detection,investigation,mitigation,resolution"`
	// Timestamp defaults to now.
	Timestamp   *time.Time `json:"timestamp,omitempty" required:"false"`
	Description *string    `json:"description,omitempty" required:"false"`
}

type CreateIncidentMilestoneRequest IdRequestWithBody[CreateIncidentMilestoneAttributes]
type CreateIncidentMilestoneResponse EmptyResponse

var UpdateIncidentMilestone = huma.Operation{
	OperationID: "update-incident-milestone",
	Method:      http.MethodPatch,
	Path:        "/incident-milestones/{id}",
	Summary:     "Update an Incident Milestone",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

// UpdateIncidentMilestoneAttributes changes a milestone's time or description; its kind never changes.
type UpdateIncidentMilestoneAttributes struct {
	Timestamp   *time.Time `json:"timestamp,omitempty" required:"false"`
	Description *string    `json:"description,omitempty" required:"false"`
}

type UpdateIncidentMilestoneRequest IdRequestWithBody[UpdateIncidentMilestoneAttributes]
type UpdateIncidentMilestoneResponse EmptyResponse

var CreateIncidentRoleAssignment = huma.Operation{
	OperationID: "create-incident-role-assignment",
	Method:      http.MethodPost,
	Path:        "/incidents/{id}/role-assignments",
	Summary:     "Assign an Incident Role",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type CreateIncidentRoleAssignmentAttributes struct {
	RoleId uuid.UUID `json:"roleId"`
	UserId uuid.UUID `json:"userId"`
}

type CreateIncidentRoleAssignmentRequest IdRequestWithBody[CreateIncidentRoleAssignmentAttributes]
type CreateIncidentRoleAssignmentResponse EmptyResponse

var DeleteIncidentRoleAssignment = huma.Operation{
	OperationID: "delete-incident-role-assignment",
	Method:      http.MethodDelete,
	Path:        "/incident-role-assignments/{id}",
	Summary:     "Remove an Incident Role Assignment",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type DeleteIncidentRoleAssignmentRequest IdRequest
type DeleteIncidentRoleAssignmentResponse EmptyResponse

var LinkIncidentSituation = huma.Operation{
	OperationID: "link-incident-situation",
	Method:      http.MethodPost,
	Path:        "/incidents/{id}/situations",
	Summary:     "Link Incident Situation",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type LinkIncidentSituationRequestAttributes struct {
	SituationId uuid.UUID `json:"situationId"`
}

type LinkIncidentSituationRequest IdRequestWithBody[LinkIncidentSituationRequestAttributes]
type LinkIncidentSituationResponse EmptyResponse

var UnlinkIncidentSituation = huma.Operation{
	OperationID: "unlink-incident-situation",
	Method:      http.MethodDelete,
	Path:        "/incidents/{id}/situations",
	Summary:     "Unlink Incident Situation",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type UnlinkIncidentSituationRequest struct {
	Id          uuid.UUID `path:"id"`
	SituationId uuid.UUID `query:"situationId"`
}

type UnlinkIncidentSituationResponse EmptyResponse

var ListIncidentUpdates = huma.Operation{
	OperationID: "list-incident-updates",
	Method:      http.MethodGet,
	Path:        "/incidents/{id}/updates",
	Summary:     "List Incident Updates",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(),
}

type IncidentUpdate struct {
	Id         uuid.UUID                `json:"id"`
	Attributes IncidentUpdateAttributes `json:"attributes"`
}

type IncidentUpdateAttributes struct {
	IncidentId uuid.UUID  `json:"incidentId"`
	AuthorId   *uuid.UUID `json:"authorId,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	Body       string     `json:"body"`
}

type ListIncidentUpdatesRequest struct {
	PaginationRequest
	Id uuid.UUID `path:"id"`
}

type ListIncidentUpdatesResponse PaginatedResponse[IncidentUpdate]

var CreateIncidentUpdate = huma.Operation{
	OperationID: "create-incident-update",
	Method:      http.MethodPost,
	Path:        "/incidents/{id}/updates",
	Summary:     "Create Incident Update",
	Tags:        incidentsTags,
	Errors:      ErrorCodes(http.StatusNotImplemented),
}

type CreateIncidentUpdateRequest struct {
	Id   uuid.UUID `path:"id"`
	Body struct {
		Attributes struct {
			Body string `json:"body"`
		} `json:"attributes"`
	}
}

type CreateIncidentUpdateResponse ItemResponse[IncidentUpdate]

type (
	// IncidentBrief is the incident's live resolution brief, composed from stored state.
	IncidentBrief struct {
		Situations   []IncidentBriefSituation `json:"situations" doc:"Summaries of its linked situations, newest first"`
		Actions      []SituationAction        `json:"actions" doc:"Its actions and its linked situations', each once, oldest first"`
		Changes      []IncidentChange         `json:"changes"`
		Learnings    []LearningRef            `json:"learnings" doc:"Learnings its situations are evidence for, then precedents recalled for their services, each once"`
		LearningsCut bool                     `json:"learningsCut" doc:"Set when more learnings apply than are listed"`
		NextChecks   []string                 `json:"nextChecks" doc:"What to check next, most useful first"`
	}

	IncidentBriefSituation struct {
		Summary  SituationDigest    `json:"summary"`
		Outcomes []SituationOutcome `json:"outcomes"`
		Watches  []WatchOutcome     `json:"watches" doc:"The watches whose findings the situation observes, newest first, with their verified outcomes"`
	}

	IncidentChange struct {
		Id         uuid.UUID                `json:"id"`
		Attributes IncidentChangeAttributes `json:"attributes"`
	}

	IncidentChangeAttributes struct {
		Role ic.Role `json:"role"`
		// Planned is set on a fix linked to a proposal, which has not taken effect.
		Planned       bool            `json:"planned"`
		Note          string          `json:"note"`
		CreatedAt     time.Time       `json:"createdAt"`
		RuntimeChange *RuntimeChange  `json:"runtimeChange,omitempty"`
		Proposal      *ChangeProposal `json:"proposal,omitempty"`
	}
)

type incidentChangeRoleSchema ic.Role

func (incidentChangeRoleSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(ic.RoleValues)
}

func IncidentChangeFromEnt(change *ent.IncidentChange) IncidentChange {
	attrs := IncidentChangeAttributes{
		Role:      change.Role,
		Planned:   change.Role == ic.RoleFix && change.ChangeProposalID != nil,
		Note:      change.Note,
		CreatedAt: change.CreatedAt,
	}
	if point := change.Edges.ChangePoint; point != nil {
		attrs.RuntimeChange = &RuntimeChange{Id: point.ID, Attributes: runtimeChangeAttributesFromEnt(point)}
	}
	if proposal := change.Edges.ChangeProposal; proposal != nil {
		attrs.Proposal = new(ChangeProposalFromEnt(proposal))
	}
	return IncidentChange{Id: change.ID, Attributes: attrs}
}

func IncidentBriefFromRez(brief *rez.IncidentBrief) IncidentBrief {
	converted := IncidentBrief{
		Situations:   make([]IncidentBriefSituation, len(brief.Situations)),
		Actions:      ConvertSlice(brief.Actions, SituationActionFromEnt),
		Changes:      ConvertSlice(brief.Changes, IncidentChangeFromEnt),
		Learnings:    make([]LearningRef, len(brief.Learnings)),
		LearningsCut: brief.LearningsCut,
		NextChecks:   brief.NextChecks,
	}
	for index, learning := range brief.Learnings {
		converted.Learnings[index] = LearningRef{Id: learning.ID, Kind: learning.Kind.String(), Body: learning.Body}
	}
	if converted.NextChecks == nil {
		converted.NextChecks = []string{}
	}
	for index, situation := range brief.Situations {
		converted.Situations[index] = IncidentBriefSituation{
			Summary:  SituationDigestFromRez(situation.Summary),
			Outcomes: ConvertSlice(situation.Outcomes.Verifications, SituationOutcomeFromEnt),
			Watches:  ConvertSlice(situation.Watches, watchOutcome),
		}
	}
	return converted
}

var incidentResolutionTags = []string{"Incidents"}

var GetIncidentBrief = openapi.Operation{
	OperationID: "get-incident-brief",
	Method:      http.MethodGet,
	Path:        "/incidents/{id}/brief",
	Summary:     "Get Incident Brief",
	Description: "Composes the incident's live resolution brief from stored state: its linked situations' summaries and outcomes, its actions, its change links and the checks to make next. It reads no provider and calls no model.",
	Tags:        incidentResolutionTags,
	Errors:      ErrorCodes(),
}

type GetIncidentBriefRequest IdRequest
type GetIncidentBriefResponse ItemResponse[IncidentBrief]

var ListIncidentActions = openapi.Operation{
	OperationID: "list-incident-actions",
	Method:      http.MethodGet,
	Path:        "/incidents/{id}/actions",
	Summary:     "List Incident Actions",
	Description: "Lists the actions recorded on the incident and on its linked situations, each once, by when they were taken.",
	Tags:        incidentResolutionTags,
	Errors:      ErrorCodes(),
}

type ListIncidentActionsRequest IdRequest
type ListIncidentActionsResponse CollectionResponse[SituationAction]

var RecordIncidentAction = openapi.Operation{
	OperationID: "record-incident-action",
	Method:      http.MethodPost,
	Path:        "/incidents/{id}/actions",
	Summary:     "Record Incident Action",
	Description: "Records an action a responder took during the incident in its analysis. A retry with the same reference records it once.",
	Tags:        incidentResolutionTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type RecordIncidentActionRequest IdRequestWithBody[RecordSituationActionAttributes]
type RecordIncidentActionResponse ItemResponse[SituationAction]

var SetIncidentChange = openapi.Operation{
	OperationID: "set-incident-change",
	Method:      http.MethodPost,
	Path:        "/incidents/{id}/changes",
	Summary:     "Link Incident Change",
	Description: "Links a runtime change or a proposed change to the incident as a candidate, contributing cause or fix, or changes the role of its link. A fix linked to a runtime change is applied, and is remedial evidence for that change's action.",
	Tags:        incidentResolutionTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type SetIncidentChangeAttributes struct {
	Role             ic.Role    `json:"role"`
	RuntimeChangeId  *uuid.UUID `json:"runtimeChangeId,omitempty" required:"false"`
	ChangeProposalId *uuid.UUID `json:"changeProposalId,omitempty" required:"false"`
	Note             string     `json:"note,omitempty" required:"false"`
}

type SetIncidentChangeRequest IdRequestWithBody[SetIncidentChangeAttributes]
type SetIncidentChangeResponse ItemResponse[IncidentChange]

var RemoveIncidentChange = openapi.Operation{
	OperationID: "remove-incident-change",
	Method:      http.MethodDelete,
	Path:        "/incidents/{id}/changes/{changeId}",
	Summary:     "Unlink Incident Change",
	Tags:        incidentResolutionTags,
	Errors:      ErrorCodes(),
}

type RemoveIncidentChangeRequest struct {
	Id       uuid.UUID `path:"id"`
	ChangeId uuid.UUID `path:"changeId"`
}
type RemoveIncidentChangeResponse EmptyResponse
