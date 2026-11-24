package slackincidents

import (
	"context"
	"log/slog"

	"github.com/rezible/rezible/ent"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/slack-go/slack/slackevents"
)

// RespondEventTypes is empty: the incidents app acts on commands and interactions, not on events.
func (a *App) RespondEventTypes() []slackevents.EventsAPIType {
	return []slackevents.EventsAPIType{}
}

func (a *App) EventsApiHandler() slackintegration.EventsApiHandler {
	return func(ctx context.Context, ii *ent.Integration, ev *slackevents.EventsAPIEvent) error {
		slog.WarnContext(ctx, "unhandled slack callback event", "innerEventType", ev.InnerEvent.Type)
		return nil
	}
}
