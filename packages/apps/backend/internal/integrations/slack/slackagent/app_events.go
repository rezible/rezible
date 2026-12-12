package slackagent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"

	"github.com/rezible/rezible/ent"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/pkg/execution"
)

func (a *App) RespondEventTypes() []slackevents.EventsAPIType {
	return []slackevents.EventsAPIType{
		slackevents.AppHomeOpened,
		slackevents.AppMention,
		slackevents.Message,
	}
}

func (a *App) EventsApiHandler() slackintegration.EventsApiHandler {
	return func(ctx context.Context, ii *ent.Integration, ev *slackevents.EventsAPIEvent) error {
		cw, cwErr := a.newClientWrapper(ii)
		if cwErr != nil {
			return fmt.Errorf("failed to create client wrapper: %w", cwErr)
		}

		switch data := ev.InnerEvent.Data.(type) {
		case *slackevents.AppHomeOpenedEvent:
			return a.onUserHomeOpenedEvent(ctx, cw, data)
		case *slackevents.AppMentionEvent:
			return a.onMentionEvent(ctx, cw, data)
		case *slackevents.MessageEvent:
			return a.onMessageEvent(ctx, cw, data)
		default:
			slog.Warn("unhandled slack callback event", "innerEventType", ev.InnerEvent.Type)
			return nil
		}
	}
}

func (a *App) onMentionEvent(ctx context.Context, cw *slackintegration.ClientWrapper, data *slackevents.AppMentionEvent) error {
	userCtx, lookupErr := slackintegration.LookupUserContext(ctx, a.users, data.User)
	if errors.Is(lookupErr, slackintegration.ErrChatUserNotFound) {
		return a.replyUnknownMentioningUser(ctx, cw, data)
	}
	if lookupErr != nil {
		return fmt.Errorf("lookup mentioning user: %w", lookupErr)
	}
	cleanedText := strings.TrimSpace(mentionRe.ReplaceAllString(data.Text, ""))
	if command, isCommand := a.readRecordActionCommand(cleanedText); isCommand {
		return a.recordMentionedAction(userCtx, cw, data, command)
	}
	userID, _ := execution.GetContext(userCtx).UserID()
	return a.onAgentMentionedByUser(ctx, userID, cw, data)
}

// replyUnknownMentioningUser tells the Slack user who mentioned the app, and only them, that Rezible does
// not know them yet.
func (a *App) replyUnknownMentioningUser(ctx context.Context, cw *slackintegration.ClientWrapper, data *slackevents.AppMentionEvent) error {
	return a.replyEphemeral(ctx, cw, data, slackintegration.UnknownUserText)
}

// replyEphemeral answers the mention in its thread, visibly only to the user who mentioned the app.
func (a *App) replyEphemeral(ctx context.Context, cw *slackintegration.ClientWrapper, data *slackevents.AppMentionEvent, text string) error {
	threadTs := data.ThreadTimeStamp
	if threadTs == "" {
		threadTs = data.TimeStamp
	}
	reply := []slack.MsgOption{
		slack.MsgOptionText(text, false),
		slack.MsgOptionTS(threadTs),
	}
	if _, replyErr := cw.PostEphemeralMessage(ctx, data.Channel, data.User, reply...); replyErr != nil {
		return fmt.Errorf("reply to mentioning user: %w", replyErr)
	}
	return nil
}

var mentionRe = regexp.MustCompile(`<@([^>]+)>`)

func (a *App) onMessageEvent(ctx context.Context, cw *slackintegration.ClientWrapper, data *slackevents.MessageEvent) error {
	if data.ChannelType != slackevents.ChannelTypeChannel {
		return nil
	}
	return a.onChannelMessageEvent(ctx, cw, data)
}

func (a *App) onChannelMessageEvent(ctx context.Context, cw *slackintegration.ClientWrapper, data *slackevents.MessageEvent) error {
	if data.User == "" || data.BotID != "" || data.SubType != "" || data.ThreadTimeStamp == "" || data.ThreadTimeStamp == data.TimeStamp {
		return nil
	}

	if cleanedText := strings.TrimSpace(mentionRe.ReplaceAllString(data.Text, "")); cleanedText == "" {
		return nil
	}

	res := &agentThreadBindingResource{
		ChannelId: data.Channel,
		ThreadTs:  data.ThreadTimeStamp,
	}

	binding, bindingErr := a.lookupSlackThreadBinding(ctx, cw.Integration().ID, res)
	if bindingErr != nil {
		if ent.IsNotFound(bindingErr) {
			return nil
		}
		return fmt.Errorf("lookup slack thread binding: %w", bindingErr)
	}

	//usr, usrErr := a.users.Get(ctx, user.ChatID(data.User))
	//if usrErr != nil {
	//	return fmt.Errorf("failed to lookup chat user: %w", usrErr)
	//}

	return a.onBoundAgentThreadUserMessage(ctx, binding, data.Message)
}

func (a *App) onUserHomeOpenedEvent(ctx context.Context, cw *slackintegration.ClientWrapper, data *slackevents.AppHomeOpenedEvent) error {
	homeView, viewErr := a.userHomeView(ctx, data.User)
	if viewErr != nil {
		return fmt.Errorf("failed to create user home view: %w", viewErr)
	}

	req := slack.PublishViewContextRequest{
		UserID: data.User,
		View:   *homeView,
		Hash:   nil,
	}
	resp, publishErr := cw.Client().PublishViewContext(ctx, req)
	if publishErr != nil {
		slackintegration.LogSlackViewErrorResponse(slog.Default(), publishErr, resp)
		return fmt.Errorf("failed to publish user home view: %w", publishErr)
	}

	return nil
}
