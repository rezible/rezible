package integrations

import (
	"context"
	"errors"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/situations"
)

// ChatChannelQuerier lists channels from a chat provider on demand. Results are
// returned to the caller and are never ingested as provider events.
type ChatChannelQuerier interface {
	ListChatChannels(ctx context.Context, params ListChatChannelsParams) (*ChatChannelPage, error)
}

const (
	DefaultChatChannelPageSize = 100
	MaxChatChannelPageSize     = 200
)

type ListChatChannelsParams struct {
	Cursor         string // opaque provider cursor from a previous page; empty for the first page
	Limit          int    // 0 uses DefaultChatChannelPageSize
	IncludePrivate bool   // backend-only; the API always sends false
}

type ChatChannel struct {
	ID         string
	Name       string
	IsPrivate  bool
	IsArchived bool
	IsMember   bool // the app's bot is a member, not the current user
}

type ChatChannelPage struct {
	Channels   []ChatChannel
	NextCursor string // empty when the provider reports no more pages
}

// SituationNoticeSender posts an installation's notices of raised situations to the chat channel its admin
// chose, and edits them as the situations change. Errors it returns are shown to people when they are
// NoticeDeliveryErrors.
type SituationNoticeSender interface {
	// SituationNoticeChannel is the channel notices are posted to, or empty to post none.
	SituationNoticeChannel() string
	// PostSituationNotice posts the notice and returns the reference its message is edited by.
	PostSituationNotice(ctx context.Context, channelID string, content *SituationNoticeContent) (string, error)
	UpdateSituationNotice(ctx context.Context, channelID, messageRef string, content *SituationNoticeContent) error
	// SituationNoticeDigest is a digest of what a message of the content shows: equal digests show the same.
	SituationNoticeDigest(content *SituationNoticeContent) string
	// SituationNoticeLink is the link to the posted notice's message.
	SituationNoticeLink(ctx context.Context, channelID, messageRef string) (string, error)
	ChatChannelName(ctx context.Context, channelID string) (string, error)
}

// SituationNoticeContent is what a notice shows, read when it is delivered.
type SituationNoticeContent struct {
	// Situation is loaded with its environment and the situation it was merged into, if any.
	Situation *ent.Situation
	Services  []*ent.KnowledgeEntity
	// Segments are the distinct segments the situation's observations stated, sorted by path.
	Segments []rez.EnvironmentScopeSegment
	// Deployment is the latest deployment before the situation started, or nil to omit it.
	Deployment *rez.ServiceDeployment
	// WatchFindings are the watch findings the situation observes, oldest first.
	WatchFindings []SituationNoticeWatchFinding
	// Report is the investigation's latest completed report, or nil while there is none.
	Report *ent.InvestigationReport
	// Investigation is what the situation's investigation has done, stated without a report or after one.
	Investigation situations.InvestigationProgress
	// SituationURL links to the situation.
	SituationURL string
	// MergedIntoURL links to the situation it was merged into, if any.
	MergedIntoURL string
	// IncidentURL links to the newest unresolved incident the situation is part of, if any. Otherwise
	// DeclareIncidentURL opens the declare dialog for the situation, when declaring is possible.
	IncidentURL        string
	DeclareIncidentURL string
	Now                time.Time
}

// SituationNoticeWatchFinding is a watch finding of a service, with its watch's current assessment.
type SituationNoticeWatchFinding struct {
	Service *ent.KnowledgeEntity
	Status  schematypes.WatchStatus
}

// NoticeDeliveryError is a notice the provider did not accept. Reason is shown to people, so it never
// holds credentials.
type NoticeDeliveryError struct {
	Reason string
	Err    error
}

func (e *NoticeDeliveryError) Error() string {
	return e.Reason
}

func (e *NoticeDeliveryError) Unwrap() error {
	return e.Err
}

// DirectMessageSender renders and sends plain text to a member's chat account.
type DirectMessageSender interface {
	SendDirectMessage(context.Context, *ent.User, *DirectMessage) error
	// DirectMessageDescription says how a member receives a message sent this way, such as "a Slack direct
	// message".
	DirectMessageDescription() string
}

type DirectMessage struct {
	Text      string
	LinkURL   string
	LinkLabel string
}

var ErrNoRecipient = errors.New("no chat recipient")
