package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/rezible/rezible/ent"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/integrations"
)

type IntegrationsHandler interface {
	GetInstallableIntegrations(context.Context, *GetInstallableIntegrationsRequest) (*GetInstallableIntegrationsResponse, error)

	InstallIntegration(context.Context, *InstallIntegrationRequest) (*InstallIntegrationResponse, error)

	StartIntegrationOAuthFlow(context.Context, *StartIntegrationOAuthFlowRequest) (*StartIntegrationOAuthFlowResponse, error)
	CompleteIntegrationOAuthFlow(context.Context, *CompleteIntegrationOAuthFlowRequest) (*CompleteIntegrationOAuthFlowResponse, error)

	ListIntegrationInstallTargets(context.Context, *ListIntegrationInstallTargetsRequest) (*ListIntegrationInstallTargetsResponse, error)
	InstallIntegrationFromTargets(context.Context, *InstallIntegrationFromTargetsRequest) (*InstallIntegrationFromTargetsResponse, error)

	ListIntegrationInstallations(context.Context, *ListIntegrationInstallationsRequest) (*ListIntegrationInstallationsResponse, error)
	GetIntegrationInstallation(context.Context, *GetIntegrationInstallationRequest) (*GetIntegrationInstallationResponse, error)
	UpdateIntegrationInstallation(context.Context, *UpdateIntegrationInstallationRequest) (*UpdateIntegrationInstallationResponse, error)
	DeleteIntegrationInstallation(context.Context, *DeleteIntegrationInstallationRequest) (*DeleteIntegrationInstallationResponse, error)
	IssueIntegrationWebhookToken(context.Context, *IssueIntegrationWebhookTokenRequest) (*IssueIntegrationWebhookTokenResponse, error)

	RequestIntegrationEventSync(context.Context, *RequestIntegrationEventSyncRequest) (*RequestIntegrationEventSyncResponse, error)
	ListIntegrationEventSyncRun(context.Context, *ListIntegrationEventSyncRunRequest) (*ListIntegrationEventSyncRunResponse, error)

	ListIntegrationChatChannels(context.Context, *ListIntegrationChatChannelsRequest) (*ListIntegrationChatChannelsResponse, error)
	CheckIntegrationHealth(context.Context, *CheckIntegrationHealthRequest) (*CheckIntegrationHealthResponse, error)

	GetDirectMessageDelivery(context.Context, *GetDirectMessageDeliveryRequest) (*GetDirectMessageDeliveryResponse, error)
}

func (o operations) RegisterIntegrations(api huma.API) {
	huma.Register(api, GetInstallableIntegrations, o.GetInstallableIntegrations)

	huma.Register(api, InstallIntegration, o.InstallIntegration)
	huma.Register(api, InstallIntegrationFromTargets, o.InstallIntegrationFromTargets)

	huma.Register(api, StartIntegrationOAuthFlow, o.StartIntegrationOAuthFlow)
	huma.Register(api, ListIntegrationInstallTargets, o.ListIntegrationInstallTargets)
	huma.Register(api, CompleteIntegrationOAuthFlow, o.CompleteIntegrationOAuthFlow)

	huma.Register(api, GetIntegrationInstallation, o.GetIntegrationInstallation)
	huma.Register(api, ListIntegrationInstallations, o.ListIntegrationInstallations)
	huma.Register(api, UpdateIntegrationInstallation, o.UpdateIntegrationInstallation)
	huma.Register(api, DeleteIntegrationInstallation, o.DeleteIntegrationInstallation)
	huma.Register(api, IssueIntegrationWebhookToken, o.IssueIntegrationWebhookToken)

	huma.Register(api, RequestIntegrationEventSync, o.RequestIntegrationEventSync)
	huma.Register(api, ListIntegrationEventSyncRuns, o.ListIntegrationEventSyncRun)

	huma.Register(api, ListIntegrationChatChannels, o.ListIntegrationChatChannels)
	huma.Register(api, CheckIntegrationHealth, o.CheckIntegrationHealth)

	huma.Register(api, GetDirectMessageDelivery, o.GetDirectMessageDelivery)
}

type (
	InstallableIntegration struct {
		Name           string                       `json:"name"`
		DisplayName    string                       `json:"displayName"`
		Description    string                       `json:"description"`
		Provider       string                       `json:"provider"`
		MaxInstalls    *int                         `json:"maxInstalls,omitempty"`
		OAuthInstall   bool                         `json:"oauthInstall"`
		Capabilities   []string                     `json:"capabilities"`
		Links          []InstallableIntegrationLink `json:"links"`
		ReceivesEvents bool                         `json:"receivesEvents" doc:"Whether installations send Rezible events, as they happen or by sync"`
	}

	InstallableIntegrationLink struct {
		Kind  string `json:"kind" doc:"Stable identifier for the link purpose, such as install_app"`
		Label string `json:"label"`
		Url   string `json:"url" format:"uri"`
	}

	IntegrationInstallation struct {
		Id         uuid.UUID                         `json:"id"`
		Attributes IntegrationInstallationAttributes `json:"attributes"`
	}

	IntegrationInstallationAttributes struct {
		Provider                string            `json:"provider"`
		Name                    string            `json:"name"`
		DisplayName             string            `json:"displayName"`
		ProviderInstallationRef string            `json:"providerInstallationRef"`
		Metadata                map[string]string `json:"metadata,omitempty" doc:"Read-only facts about the installation, defined by its integration"`
		WebhookUrlIssued        bool              `json:"webhookUrlIssued" doc:"Whether a webhook URL has been issued; issuing another replaces it"`
		UserSettings            map[string]any    `json:"userSettings"`
		Capabilities            []string          `json:"capabilities"`
		LastEventReceivedAt     *time.Time        `json:"lastEventReceivedAt" doc:"When the installation last sent new events, updated at most once a minute; null if it never has"`
		LastSyncedAt            *time.Time        `json:"lastSyncedAt" doc:"When a sync of the installation's sources last finished without errors; null if none has"`
	}

	IntegrationOAuthInstallResult struct {
		TargetSelectionRequired bool                       `json:"targetSelectionRequired"`
		Installed               []IntegrationInstallation  `json:"installed,omitempty"`
		InstallTargetOptions    []IntegrationInstallTarget `json:"installTargetOptions,omitempty"`
	}

	IntegrationInstallTarget struct {
		ResourceRef ProviderResourceRef `json:"resourceRef"`
		DisplayName string              `json:"displayName"`
	}

	IntegrationWebhookUrl struct {
		Url string `json:"url" format:"uri" doc:"The installation's webhook URL. It contains a secret token and is shown only once."`
	}

	IntegrationOAuthFlow struct {
		FlowUrl string `json:"flow_url"`
	}

	IntegrationEventSyncRun struct {
		Id         uuid.UUID                         `json:"id"`
		Attributes IntegrationEventSyncRunAttributes `json:"attributes"`
	}

	IntegrationEventSyncRunAttributes struct {
		Status     string     `json:"status" enum:"queued,started,complete,error"`
		StartedAt  time.Time  `json:"startedAt"`
		FinishedAt *time.Time `json:"finishedAt"`
	}

	ChatChannelsPage struct {
		Channels   []ChatChannel `json:"channels"`
		NextCursor string        `json:"nextCursor,omitempty"`
	}

	ChatChannel struct {
		Id         string `json:"id"`
		Name       string `json:"name"`
		IsPrivate  bool   `json:"isPrivate"`
		IsArchived bool   `json:"isArchived"`
		IsMember   bool   `json:"isMember" doc:"Whether the integration's bot is a member of the channel"`
	}

	IntegrationHealthCheck struct {
		Ok    bool   `json:"ok"`
		Error string `json:"error,omitempty" doc:"Why the check failed, when it did"`
	}

	// DirectMessageDelivery says how the organization's connected integrations send members direct messages.
	DirectMessageDelivery struct {
		Delivery    string `json:"delivery" enum:"direct_message,none,unknown" doc:"direct_message when a connected integration sends direct messages, none when no connected integration can, and unknown when an installation that might could not be resolved"`
		Description string `json:"description,omitempty" doc:"How a member receives the message, such as 'a Slack direct message'; set when delivery is direct_message"`
	}
)

func InstallableIntegrationFromPackage(p rez.IntegrationDefinition) InstallableIntegration {
	links := make([]InstallableIntegrationLink, 0)
	for _, link := range p.InstallationLinks() {
		apiLink := InstallableIntegrationLink{
			Kind:  link.Kind,
			Label: link.Label,
			Url:   link.URL,
		}
		links = append(links, apiLink)
	}
	return InstallableIntegration{
		ReceivesEvents: integrations.ReceivesEvents(p),
		Name:           p.Name(),
		DisplayName:    p.DisplayName(),
		Description:    p.Description(),
		Provider:       p.Provider(),
		OAuthInstall:   p.OAuthInstallRequired(),
		MaxInstalls:    p.MaxInstalls(),
		Capabilities:   capabilityList(p.Capabilities()),
		Links:          links,
	}
}

// capabilityList encodes no capabilities as an empty list rather than null.
func capabilityList(capabilities []string) []string {
	if capabilities == nil {
		return []string{}
	}
	return capabilities
}

func IntegrationInstallationFromRez(ii rez.InstalledIntegration) IntegrationInstallation {
	intg := ii.Integration()
	// Settings are validated before they are stored, so they decode unless absent or null.
	var userSettings map[string]any
	_ = json.Unmarshal(intg.UserSettings, &userSettings)
	if userSettings == nil {
		userSettings = map[string]any{}
	}
	attrs := IntegrationInstallationAttributes{
		Provider:                intg.Provider,
		Name:                    intg.Name,
		DisplayName:             intg.DisplayName,
		ProviderInstallationRef: intg.ProviderInstallationRef,
		UserSettings:            userSettings,
		Capabilities:            capabilityList(ii.Capabilities()),
		// Ent scans a NULL hash into an empty slice, not a nil pointer.
		WebhookUrlIssued: intg.WebhookTokenHash != nil && len(*intg.WebhookTokenHash) > 0,
	}
	if activity := intg.Edges.Activity; activity != nil {
		attrs.LastEventReceivedAt = activity.LastEventReceivedAt
		attrs.LastSyncedAt = activity.LastSyncedAt
	}
	if withMetadata, ok := ii.(integrations.InstalledIntegrationWithMetadata); ok {
		attrs.Metadata = withMetadata.Metadata()
	}
	return IntegrationInstallation{Id: intg.ID, Attributes: attrs}
}

func IntegrationInstallTargetOptionsFromRez(targets []rez.IntegrationInstallationTarget) []IntegrationInstallTarget {
	res := make([]IntegrationInstallTarget, len(targets))
	for i, t := range targets {
		ref := t.Config.InstallationTargetRef()
		res[i] = IntegrationInstallTarget{
			ResourceRef: ProviderResourceRefFromRez(ref),
			DisplayName: t.DisplayName,
		}
	}
	return res
}

func IntegrationOAuthFlowResultFromRez(result *rez.CompleteIntegrationOAuth2FlowResult) IntegrationOAuthInstallResult {
	res := IntegrationOAuthInstallResult{
		TargetSelectionRequired: result.InstallationTargetSelectionRequired,
	}
	if res.TargetSelectionRequired {
		res.InstallTargetOptions = IntegrationInstallTargetOptionsFromRez(result.InstallationTargetOptions)
	} else {
		res.Installed = make([]IntegrationInstallation, len(result.Installed))
		for i, ci := range result.Installed {
			res.Installed[i] = IntegrationInstallationFromRez(ci)
		}
	}
	return res
}

func IntegrationEventSyncRunFromEnt(r *ent.IntegrationEventSyncRun) IntegrationEventSyncRun {
	attrs := IntegrationEventSyncRunAttributes{
		Status:     r.Status.String(),
		StartedAt:  r.StartedAt,
		FinishedAt: r.FinishedAt,
	}
	return IntegrationEventSyncRun{Id: r.ID, Attributes: attrs}
}

func ChatChannelsPageFromIntegrations(page *integrations.ChatChannelPage) ChatChannelsPage {
	channels := make([]ChatChannel, len(page.Channels))
	for i, ch := range page.Channels {
		channels[i] = ChatChannel{
			Id:         ch.ID,
			Name:       ch.Name,
			IsPrivate:  ch.IsPrivate,
			IsArchived: ch.IsArchived,
			IsMember:   ch.IsMember,
		}
	}
	return ChatChannelsPage{Channels: channels, NextCursor: page.NextCursor}
}

func DirectMessageDeliveryFromSenders(senders *integrations.DirectMessageSenders) DirectMessageDelivery {
	description, known := senders.Description()
	if !known {
		return DirectMessageDelivery{Delivery: "unknown"}
	}
	if description == "" {
		return DirectMessageDelivery{Delivery: "none"}
	}
	return DirectMessageDelivery{Delivery: "direct_message", Description: description}
}

var integrationsTags = []string{"Integrations"}

var GetInstallableIntegrations = huma.Operation{
	OperationID: "get-installable-integrations",
	Method:      http.MethodGet,
	Path:        "/integrations",
	Summary:     "Get Installable Integrations",
	Description: "Lists integrations that can be newly installed for the current organization.",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
}

type GetInstallableIntegrationsRequest EmptyRequest
type GetInstallableIntegrationsResponse CollectionResponse[InstallableIntegration]

var InstallIntegration = huma.Operation{
	OperationID: "install-integration",
	Method:      http.MethodPost,
	Path:        "/integrations/install/{name}",
	Summary:     "Install an Integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type InstallIntegrationRequestAttributes struct {
	Config map[string]any `json:"config"`
}
type InstallIntegrationRequest NameRequest[InstallIntegrationRequestAttributes]
type InstallIntegrationResponse ItemResponse[IntegrationInstallation]

var ListIntegrationInstallTargets = huma.Operation{
	OperationID: "list-integration-install-targets",
	Method:      http.MethodGet,
	Path:        "/integrations/install_targets",
	Summary:     "List integration installation targets requiring selection",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type ListIntegrationInstallTargetsRequest EmptyRequest
type ListIntegrationInstallTargetsResponse CollectionResponse[IntegrationInstallTarget]

var InstallIntegrationFromTargets = huma.Operation{
	OperationID: "install-integration-from-targets",
	Method:      http.MethodPost,
	Path:        "/integrations/install/{name}/targets",
	Summary:     "Select installation targets for an Integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type InstallIntegrationFromTargetsRequestAttributes struct {
	ResourceRefs []string `json:"resourceRefs"`
}
type InstallIntegrationFromTargetsRequest NameRequest[InstallIntegrationFromTargetsRequestAttributes]
type InstallIntegrationFromTargetsResponse CollectionResponse[IntegrationInstallation]

var StartIntegrationOAuthFlow = huma.Operation{
	OperationID: "start-integration-oauth-flow",
	Method:      http.MethodPost,
	Path:        "/integrations/install/{name}/oauth/start",
	Summary:     "Start OAuth flow for an Integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type StartIntegrationOAuthFlowRequest EmptyNameRequest
type StartIntegrationOAuthFlowResponse ItemResponse[IntegrationOAuthFlow]

var CompleteIntegrationOAuthFlow = huma.Operation{
	OperationID: "complete-integration-oauth-flow",
	Method:      http.MethodPost,
	Path:        "/integrations/install/{name}/oauth/complete",
	Summary:     "Complete OAuth flow for an Integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type CompleteIntegrationOAuthFlowRequestAttributes struct {
	Code           string  `json:"code"`
	State          string  `json:"state"`
	ClientVerifier *string `json:"client_verifier,omitempty"`
}
type CompleteIntegrationOAuthFlowRequest NameRequest[CompleteIntegrationOAuthFlowRequestAttributes]
type CompleteIntegrationOAuthFlowResponse ItemResponse[IntegrationOAuthInstallResult]

var ListIntegrationInstallations = huma.Operation{
	OperationID: "list-integration-installations",
	Method:      http.MethodGet,
	Path:        "/integrations/installations",
	Summary:     "List Installed Integrations",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
}

type ListIntegrationInstallationsRequest EmptyRequest
type ListIntegrationInstallationsResponse ItemResponse[[]IntegrationInstallation]

var GetIntegrationInstallation = huma.Operation{
	OperationID: "get-integration-installation",
	Method:      http.MethodGet,
	Path:        "/integrations/installations/{id}",
	Summary:     "Get an Integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
}

type GetIntegrationInstallationRequest IdRequest
type GetIntegrationInstallationResponse ItemResponse[IntegrationInstallation]

var UpdateIntegrationInstallation = huma.Operation{
	OperationID: "update-integration-installation",
	Method:      http.MethodPatch,
	Path:        "/integrations/installations/{id}",
	Summary:     "Update an installed Integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type UpdateIntegrationInstallationRequestAttributes struct {
	UserSettings map[string]any `json:"userSettings"`
}
type UpdateIntegrationInstallationRequest IdRequestWithBody[UpdateIntegrationInstallationRequestAttributes]
type UpdateIntegrationInstallationResponse ItemResponse[IntegrationInstallation]

var DeleteIntegrationInstallation = huma.Operation{
	OperationID: "delete-integration-installation",
	Method:      http.MethodDelete,
	Path:        "/integrations/installations/{id}",
	Summary:     "Delete an Integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type DeleteIntegrationInstallationRequest IdRequest
type DeleteIntegrationInstallationResponse EmptyResponse

var IssueIntegrationWebhookToken = huma.Operation{
	OperationID: "issue-integration-webhook-token",
	Method:      http.MethodPost,
	Path:        "/integrations/installations/{id}/webhook-token",
	Summary:     "Issue a webhook URL for an installed Integration",
	Description: "Issues a new webhook token for the installation, replacing any earlier one, and returns the full webhook URL. The URL is not stored and cannot be retrieved again.",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type IssueIntegrationWebhookTokenRequest IdRequest
type IssueIntegrationWebhookTokenResponse struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Data IntegrationWebhookUrl `json:"data"`
	}
}

var RequestIntegrationEventSync = huma.Operation{
	OperationID: "request-integration-event-sync",
	Method:      http.MethodPost,
	Path:        "/integrations/installations/{id}/sync/start",
	Summary:     "Request a manual event sync for an integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type RequestIntegrationEventSyncRequestAttributes struct {
	Sources []string `json:"sources,omitempty"`
}
type RequestIntegrationEventSyncRequest IdRequestWithBody[RequestIntegrationEventSyncRequestAttributes]
type RequestIntegrationEventSyncResponse EmptyResponse

var ListIntegrationEventSyncRuns = huma.Operation{
	OperationID: "list-integration-event-sync-runs",
	Method:      http.MethodGet,
	Path:        "/integrations/installations/{id}/sync",
	Summary:     "Get event sync runs for an integration",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
}

type ListIntegrationEventSyncRunRequest IdRequest
type ListIntegrationEventSyncRunResponse CollectionResponse[IntegrationEventSyncRun]

var ListIntegrationChatChannels = huma.Operation{
	OperationID: "list-integration-chat-channels",
	Method:      http.MethodGet,
	Path:        "/integrations/installations/{id}/chat-channels",
	Summary:     "List chat channels for an integration",
	Description: "Reads one page of public channels from the provider. Results are not stored.",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(http.StatusTooManyRequests),
	Security:    ManageOrganizationSecurity,
}

type ListIntegrationChatChannelsRequest struct {
	Id     uuid.UUID `path:"id"`
	Cursor string    `query:"cursor" required:"false" doc:"Opaque provider cursor from a previous page"`
	Limit  int       `query:"limit" minimum:"1" maximum:"200" default:"100" required:"false" nullable:"false"`
}
type ListIntegrationChatChannelsResponse ItemResponse[ChatChannelsPage]

var CheckIntegrationHealth = huma.Operation{
	OperationID: "check-integration-health",
	Method:      http.MethodPost,
	Path:        "/integrations/installations/{id}/health-check",
	Summary:     "Check an integration's connection",
	Description: "Checks whether the installation can currently reach its provider. A failed check is a successful response with ok false.",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type CheckIntegrationHealthRequest IdRequest
type CheckIntegrationHealthResponse ItemResponse[IntegrationHealthCheck]

var GetDirectMessageDelivery = huma.Operation{
	OperationID: "get-direct-message-delivery",
	Method:      http.MethodGet,
	Path:        "/integrations/direct-messages",
	Summary:     "Get how members are sent direct messages",
	Description: "Says whether a connected integration can send members direct messages, such as review requests.",
	Tags:        integrationsTags,
	Errors:      ErrorCodes(),
}

type GetDirectMessageDeliveryRequest EmptyRequest
type GetDirectMessageDeliveryResponse ItemResponse[DirectMessageDelivery]
