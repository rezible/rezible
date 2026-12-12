package slackagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/slack-go/slack"

	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/pkg/environments"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

const (
	actionIdSituationNoticeOpen = "situation_notice_open"
	// The incident buttons open their URLs: declaring an incident in Rezible, or the incident it is part of.
	actionIdSituationNoticeDeclareIncident = "situation_notice_declare_incident"
	actionIdSituationNoticeOpenIncident    = "situation_notice_open_incident"

	// maxNoticeSummaryRunes bounds the interpretation shown in a notice.
	maxNoticeSummaryRunes = 600
	// maxNoticeEnvironmentRunes bounds the environment and segments shown in a notice, well within
	// Slack's limit on a field.
	maxNoticeEnvironmentRunes = 100
	// maxNoticeTitleRunes is Slack's limit on a header's text.
	maxNoticeTitleRunes = 150
	// maxNoticeWatchFindings bounds the watch findings a notice lists; the rest are counted.
	maxNoticeWatchFindings = 3
	shortShaLength         = 7
)

// noticeContent is a notice's content, rendered as a Slack message.
type noticeContent integrations.SituationNoticeContent

// stageText says where the situation stands, without claiming that the problem is over.
func (c *noticeContent) stageText() string {
	situation := c.Situation
	if situation.ClosedAt != nil {
		if target := situation.Edges.MergedInto; target != nil {
			return fmt.Sprintf("Merged into <%s|%s>", c.MergedIntoURL, target.Reference())
		}
		return c.closedText()
	}
	if situation.MutedAt != nil {
		if situation.MuteReason != nil && *situation.MuteReason == sit.MuteReasonExpected {
			return "Muted (expected)"
		}
		return "Muted (not noteworthy)"
	}
	if situation.HoldUntil != nil && situation.HoldUntil.After(c.Now) {
		return "Held until " + slackintegration.SlackDate(*situation.HoldUntil)
	}
	return "Raised"
}

// closedText states who closed the situation and why: a person, or Rezible on what it saw.
func (c *noticeContent) closedText() string {
	if c.Situation.CloseReason == nil {
		return "Closed"
	}
	switch *c.Situation.CloseReason {
	case sit.CloseReasonClosed:
		return "Closed by a person"
	case sit.CloseReasonStabilized:
		return "Closed: signals stopped"
	case sit.CloseReasonDismissed:
		return "Closed: dismissed after it was muted"
	case sit.CloseReasonExpired:
		return "Closed: no longer watched"
	default:
		return "Closed"
	}
}

func (c *noticeContent) servicesText() string {
	if len(c.Services) == 0 {
		return "None identified"
	}
	names := make([]string, len(c.Services))
	for i, service := range c.Services {
		names[i] = slackintegration.EscapeText(service.State.DisplayName)
	}
	return strings.Join(names, ", ")
}

// environmentText names the situation's environment and the segments its observations stated, as
// "Production · EU, US / Cell 3".
func (c *noticeContent) environmentText() string {
	text := c.Situation.Edges.Environment.DisplayName
	if len(c.Segments) > 0 {
		paths := make([]string, len(c.Segments))
		for i, segment := range c.Segments {
			paths[i] = environments.PathLabel(segment.Path)
		}
		text += " · " + strings.Join(paths, ", ")
	}
	return slackintegration.TruncateRunes(text, maxNoticeEnvironmentRunes)
}

// deploymentText states the deployment as plain text: its URL comes from its source, and only links Rezible
// builds are links. The label states an order in time, not a cause.
func (c *noticeContent) deploymentText() string {
	deployment := c.Deployment
	parts := make([]string, 0, 5)
	if deployment.Service != nil {
		parts = append(parts, slackintegration.EscapeText(deployment.Service.State.DisplayName))
	}
	if environment := deployment.Deployment.ChangePoint.Edges.Environment; environment != nil {
		var segmentPath []string
		if deployment.Segment != nil {
			segmentPath = deployment.Segment.Path
		}
		envScope := environments.EnvironmentScopeLabel(environment.DisplayName, segmentPath, deployment.Relation)
		parts = append(parts, slackintegration.EscapeText(slackintegration.TruncateRunes(envScope, maxNoticeEnvironmentRunes)))
	}
	if deployment.Version != "" {
		parts = append(parts, slackintegration.EscapeText(deployment.Version))
	} else if sha := deployment.Sha; sha != "" {
		parts = append(parts, slackintegration.EscapeText(sha[:min(len(sha), shortShaLength)]))
	}
	if deployment.Status != "" && deployment.Status != projections.DeploymentStatusSucceeded {
		parts = append(parts, slackintegration.EscapeText(deployment.Status))
	}
	parts = append(parts, slackintegration.SlackDate(deployment.DeployedAt))
	return "Last deployment before it started: " + strings.Join(parts, " · ")
}

// watchText states the watch findings' recovery as stored, or nothing without findings. It lists the
// first few and counts the rest, keeping how many of those have unverified recovery.
func (c *noticeContent) watchText() string {
	if len(c.WatchFindings) == 0 {
		return ""
	}
	shown := c.WatchFindings[:min(len(c.WatchFindings), maxNoticeWatchFindings)]
	lines := make([]string, len(shown), len(shown)+1)
	for i, finding := range shown {
		service := "A service"
		if finding.Service != nil {
			name := slackintegration.TruncateRunes(finding.Service.State.DisplayName, maxNoticeEnvironmentRunes)
			service = slackintegration.EscapeText(name)
		}
		var recovery string
		switch finding.Status {
		case schematypes.WatchStatusRegression:
			recovery = "Watching for recovery."
		case schematypes.WatchStatusRecovered:
			recovery = "Recovered: the error rate returned within tolerance."
		case schematypes.WatchStatusRecoveryUnverified:
			recovery = "Recovery unverified: the error rate was not seen to recover before the watch ended."
		default:
			recovery = "No longer confirmed after the deployment's timing was corrected."
		}
		lines[i] = fmt.Sprintf("Error rate rose after a deployment of %s. %s", service, recovery)
	}
	if hidden := c.WatchFindings[len(shown):]; len(hidden) > 0 {
		more := fmt.Sprintf("And %d more", len(hidden))
		unverified := 0
		for _, finding := range hidden {
			if finding.Status == schematypes.WatchStatusRecoveryUnverified {
				unverified++
			}
		}
		if unverified > 0 {
			more += fmt.Sprintf(", %d with recovery unverified", unverified)
		}
		lines = append(lines, more+".")
	}
	return "*Watch:*\n" + strings.Join(lines, "\n")
}

// interpretationText shows the newest report published by a completed turn. Without one, it states what the
// investigation did, and what a person can do about it from the situation page.
func (c *noticeContent) interpretationText() string {
	progress := &c.Investigation
	if c.Report == nil {
		return "*Rezible's interpretation:* " + c.progressText()
	}
	summary := strings.TrimSpace(c.Report.Summary)
	if summary == "" {
		summary = strings.TrimSpace(c.Report.Text)
	}
	summary = slackintegration.EscapeText(slackintegration.TruncateRunes(summary, maxNoticeSummaryRunes))
	text := fmt.Sprintf("*Rezible's interpretation, as of %s:*\n%s", slackintegration.SlackDate(c.Report.CreatedAt), summary)
	if progress.LatestUpdateFailed() {
		text += "\nThe latest update failed" + clockSuffix(progress.LatestTurn.FinishedAt) + "."
		if !progress.Closed {
			text += " Retry from the situation page."
		}
	}
	return text
}

// progressText states what the investigation did without a report: the state's sentence, led by the close
// on a closed situation, then what a person can do.
func (c *noticeContent) progressText() string {
	progress := &c.Investigation
	state := progress.State()
	if state == situations.InvestigationInProgress {
		return "In progress."
	}
	text := c.stateSentence(state)
	if progress.Closed {
		return "Closed without a report. " + text
	}
	switch state {
	case situations.InvestigationFailed:
		text += " Retry from the situation page."
	case situations.InvestigationNotStartedLimit, situations.InvestigationNotStarted:
		// A muted situation is not investigated, so nobody can start one until it is unmuted.
		if !progress.Muted {
			text += " A person can start one from the situation page."
		}
	}
	return text
}

func (c *noticeContent) stateSentence(state situations.InvestigationState) string {
	var finishedAt *time.Time
	if latest := c.Investigation.LatestTurn; latest != nil {
		finishedAt = latest.FinishedAt
	}
	switch state {
	case situations.InvestigationFailed:
		return "The investigation failed" + clockSuffix(finishedAt) + "."
	case situations.InvestigationStopped:
		return "The investigation was stopped" + clockSuffix(finishedAt) + "."
	case situations.InvestigationNoReport:
		return "The investigation finished" + clockSuffix(finishedAt) + " without a report."
	case situations.InvestigationNotStartedLimit:
		return fmt.Sprintf("Not started: Rezible starts at most %d investigations an hour on its own, and had reached that.", situations.AutoInvestigationLimit)
	case situations.InvestigationNotStartedBudget:
		return "Not started: this organization has used its investigation budget for this month. It resets on the 1st at 00:00 UTC."
	case situations.InvestigationNotStartedMuted:
		return "Not started: the situation is muted."
	default:
		return "Not started."
	}
}

// clockSuffix is " at <time>", or nothing when the time is unknown.
func clockSuffix(at *time.Time) string {
	if at == nil {
		return ""
	}
	return " at " + slackintegration.SlackClock(*at)
}

// fallbackText is the message's plain text, shown in notifications.
func (c *noticeContent) fallbackText() string {
	return fmt.Sprintf("%s · %s · %s", c.Situation.Reference(), slackintegration.EscapeText(c.Situation.Title), c.stageText())
}

func (c *noticeContent) blocks() []slack.Block {
	// Plain text cannot form mentions or links, so the header is not escaped. It leads with the reference, so
	// cutting the title never loses it.
	title := slackintegration.TruncateRunes(c.Situation.Reference()+" · "+c.Situation.Title, maxNoticeTitleRunes)
	header := slack.NewHeaderBlock(slack.NewTextBlockObject(slack.PlainTextType, title, false, false))

	fields := []*slack.TextBlockObject{
		markdownText("*Stage*\n" + c.stageText()),
		markdownText("*Started*\n" + slackintegration.SlackDate(c.Situation.OpenedAt)),
		markdownText("*Services*\n" + c.servicesText()),
	}
	// The environment is plain text, so Slack does not read markup in it.
	if c.Situation.Edges.Environment != nil {
		fields = append(fields, slack.NewTextBlockObject(slack.PlainTextType, "Environment\n"+c.environmentText(), false, false))
	}
	blocks := []slack.Block{
		header,
		slack.NewSectionBlock(nil, fields, nil),
	}
	if c.Deployment != nil {
		deploymentText := markdownText(c.deploymentText())
		blocks = append(blocks, slack.NewSectionBlock(deploymentText, nil, nil))
	}
	if watch := c.watchText(); watch != "" {
		blocks = append(blocks, slack.NewSectionBlock(markdownText(watch), nil, nil))
	}
	interpretation := markdownText(c.interpretationText())
	blocks = append(blocks, slack.NewSectionBlock(interpretation, nil, nil))

	situationID := c.Situation.ID.String()
	open := slack.NewButtonBlockElement(actionIdSituationNoticeOpen, situationID,
		slack.NewTextBlockObject(slack.PlainTextType, "Open in Rezible", false, false))
	open.URL = c.SituationURL
	actions := []slack.BlockElement{open}
	if c.IncidentURL != "" {
		openIncident := slack.NewButtonBlockElement(actionIdSituationNoticeOpenIncident, situationID,
			slack.NewTextBlockObject(slack.PlainTextType, "Open incident", false, false))
		openIncident.URL = c.IncidentURL
		actions = append(actions, openIncident)
	} else if c.DeclareIncidentURL != "" {
		declare := slack.NewButtonBlockElement(actionIdSituationNoticeDeclareIncident, situationID,
			slack.NewTextBlockObject(slack.PlainTextType, "Declare incident", false, false))
		declare.URL = c.DeclareIncidentURL
		actions = append(actions, declare)
	}
	blocks = append(blocks, slack.NewActionBlock("situation_notice_actions", actions...))
	return blocks
}

// digest hashes the message as it is sent: its notification text and blocks.
func (c *noticeContent) digest() string {
	encoded, encodeErr := json.Marshal(struct {
		Text   string        `json:"text"`
		Blocks []slack.Block `json:"blocks"`
	}{Text: c.fallbackText(), Blocks: c.blocks()})
	if encodeErr != nil {
		// Without a digest every refresh edits the message, as it did before digests.
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// markdownText is mrkdwn that Slack shows verbatim: escaped source text cannot become a link or mention
// through Slack's automatic parsing, while Rezible's own <url|label> links and date tokens still work.
func markdownText(text string) *slack.TextBlockObject {
	return slack.NewTextBlockObject(slack.MarkdownType, text, false, true)
}

// messageOptions turn off Slack's parsing of the notification text, for posts and edits alike.
func (c *noticeContent) messageOptions() []slack.MsgOption {
	return []slack.MsgOption{
		slack.MsgOptionText(c.fallbackText(), false),
		slack.MsgOptionParse(false),
		slack.MsgOptionBlocks(c.blocks()...),
	}
}
