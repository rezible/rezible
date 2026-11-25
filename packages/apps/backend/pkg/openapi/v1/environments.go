package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
)

type EnvironmentsHandler interface {
	ListEnvironments(context.Context, *ListEnvironmentsRequest) (*ListEnvironmentsResponse, error)
	CreateEnvironment(context.Context, *CreateEnvironmentRequest) (*CreateEnvironmentResponse, error)
	UpdateEnvironment(context.Context, *UpdateEnvironmentRequest) (*UpdateEnvironmentResponse, error)
	ArchiveEnvironment(context.Context, *ArchiveEnvironmentRequest) (*ArchiveEnvironmentResponse, error)
	AddEnvironmentAlias(context.Context, *AddEnvironmentAliasRequest) (*AddEnvironmentAliasResponse, error)
	RemoveEnvironmentAlias(context.Context, *RemoveEnvironmentAliasRequest) (*RemoveEnvironmentAliasResponse, error)
	CreateEnvironmentSegment(context.Context, *CreateEnvironmentSegmentRequest) (*CreateEnvironmentSegmentResponse, error)
	RenameEnvironmentSegment(context.Context, *RenameEnvironmentSegmentRequest) (*RenameEnvironmentSegmentResponse, error)
	ArchiveEnvironmentSegment(context.Context, *ArchiveEnvironmentSegmentRequest) (*ArchiveEnvironmentSegmentResponse, error)
	AddEnvironmentSegmentAlias(context.Context, *AddEnvironmentSegmentAliasRequest) (*AddEnvironmentSegmentAliasResponse, error)

	GetIntegrationEnvironmentSettings(context.Context, *GetIntegrationEnvironmentSettingsRequest) (*GetIntegrationEnvironmentSettingsResponse, error)
	SetIntegrationDefaultEnvironment(context.Context, *SetIntegrationDefaultEnvironmentRequest) (*SetIntegrationDefaultEnvironmentResponse, error)
}

func (o operations) RegisterEnvironments(api huma.API) {
	huma.Register(api, ListEnvironments, o.ListEnvironments)
	huma.Register(api, CreateEnvironment, o.CreateEnvironment)
	huma.Register(api, UpdateEnvironment, o.UpdateEnvironment)
	huma.Register(api, ArchiveEnvironment, o.ArchiveEnvironment)
	huma.Register(api, AddEnvironmentAlias, o.AddEnvironmentAlias)
	huma.Register(api, RemoveEnvironmentAlias, o.RemoveEnvironmentAlias)
	huma.Register(api, CreateEnvironmentSegment, o.CreateEnvironmentSegment)
	huma.Register(api, RenameEnvironmentSegment, o.RenameEnvironmentSegment)
	huma.Register(api, ArchiveEnvironmentSegment, o.ArchiveEnvironmentSegment)
	huma.Register(api, AddEnvironmentSegmentAlias, o.AddEnvironmentSegmentAlias)

	huma.Register(api, GetIntegrationEnvironmentSettings, o.GetIntegrationEnvironmentSettings)
	huma.Register(api, SetIntegrationDefaultEnvironment, o.SetIntegrationDefaultEnvironment)
}

type (
	Environment struct {
		Id         uuid.UUID             `json:"id"`
		Attributes EnvironmentAttributes `json:"attributes"`
	}

	EnvironmentAttributes struct {
		DisplayName  string               `json:"displayName"`
		IsProduction bool                 `json:"isProduction"`
		WatchMode    string               `json:"watchMode" enum:"watched,passive" doc:"watched environments open situations, run investigations and send notices; passive ones only settle what is already open"`
		Aliases      []EnvironmentAlias   `json:"aliases" doc:"The values tools report that name the environment, sorted"`
		Segments     []EnvironmentSegment `json:"segments" doc:"The environment's active segments, oldest first"`
	}

	EnvironmentSegment struct {
		Id         uuid.UUID                    `json:"id"`
		Attributes EnvironmentSegmentAttributes `json:"attributes"`
	}

	EnvironmentSegmentAttributes struct {
		EnvironmentId uuid.UUID          `json:"environmentId"`
		ParentId      *uuid.UUID         `json:"parentId" nullable:"true" doc:"The segment this one is part of; null for a top-level segment"`
		DisplayName   string             `json:"displayName"`
		Aliases       []EnvironmentAlias `json:"aliases" doc:"The values tools report that name the segment, sorted"`
	}

	EnvironmentAlias struct {
		Id    uuid.UUID `json:"id"`
		Value string    `json:"value" doc:"The normalized value"`
	}

	IntegrationEnvironmentSettings struct {
		DefaultEnvironmentId *uuid.UUID                   `json:"defaultEnvironmentId" nullable:"true" doc:"Where events that report no environment are; null when they resolve nowhere"`
		Unresolved           []UnresolvedEnvironmentAlias `json:"unresolved" doc:"Values that most recently named no environment, newest first"`
		UnresolvedEvents     int                          `json:"unresolvedEvents" doc:"Every event that resolved to no environment, including those whose values are no longer listed"`
	}

	UnresolvedEnvironmentAlias struct {
		Id            uuid.UUID  `json:"id"`
		EnvironmentId *uuid.UUID `json:"environmentId" nullable:"true" doc:"The environment a segment value was reported in; null for an environment value"`
		Value         string     `json:"value" doc:"The normalized value; empty when the events reported no environment, or none usable as an alias"`
		Sample        string     `json:"sample" doc:"The latest value as reported"`
		Count         int        `json:"count"`
		LastSeenAt    time.Time  `json:"lastSeenAt"`
	}
)

func EnvironmentFromEnt(env *ent.Environment) Environment {
	return Environment{
		Id: env.ID,
		Attributes: EnvironmentAttributes{
			DisplayName:  env.DisplayName,
			IsProduction: env.IsProduction,
			WatchMode:    env.WatchMode.String(),
			Aliases:      ConvertSlice(env.Edges.Aliases, EnvironmentAliasFromEnt),
			Segments:     ConvertSlice(env.Edges.Segments, EnvironmentSegmentFromEnt),
		},
	}
}

func EnvironmentSegmentFromEnt(segment *ent.EnvironmentSegment) EnvironmentSegment {
	return EnvironmentSegment{
		Id: segment.ID,
		Attributes: EnvironmentSegmentAttributes{
			EnvironmentId: segment.EnvironmentID,
			ParentId:      segment.ParentID,
			DisplayName:   segment.DisplayName,
			Aliases:       ConvertSlice(segment.Edges.Aliases, EnvironmentAliasFromEnt),
		},
	}
}

func EnvironmentAliasFromEnt(alias *ent.EnvironmentAlias) EnvironmentAlias {
	return EnvironmentAlias{Id: alias.ID, Value: alias.Value}
}

func IntegrationEnvironmentSettingsFromRez(settings *rez.IntegrationEnvironmentSettings) IntegrationEnvironmentSettings {
	res := IntegrationEnvironmentSettings{
		DefaultEnvironmentId: settings.DefaultEnvironmentID,
		Unresolved:           make([]UnresolvedEnvironmentAlias, len(settings.Unresolved)),
		UnresolvedEvents:     settings.UnresolvedEvents,
	}
	for i, unresolved := range settings.Unresolved {
		res.Unresolved[i] = UnresolvedEnvironmentAlias{
			Id:            unresolved.ID,
			EnvironmentId: unresolved.EnvironmentID,
			Value:         unresolved.Value,
			Sample:        unresolved.Sample,
			Count:         unresolved.Count,
			LastSeenAt:    unresolved.LastSeenAt,
		}
	}
	return res
}

var environmentsTags = []string{"Environments"}

var ListEnvironments = huma.Operation{
	OperationID: "list-environments",
	Method:      http.MethodGet,
	Path:        "/environments",
	Summary:     "List Environments",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(),
}

type ListEnvironmentsRequest struct{}
type ListEnvironmentsResponse CollectionResponse[Environment]

var CreateEnvironment = huma.Operation{
	OperationID: "create-environment",
	Method:      http.MethodPost,
	Path:        "/environments",
	Summary:     "Create an Environment",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type CreateEnvironmentRequestAttributes struct {
	DisplayName  string   `json:"displayName"`
	IsProduction bool     `json:"isProduction"`
	WatchMode    string   `json:"watchMode" enum:"watched,passive"`
	Aliases      []string `json:"aliases" doc:"Normalized when the environment is created"`
}
type CreateEnvironmentRequest RequestWithBodyAttributes[CreateEnvironmentRequestAttributes]
type CreateEnvironmentResponse ItemResponse[Environment]

var UpdateEnvironment = huma.Operation{
	OperationID: "update-environment",
	Method:      http.MethodPatch,
	Path:        "/environments/{id}",
	Summary:     "Update an Environment",
	Tags:        environmentsTags,
	Security:    ManageOrganizationSecurity,
}

type UpdateEnvironmentRequestAttributes struct {
	DisplayName  *string `json:"displayName,omitempty"`
	IsProduction *bool   `json:"isProduction,omitempty"`
	WatchMode    *string `json:"watchMode,omitempty" enum:"watched,passive"`
}
type UpdateEnvironmentRequest IdRequestWithBody[UpdateEnvironmentRequestAttributes]
type UpdateEnvironmentResponse ItemResponse[Environment]

var ArchiveEnvironment = huma.Operation{
	OperationID: "archive-environment",
	Method:      http.MethodDelete,
	Path:        "/environments/{id}",
	Summary:     "Archive an Environment",
	Description: "Archives the environment's segments and deletes their aliases and its own. Cannot be undone, and is refused while an integration defaults to the environment.",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type ArchiveEnvironmentRequest IdRequest
type ArchiveEnvironmentResponse EmptyResponse

var AddEnvironmentAlias = huma.Operation{
	OperationID: "add-environment-alias",
	Method:      http.MethodPost,
	Path:        "/environments/{id}/aliases",
	Summary:     "Add an Environment Alias",
	Description: "Adds the normalized value as an alias of the environment. Unresolved values it names are deleted.",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type AddEnvironmentAliasRequestAttributes struct {
	Value string `json:"value"`
}
type AddEnvironmentAliasRequest IdRequestWithBody[AddEnvironmentAliasRequestAttributes]
type AddEnvironmentAliasResponse ItemResponse[Environment]

var RemoveEnvironmentAlias = huma.Operation{
	OperationID: "remove-environment-alias",
	Method:      http.MethodDelete,
	Path:        "/environments/aliases/{id}",
	Summary:     "Remove an Environment or Segment Alias",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type RemoveEnvironmentAliasRequest IdRequest
type RemoveEnvironmentAliasResponse EmptyResponse

var CreateEnvironmentSegment = huma.Operation{
	OperationID: "create-environment-segment",
	Method:      http.MethodPost,
	Path:        "/environments/{id}/segments",
	Summary:     "Create an Environment Segment",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type CreateEnvironmentSegmentRequestAttributes struct {
	ParentId    *uuid.UUID `json:"parentId,omitempty" doc:"The segment, in the same environment, the new one is part of"`
	DisplayName string     `json:"displayName"`
	Aliases     []string   `json:"aliases" doc:"Normalized when the segment is created"`
}
type CreateEnvironmentSegmentRequest IdRequestWithBody[CreateEnvironmentSegmentRequestAttributes]
type CreateEnvironmentSegmentResponse ItemResponse[EnvironmentSegment]

var RenameEnvironmentSegment = huma.Operation{
	OperationID: "rename-environment-segment",
	Method:      http.MethodPatch,
	Path:        "/environments/segments/{id}",
	Summary:     "Rename an Environment Segment",
	Description: "A segment's environment and parent never change.",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type RenameEnvironmentSegmentRequestAttributes struct {
	DisplayName string `json:"displayName"`
}
type RenameEnvironmentSegmentRequest IdRequestWithBody[RenameEnvironmentSegmentRequestAttributes]
type RenameEnvironmentSegmentResponse ItemResponse[EnvironmentSegment]

var ArchiveEnvironmentSegment = huma.Operation{
	OperationID: "archive-environment-segment",
	Method:      http.MethodDelete,
	Path:        "/environments/segments/{id}",
	Summary:     "Archive an Environment Segment",
	Description: "Archives the segment and every segment beneath it, and deletes their aliases. Cannot be undone.",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type ArchiveEnvironmentSegmentRequest IdRequest
type ArchiveEnvironmentSegmentResponse EmptyResponse

var AddEnvironmentSegmentAlias = huma.Operation{
	OperationID: "add-environment-segment-alias",
	Method:      http.MethodPost,
	Path:        "/environments/segments/{id}/aliases",
	Summary:     "Add an Environment Segment Alias",
	Description: "Adds the normalized value as an alias of the segment, unique within its environment.",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type AddEnvironmentSegmentAliasRequest IdRequestWithBody[AddEnvironmentAliasRequestAttributes]
type AddEnvironmentSegmentAliasResponse ItemResponse[EnvironmentSegment]

var GetIntegrationEnvironmentSettings = huma.Operation{
	OperationID: "get-integration-environment-settings",
	Method:      http.MethodGet,
	Path:        "/integrations/installations/{id}/environments",
	Summary:     "Get an Integration's Environment Settings",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(),
}

type GetIntegrationEnvironmentSettingsRequest IdRequest
type GetIntegrationEnvironmentSettingsResponse ItemResponse[IntegrationEnvironmentSettings]

var SetIntegrationDefaultEnvironment = huma.Operation{
	OperationID: "set-integration-default-environment",
	Method:      http.MethodPut,
	Path:        "/integrations/installations/{id}/environments/default",
	Summary:     "Set an Integration's Default Environment",
	Tags:        environmentsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type SetIntegrationDefaultEnvironmentRequestAttributes struct {
	EnvironmentId *uuid.UUID `json:"environmentId" required:"true" nullable:"true" doc:"Null removes the default"`
}
type SetIntegrationDefaultEnvironmentRequest IdRequestWithBody[SetIntegrationDefaultEnvironmentRequestAttributes]
type SetIntegrationDefaultEnvironmentResponse ItemResponse[IntegrationEnvironmentSettings]
