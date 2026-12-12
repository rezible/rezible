package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/rezible/rezible/ent"
)

type ChangesHandler interface {
	ListChangeProposals(context.Context, *ListChangeProposalsRequest) (*ListChangeProposalsResponse, error)
	GetChangeProposal(context.Context, *GetChangeProposalRequest) (*GetChangeProposalResponse, error)
	ListRuntimeChanges(context.Context, *ListRuntimeChangesRequest) (*ListRuntimeChangesResponse, error)
	GetRuntimeChange(context.Context, *GetRuntimeChangeRequest) (*GetRuntimeChangeResponse, error)
}

func (o operations) RegisterChanges(api huma.API) {
	huma.Register(api, ListChangeProposals, o.ListChangeProposals)
	huma.Register(api, GetChangeProposal, o.GetChangeProposal)
	huma.Register(api, ListRuntimeChanges, o.ListRuntimeChanges)
	huma.Register(api, GetRuntimeChange, o.GetRuntimeChange)
}

type (
	ChangeProposal struct {
		Id         uuid.UUID                `json:"id"`
		Attributes ChangeProposalAttributes `json:"attributes"`
	}

	ChangeProposalAttributes struct {
		Kind               string     `json:"kind" enum:"pull_request"`
		State              string     `json:"state" enum:"open,merged,closed"`
		IsDraft            bool       `json:"isDraft"`
		Number             int        `json:"number"`
		Title              string     `json:"title"`
		Author             string     `json:"author"`
		RepositoryEntityId uuid.UUID  `json:"repositoryEntityId"`
		RepositoryName     string     `json:"repositoryName"`
		BaseRef            string     `json:"baseRef"`
		BaseSha            string     `json:"baseSha"`
		HeadRef            string     `json:"headRef"`
		HeadSha            string     `json:"headSha"`
		MergeCommitSha     *string    `json:"mergeCommitSha,omitempty"`
		MergedAt           *time.Time `json:"mergedAt,omitempty"`
		ExternalUrl        *string    `json:"externalUrl,omitempty"`
		UpdatedAt          time.Time  `json:"updatedAt" doc:"When the source last reported the proposal's state"`
		LinkCount          int        `json:"linkCount" doc:"How many runtime changes the proposal is linked to"`
	}

	ChangeProposalDetail struct {
		Id         uuid.UUID                      `json:"id"`
		Attributes ChangeProposalDetailAttributes `json:"attributes"`
	}

	ChangeProposalDetailAttributes struct {
		ChangeProposalAttributes
		Revisions []ChangeProposalRevision `json:"revisions" doc:"In the order they were recorded"`
		Links     []ChangeProposalLink     `json:"links"`
	}

	ChangeProposalRevision struct {
		Id             uuid.UUID `json:"id"`
		BaseSha        string    `json:"baseSha"`
		HeadSha        string    `json:"headSha"`
		RecordedAt     time.Time `json:"recordedAt"`
		Current        bool      `json:"current" doc:"The revision of the proposal's current base and head"`
		ChangedFiles   int       `json:"changedFiles"`
		FilesTruncated bool      `json:"filesTruncated"`
	}

	ChangeProposalLink struct {
		RuntimeChange RuntimeChangeSummary `json:"runtimeChange"`
		MatchMethod   string               `json:"matchMethod" enum:"compare_range,exact_sha,window_fallback" doc:"compare_range: PR in the deployed commit range; exact_sha: deployed merge commit; window_fallback: merged into the default branch since the previous deployment"`
	}

	RuntimeChangeSummary struct {
		Id              uuid.UUID `json:"id"`
		Kind            string    `json:"kind"`
		OccurredAt      time.Time `json:"occurredAt"`
		EnvironmentName string    `json:"environmentName"`
		SegmentName     *string   `json:"segmentName,omitempty"`
		RolloutStatus   *string   `json:"rolloutStatus,omitempty" enum:"started,succeeded,failed"`
	}

	RuntimeChange struct {
		Id         uuid.UUID               `json:"id"`
		Attributes RuntimeChangeAttributes `json:"attributes"`
	}

	RuntimeChangeAttributes struct {
		Kind            string                   `json:"kind"`
		OccurredAt      time.Time                `json:"occurredAt"`
		FirstObservedAt time.Time                `json:"firstObservedAt"`
		EnvironmentId   uuid.UUID                `json:"environmentId"`
		EnvironmentName string                   `json:"environmentName"`
		SegmentName     *string                  `json:"segmentName,omitempty"`
		ExternalUrl     *string                  `json:"externalUrl,omitempty"`
		Subjects        []RuntimeChangeSubject   `json:"subjects"`
		Deployment      *RuntimeChangeDeployment `json:"deployment,omitempty"`
		LinkCount       int                      `json:"linkCount" doc:"How many proposals the change is linked to"`
	}

	RuntimeChangeSubject struct {
		EntityId    uuid.UUID `json:"entityId"`
		DisplayName string    `json:"displayName"`
	}

	RuntimeChangeDeployment struct {
		RolloutStatus        string     `json:"rolloutStatus" enum:"started,succeeded,failed"`
		StartedAt            *time.Time `json:"startedAt,omitempty"`
		FinishedAt           *time.Time `json:"finishedAt,omitempty"`
		RevisionSha          *string    `json:"revisionSha,omitempty"`
		VersionLabel         *string    `json:"versionLabel,omitempty"`
		RevertsChangePointId *uuid.UUID `json:"revertsChangePointId,omitempty"`
		LinkageCoverage      *string    `json:"linkageCoverage,omitempty" enum:"complete,partial_no_previous_deploy,partial_no_revision,partial_uninstalled,partial_truncated,rollback"`
	}

	RuntimeChangeDetail struct {
		Id         uuid.UUID                     `json:"id"`
		Attributes RuntimeChangeDetailAttributes `json:"attributes"`
	}

	RuntimeChangeDetailAttributes struct {
		RuntimeChangeAttributes
		Links []RuntimeChangeLink `json:"links"`
	}

	RuntimeChangeLink struct {
		ProposalId  uuid.UUID `json:"proposalId"`
		Number      int       `json:"number"`
		Title       string    `json:"title"`
		MatchMethod string    `json:"matchMethod" enum:"compare_range,exact_sha,window_fallback" doc:"compare_range: PR in the deployed commit range; exact_sha: deployed merge commit; window_fallback: merged into the default branch since the previous deployment"`
	}
)

func changeProposalAttributesFromEnt(p *ent.ChangeProposal) ChangeProposalAttributes {
	attrs := ChangeProposalAttributes{
		Kind:               string(p.Kind),
		State:              string(p.State),
		IsDraft:            p.IsDraft,
		Number:             p.Number,
		Title:              p.Title,
		Author:             p.Author,
		RepositoryEntityId: p.RepoEntityID,
		BaseRef:            p.BaseRef,
		BaseSha:            p.BaseSha,
		HeadRef:            p.HeadRef,
		HeadSha:            p.HeadSha,
		MergeCommitSha:     p.MergeCommitSha,
		MergedAt:           p.MergedAt,
		ExternalUrl:        p.ExternalURL,
		UpdatedAt:          p.OccurredAt,
		LinkCount:          len(p.Edges.ChangeLinks),
	}
	if p.Edges.RepoEntity != nil {
		attrs.RepositoryName = p.Edges.RepoEntity.State.DisplayName
	}
	return attrs
}

func ChangeProposalFromEnt(p *ent.ChangeProposal) ChangeProposal {
	return ChangeProposal{Id: p.ID, Attributes: changeProposalAttributesFromEnt(p)}
}

func ChangeProposalDetailFromEnt(p *ent.ChangeProposal) ChangeProposalDetail {
	attrs := ChangeProposalDetailAttributes{
		ChangeProposalAttributes: changeProposalAttributesFromEnt(p),
		Revisions:                make([]ChangeProposalRevision, len(p.Edges.Revisions)),
		Links:                    make([]ChangeProposalLink, len(p.Edges.ChangeLinks)),
	}
	for i, revision := range p.Edges.Revisions {
		attrs.Revisions[i] = ChangeProposalRevision{
			Id:             revision.ID,
			BaseSha:        revision.BaseSha,
			HeadSha:        revision.HeadSha,
			RecordedAt:     revision.RecordedAt,
			Current:        revision.BaseSha == p.BaseSha && revision.HeadSha == p.HeadSha,
			ChangedFiles:   revision.ChangedFilesSummary.TotalFiles,
			FilesTruncated: revision.ChangedFilesSummary.Truncated,
		}
	}
	for i, link := range p.Edges.ChangeLinks {
		attrs.Links[i] = ChangeProposalLink{
			RuntimeChange: runtimeChangeSummaryFromEnt(link.Edges.ChangePoint),
			MatchMethod:   string(link.MatchMethod),
		}
	}
	return ChangeProposalDetail{Id: p.ID, Attributes: attrs}
}

func runtimeChangeSummaryFromEnt(point *ent.ChangePoint) RuntimeChangeSummary {
	summary := RuntimeChangeSummary{
		Id:         point.ID,
		Kind:       point.Kind,
		OccurredAt: point.OccurredAt,
	}
	if point.Edges.Environment != nil {
		summary.EnvironmentName = point.Edges.Environment.DisplayName
	}
	if point.Edges.EnvironmentSegment != nil {
		summary.SegmentName = &point.Edges.EnvironmentSegment.DisplayName
	}
	if details := point.Edges.DeploymentDetails; details != nil {
		status := string(details.RolloutStatus)
		summary.RolloutStatus = &status
	}
	return summary
}

func runtimeChangeAttributesFromEnt(point *ent.ChangePoint) RuntimeChangeAttributes {
	summary := runtimeChangeSummaryFromEnt(point)
	attrs := RuntimeChangeAttributes{
		Kind:            point.Kind,
		OccurredAt:      point.OccurredAt,
		FirstObservedAt: point.FirstObservedAt,
		EnvironmentId:   point.EnvironmentID,
		EnvironmentName: summary.EnvironmentName,
		SegmentName:     summary.SegmentName,
		ExternalUrl:     point.ExternalURL,
		Subjects:        []RuntimeChangeSubject{},
		LinkCount:       len(point.Edges.ChangeLinks),
	}
	seen := map[uuid.UUID]bool{}
	for _, involvement := range point.Edges.Involvement {
		alias := involvement.Edges.SubjectAlias
		if alias == nil || alias.Edges.Entity == nil || seen[alias.Edges.Entity.ID] {
			continue
		}
		seen[alias.Edges.Entity.ID] = true
		attrs.Subjects = append(attrs.Subjects, RuntimeChangeSubject{
			EntityId:    alias.Edges.Entity.ID,
			DisplayName: alias.Edges.Entity.State.DisplayName,
		})
	}
	if details := point.Edges.DeploymentDetails; details != nil {
		deployment := &RuntimeChangeDeployment{
			RolloutStatus:        string(details.RolloutStatus),
			StartedAt:            details.StartedAt,
			FinishedAt:           details.FinishedAt,
			RevisionSha:          details.RevisionSha,
			VersionLabel:         details.VersionLabel,
			RevertsChangePointId: details.RevertsChangePointID,
		}
		if details.LinkageCoverage != nil {
			coverage := string(*details.LinkageCoverage)
			deployment.LinkageCoverage = &coverage
		}
		attrs.Deployment = deployment
	}
	return attrs
}

func RuntimeChangeFromEnt(point *ent.ChangePoint) RuntimeChange {
	return RuntimeChange{Id: point.ID, Attributes: runtimeChangeAttributesFromEnt(point)}
}

func RuntimeChangeDetailFromEnt(point *ent.ChangePoint) RuntimeChangeDetail {
	attrs := RuntimeChangeDetailAttributes{
		RuntimeChangeAttributes: runtimeChangeAttributesFromEnt(point),
		Links:                   make([]RuntimeChangeLink, len(point.Edges.ChangeLinks)),
	}
	for i, link := range point.Edges.ChangeLinks {
		attrs.Links[i] = RuntimeChangeLink{
			ProposalId:  link.ChangeProposalID,
			MatchMethod: string(link.MatchMethod),
		}
		if proposal := link.Edges.ChangeProposal; proposal != nil {
			attrs.Links[i].Number, attrs.Links[i].Title = proposal.Number, proposal.Title
		}
	}
	return RuntimeChangeDetail{Id: point.ID, Attributes: attrs}
}

var ChangesTags = []string{"Changes"}

// ops

var ListChangeProposals = huma.Operation{
	OperationID: "list-change-proposals",
	Method:      http.MethodGet,
	Path:        "/change_proposals",
	Summary:     "List Change Proposals",
	Tags:        ChangesTags,
	Errors:      ErrorCodes(),
}

type ListChangeProposalsRequest struct {
	PaginationRequest
	State string `query:"state" required:"false" enum:"open,merged,closed"`
}
type ListChangeProposalsResponse PaginatedResponse[ChangeProposal]

var GetChangeProposal = huma.Operation{
	OperationID: "get-change-proposal",
	Method:      http.MethodGet,
	Path:        "/change_proposals/{id}",
	Summary:     "Get Change Proposal",
	Tags:        ChangesTags,
	Errors:      ErrorCodes(),
}

type GetChangeProposalRequest IdRequest
type GetChangeProposalResponse ItemResponse[ChangeProposalDetail]

var ListRuntimeChanges = huma.Operation{
	OperationID: "list-runtime-changes",
	Method:      http.MethodGet,
	Path:        "/runtime_changes",
	Summary:     "List Runtime Changes",
	Tags:        ChangesTags,
	Errors:      ErrorCodes(),
}

type ListRuntimeChangesRequest struct {
	PaginationRequest
	Kind string `query:"kind" required:"false"`
}
type ListRuntimeChangesResponse PaginatedResponse[RuntimeChange]

var GetRuntimeChange = huma.Operation{
	OperationID: "get-runtime-change",
	Method:      http.MethodGet,
	Path:        "/runtime_changes/{id}",
	Summary:     "Get Runtime Change",
	Tags:        ChangesTags,
	Errors:      ErrorCodes(),
}

type GetRuntimeChangeRequest IdRequest
type GetRuntimeChangeResponse ItemResponse[RuntimeChangeDetail]
