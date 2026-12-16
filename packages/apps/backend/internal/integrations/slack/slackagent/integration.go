package slackagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"

	"github.com/slack-go/slack"
	"golang.org/x/oauth2"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
)

const integrationName = "slack_agent"

func MakeIntegration(svc *slackintegration.AppService[*App]) *Integration {
	return &Integration{appSvc: svc}
}

type Integration struct {
	appSvc *slackintegration.AppService[*App]
}

func (i *Integration) Name() string {
	return integrationName
}

func (i *Integration) DisplayName() string {
	return "Slack Agent"
}

func (i *Integration) Description() string {
	return "Rezible Slack Agent"
}

func (i *Integration) Provider() string {
	return slackintegration.ProviderName
}

func (i *Integration) LifecycleService() rez.LifecycleService {
	if i.appSvc.HasLifecycle() {
		return i.appSvc
	}
	return nil
}

func (i *Integration) MessageHandlers() []rez.MessageEventHandler {
	return i.appSvc.MakeMessageHandlers()
}

var _ jobs.WorkerProvider = (*Integration)(nil)

func (i *Integration) JobWorkers() []jobs.WorkerDefinition {
	return i.appSvc.App().JobWorkers()
}

// capabilities are reported by every installation.
var capabilities = []string{"chat_context"}

func (i *Integration) Capabilities() []string {
	return capabilities
}

func (i *Integration) MaxInstalls() *int {
	return nil
}

func (i *Integration) IsAvailable() (bool, error) {
	return i.appSvc.Config().Enabled, nil
}

func (i *Integration) OAuthInstallRequired() bool {
	return true
}

func (i *Integration) InstallationLinks() []rez.IntegrationInstallationLink {
	return nil
}

// DeliversProviderEvents marks the integration as sending events as they happen. Slack sends messages from the channels the app is in.
func (i *Integration) DeliversProviderEvents() {}

func (i *Integration) WebhookHandler() http.Handler {
	return i.appSvc.WebhookHandler()
}

func (i *Integration) OAuth2Config() *oauth2.Config {
	return i.appSvc.OAuth2Config()
}

func (i *Integration) RetrieveInstallationTargetOptions(ctx context.Context, t *oauth2.Token) ([]rez.IntegrationInstallationTarget, error) {
	return i.appSvc.RetrieveInstallationTargetOptions(ctx, t)
}

func (i *Integration) DecodeInstallationConfig(cfg []byte) (rez.IntegrationInstallationConfig, error) {
	return i.appSvc.DecodeInstallationConfig(cfg)
}

func (i *Integration) ValidateUserSettings(m []byte) error {
	settings, decodeErr := integrations.DecodeUserSettings[UserSettings](m, integrations.SubmittedSettings)
	if decodeErr != nil {
		return decodeErr
	}
	if channelID := settings.SituationNoticeChannelID; channelID != "" && !channelIDPattern.MatchString(channelID) {
		return fmt.Errorf("%w: situation notice channel %q is not a Slack channel ID", errs.ErrInvalidInput, channelID)
	}
	return nil
}

var channelIDPattern = regexp.MustCompile(`^[CG][A-Z0-9]{2,}$`)

// UserSettings are an installation's settings, chosen by an admin.
type UserSettings struct {
	// SituationNoticeChannelID is where raised situations are announced; empty announces nothing.
	SituationNoticeChannelID string `json:"situation_notice_channel_id"`
}

func (i *Integration) GetInstalledIntegration(intg *ent.Integration) (rez.InstalledIntegration, error) {
	return i.makeInstalledIntegration(intg)
}

func (i *Integration) makeInstalledIntegration(intg *ent.Integration) (*InstalledIntegration, error) {
	cfg, cfgErr := i.appSvc.DecodeSavedInstallationConfig(intg)
	if cfgErr != nil {
		return nil, cfgErr
	}
	return &InstalledIntegration{intg: intg, config: cfg, clientOptions: i.appSvc.App().clientOptions()}, nil
}

type InstalledIntegration struct {
	intg          *ent.Integration
	config        *slackintegration.InstallationConfig
	clientOptions []slack.Option
}

func (ii *InstalledIntegration) Integration() *ent.Integration {
	return ii.intg
}

func (ii *InstalledIntegration) ProviderName() string {
	return slackintegration.ProviderName
}

func (ii *InstalledIntegration) Config() rez.IntegrationInstallationConfig {
	return slackintegration.MakeInstallationConfig(integrationName, ii.config)
}

func (ii *InstalledIntegration) Capabilities() []string {
	return append(slices.Clone(capabilities), integrations.ConfiguredCapabilities(ii)...)
}

var _ integrations.ChatChannelQuerier = (*InstalledIntegration)(nil)

func (ii *InstalledIntegration) ListChatChannels(ctx context.Context, params integrations.ListChatChannelsParams) (*integrations.ChatChannelPage, error) {
	cw, clientErr := ii.clientWrapper()
	if clientErr != nil {
		return nil, clientErr
	}
	return slackintegration.ListChatChannels(ctx, cw.Client(), params)
}

var _ integrations.DirectMessageSender = (*InstalledIntegration)(nil)

func (ii *InstalledIntegration) DirectMessageDescription() string {
	return "a Slack direct message"
}

func (ii *InstalledIntegration) SendDirectMessage(ctx context.Context, recipient *ent.User, message *integrations.DirectMessage) error {
	if recipient.ChatID == "" {
		return integrations.ErrNoRecipient
	}
	client, clientErr := ii.clientWrapper()
	if clientErr != nil {
		return clientErr
	}
	text := slackintegration.EscapeText(message.Text)
	if message.LinkURL != "" {
		text += "\n<" + message.LinkURL + "|" + slackintegration.EscapeText(message.LinkLabel) + ">"
	}
	block := slack.NewSectionBlock(slack.NewTextBlockObject(slack.MarkdownType, text, false, true), nil, nil)
	_, sendErr := client.PostMessage(ctx, recipient.ChatID,
		slack.MsgOptionBlocks(block),
		slack.MsgOptionText(text, false),
		slack.MsgOptionDisableLinkUnfurl(),
		slack.MsgOptionParse(false))
	var apiErr slack.SlackErrorResponse
	if errors.As(sendErr, &apiErr) && (apiErr.Err == "user_not_found" || apiErr.Err == "channel_not_found") {
		return integrations.ErrNoRecipient
	}
	return sendErr
}
