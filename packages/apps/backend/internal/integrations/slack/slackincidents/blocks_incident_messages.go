package slackincidents

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/slack-go/slack"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	ic "github.com/rezible/rezible/ent/incidentchange"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	"github.com/rezible/rezible/internal/integrations/slack"
)

const (
	actionCallbackIdIncidentDetailsModalButton   = "open_incident_details_modal"
	actionCallbackIdIncidentMilestoneModalButton = "open_incident_milestone_modal"
	actionCallbackIdIncidentOpen                 = "open_incident"

	// maxHeaderRunes is Slack's limit on a header's text.
	maxHeaderRunes = 150
	// Slack limits a section's text to 3000 characters and a field or context element to 2000. Text people
	// wrote is capped below those, leaving room for what Rezible adds around it.
	maxNameRunes        = 200
	maxTitleRunes       = 500
	maxDescriptionRunes = 1500
	maxRolesRunes       = 2900
	// maxBriefSectionRunes keeps each brief section within Slack's limit on a section's text.
	maxBriefSectionRunes = 2900
	// maxBriefLines is how many lines one brief section lists.
	maxBriefLines = 5
)

// escaped is text people wrote, escaped and cut to the limit.
func escaped(text string, limit int) string {
	return slackintegration.TruncateRunes(slackintegration.EscapeText(text), limit)
}

// incidentMessages renders an incident's Slack messages. Text people wrote is escaped; only links Rezible
// builds, HTTPS links to a code forge's pull requests, and mentions it builds from chat IDs, are links.
type incidentMessages struct {
	inc         *ent.Incident
	incidentUrl string
	// brief is the incident's live resolution brief, which the details message shows; nil on other messages.
	brief *rez.IncidentBrief
}

// title leads with the reference, so cutting the title never loses it.
func (m incidentMessages) title() string {
	return m.inc.Reference() + " · " + escaped(m.inc.Title, maxTitleRunes)
}

func (m incidentMessages) severityText() string {
	if sev := m.inc.Edges.Severity; sev != nil {
		return escaped(sev.Name, maxNameRunes)
	}
	return "None"
}

func (m incidentMessages) typeText() string {
	if incType := m.inc.Edges.Type; incType != nil {
		return escaped(incType.Name, maxNameRunes)
	}
	return "None"
}

func (m incidentMessages) statusText() string {
	return responseStateLabels[m.inc.ResponseState]
}

var responseStateLabels = map[incident.ResponseState]string{
	incident.ResponseStateStarted:   "Started",
	incident.ResponseStateMitigated: "Mitigated",
	incident.ResponseStateResolved:  "Resolved",
}

func (m incidentMessages) declaredByText() string {
	if declarer := m.inc.Edges.DeclaredBy; declarer != nil {
		return mention(declarer)
	}
	return "Rezible"
}

// rolesText lists who holds each role, one line per role, ordered by role name.
func (m incidentMessages) rolesText() string {
	holders := map[string][]*ent.User{}
	for _, assignment := range m.inc.Edges.RoleAssignments {
		if assignment.Edges.Role == nil || assignment.Edges.User == nil {
			continue
		}
		role := assignment.Edges.Role.Name
		holders[role] = append(holders[role], assignment.Edges.User)
	}
	if len(holders) == 0 {
		return "No roles assigned"
	}
	roles := make([]string, 0, len(holders))
	for role := range holders {
		roles = append(roles, role)
	}
	slices.Sort(roles)
	lines := make([]string, len(roles))
	for i, role := range roles {
		users := holders[role]
		slices.SortFunc(users, func(a, b *ent.User) int {
			return cmp.Or(cmp.Compare(a.Name, b.Name), bytes.Compare(a.ID[:], b.ID[:]))
		})
		mentions := make([]string, len(users))
		for j, user := range users {
			mentions[j] = mention(user)
		}
		lines[i] = fmt.Sprintf("%s: %s", escaped(role, maxNameRunes), strings.Join(mentions, ", "))
	}
	return slackintegration.TruncateRunes(strings.Join(lines, "\n"), maxRolesRunes)
}

// latestUpdateText is the newest milestone of any kind; equal timestamps are ordered by ID.
func (m incidentMessages) latestUpdateText() string {
	milestones := ent.IncidentMilestones(m.inc.Edges.Milestones)
	latest := milestones.GetLatest()
	if latest == nil {
		return "No updates yet"
	}
	parts := []string{milestoneLabel(milestones, latest)}
	if description := strings.TrimSpace(latest.Description); description != "" {
		parts = append(parts, escaped(description, maxDescriptionRunes))
	}
	parts = append(parts, slackintegration.SlackDate(latest.Timestamp))
	return strings.Join(parts, " · ")
}

func (m incidentMessages) openButton() *slack.ButtonBlockElement {
	open := slack.NewButtonBlockElement(actionCallbackIdIncidentOpen, m.inc.ID.String(),
		slackintegration.PlainTextBlock("Open in Rezible"))
	open.URL = m.incidentUrl
	return open
}

func (m incidentMessages) detailsMessageOptions() []slack.MsgOption {
	header := slack.NewHeaderBlock(slackintegration.PlainTextBlock(slackintegration.TruncateRunes(m.inc.Reference()+" · "+m.inc.Title, maxHeaderRunes)))
	fields := []*slack.TextBlockObject{
		slackintegration.MarkdownBlock("*Status*\n" + m.statusText()),
		slackintegration.MarkdownBlock("*Severity*\n" + m.severityText()),
		slackintegration.MarkdownBlock("*Type*\n" + m.typeText()),
		slackintegration.MarkdownBlock(fmt.Sprintf("*Declared*\n%s, %s", m.declaredByText(), slackintegration.SlackDate(m.inc.OpenedAt))),
	}
	details := slack.NewSectionBlock(nil, fields, nil)
	roles := slack.NewSectionBlock(slackintegration.MarkdownBlock("*Roles*\n"+m.rolesText()), nil, nil)
	latest := slack.NewSectionBlock(slackintegration.MarkdownBlock("*Latest update*\n"+m.latestUpdateText()), nil, nil)

	incidentID := m.inc.ID.String()
	detailsButton := slack.NewButtonBlockElement(actionCallbackIdIncidentDetailsModalButton, incidentID,
		slackintegration.PlainTextBlock("Update details"))
	statusButton := slack.NewButtonBlockElement(actionCallbackIdIncidentMilestoneModalButton, incidentID,
		slackintegration.PlainTextBlock("Record status"))
	actions := slack.NewActionBlock("incident_details_actions", detailsButton, statusButton, m.openButton())

	blocks := []slack.Block{header, details, roles, latest}
	blocks = append(blocks, m.briefBlocks()...)
	blocks = append(blocks, actions)
	return []slack.MsgOption{
		slack.MsgOptionText("Incident details: "+m.title(), false),
		slack.MsgOptionParse(false),
		slack.MsgOptionBlocks(blocks...),
	}
}

// briefBlocks show the incident's live resolution brief: its situations and what they found, the changes linked
// to it or deployed during it, the learnings and recovery of its situations, its actions, and what to check next.
// Each is one section, left out when empty.
func (m incidentMessages) briefBlocks() []slack.Block {
	if m.brief == nil {
		return nil
	}
	sections := []struct {
		title string
		lines []string
	}{
		{"Situations", m.briefSituationLines()},
		{"Changes", m.briefChangeLines()},
		{"Recovery", m.briefRecoveryLines()},
		{"Learnings", m.briefLearningLines()},
		{"Actions", m.briefActionLines()},
		{"Next checks", m.briefNextCheckLines()},
	}
	var blocks []slack.Block
	for _, section := range sections {
		if len(section.lines) == 0 {
			continue
		}
		lines := section.lines
		if len(lines) > maxBriefLines {
			lines = append(slices.Clone(lines[:maxBriefLines]), fmt.Sprintf("and %d more in Rezible", len(section.lines)-maxBriefLines))
		}
		text := slackintegration.TruncateRunes("*"+section.title+"*\n"+strings.Join(lines, "\n"), maxBriefSectionRunes)
		blocks = append(blocks, slack.NewSectionBlock(slackintegration.MarkdownBlock(text), nil, nil))
	}
	return blocks
}

// briefSituationLines name each situation, its stage, and the newest conclusion of its investigation.
func (m incidentMessages) briefSituationLines() []string {
	var lines []string
	for _, linked := range m.brief.Situations {
		situation := linked.Summary.Situation
		stage := "open"
		if situation.ClosedAt != nil {
			stage = "closed"
		}
		line := fmt.Sprintf("%s · %s · %s", situation.Reference(), escaped(situation.Title, maxTitleRunes), stage)
		if situation.DeclaredIncidentID != nil && *situation.DeclaredIncidentID == m.inc.ID {
			line += " · created for this incident"
		}
		if report := linked.Summary.Report; report != nil {
			firstLine, _, _ := strings.Cut(strings.TrimSpace(report.Text), "\n")
			line += "\n> " + escaped(firstLine, maxDescriptionRunes/2)
		}
		lines = append(lines, line)
	}
	return lines
}

// briefChangeLines list the changes linked to the incident by role, then the merged proposals its situations'
// deployments shipped, with the files they changed.
func (m incidentMessages) briefChangeLines() []string {
	var lines []string
	for _, change := range m.brief.Changes {
		role := incidentChangeRoleLabels[change.Role]
		if change.Role == ic.RoleFix && change.ChangeProposalID != nil {
			role = "Planned fix"
		}
		lines = append(lines, role+": "+escaped(incidentChangeLabel(change), maxTitleRunes))
	}
	for _, linked := range m.brief.Situations {
		for _, revision := range linked.Summary.Proposals {
			proposal := revision.Edges.ChangeProposal
			if proposal == nil {
				continue
			}
			line := fmt.Sprintf("Deployed %s %s", pullRequestRef(proposal), escaped(proposal.Title, maxTitleRunes))
			files := revision.ChangedFilesSummary.Files
			if len(files) > 0 {
				paths := make([]string, 0, 3)
				for _, file := range files[:min(len(files), 3)] {
					paths = append(paths, file.Path)
				}
				line += fmt.Sprintf(" · %d files: %s", revision.ChangedFilesSummary.TotalFiles, escaped(strings.Join(paths, ", "), maxTitleRunes))
			}
			lines = append(lines, line)
		}
	}
	return lines
}

// pullRequestRef is the proposal's number, linked to its pull request when the forge gave an HTTPS URL.
func pullRequestRef(proposal *ent.ChangeProposal) string {
	ref := fmt.Sprintf("#%d", proposal.Number)
	if proposal.ExternalURL == nil || !strings.HasPrefix(*proposal.ExternalURL, "https://") {
		return ref
	}
	return fmt.Sprintf("<%s|%s>", slackintegration.EscapeText(*proposal.ExternalURL), ref)
}

var incidentChangeRoleLabels = map[ic.Role]string{
	ic.RoleCandidate:    "Candidate",
	ic.RoleContributing: "Contributing",
	ic.RoleFix:          "Applied fix",
}

// incidentChangeLabel names a linked change: a proposal by number and title, a runtime change by its subjects
// and version.
func incidentChangeLabel(change *ent.IncidentChange) string {
	if proposal := change.Edges.ChangeProposal; proposal != nil {
		return fmt.Sprintf("#%d %s", proposal.Number, proposal.Title)
	}
	point := change.Edges.ChangePoint
	if point == nil {
		return "a change"
	}
	var names []string
	for _, involvement := range point.Edges.Involvement {
		alias := involvement.Edges.SubjectAlias
		if alias != nil && alias.Edges.Entity != nil && !slices.Contains(names, alias.Edges.Entity.State.DisplayName) {
			names = append(names, alias.Edges.Entity.State.DisplayName)
		}
	}
	label := point.Kind
	if len(names) > 0 {
		label += " of " + strings.Join(names, ", ")
	}
	if details := point.Edges.DeploymentDetails; details != nil && details.VersionLabel != nil {
		label += " " + *details.VersionLabel
	}
	return label
}

// briefRecoveryLines give each situation's watches as they stand, then its measured or stated
// recovery with the measurement's summary.
func (m incidentMessages) briefRecoveryLines() []string {
	var lines []string
	for _, linked := range m.brief.Situations {
		reference := linked.Summary.Situation.Reference()
		for _, watch := range linked.Watches {
			if watch.Verification != nil {
				continue
			}
			status := strings.ReplaceAll(string(watch.Watch.Status), "_", " ")
			lines = append(lines, fmt.Sprintf("%s: watch %s", reference, status))
		}
		for _, verification := range linked.Outcomes.Verifications {
			source := "stated"
			if verification.WatchID != nil {
				source = "measured"
			}
			line := fmt.Sprintf("%s: %s %s", reference, source, strings.ReplaceAll(string(verification.RecoveryVerdict), "_", " "))
			if summary := strings.TrimSpace(verification.Summary); summary != "" {
				line += " · " + escaped(summary, maxDescriptionRunes/2)
			}
			lines = append(lines, line)
		}
	}
	return lines
}

// briefLearningLines are the learnings the situations are evidence for, then precedents on their services.
func (m incidentMessages) briefLearningLines() []string {
	lines := make([]string, len(m.brief.Learnings))
	for index, learning := range m.brief.Learnings {
		lines[index] = escaped(learning.Body, maxDescriptionRunes/2)
	}
	return lines
}

// briefActionLines are the newest actions first.
func (m incidentMessages) briefActionLines() []string {
	var lines []string
	for _, action := range slices.Backward(m.brief.Actions) {
		line := escaped(action.Title, maxTitleRunes)
		if action.RemedialIntent != nil && *action.RemedialIntent != sae.RemedialIntentNone {
			line += " (fix)"
		}
		if action.OccurredAt != nil {
			line = slackintegration.SlackDate(*action.OccurredAt) + " · " + line
		}
		lines = append(lines, line)
	}
	return lines
}

func (m incidentMessages) briefNextCheckLines() []string {
	lines := make([]string, len(m.brief.NextChecks))
	for i, check := range m.brief.NextChecks {
		lines[i] = "• " + escaped(check, maxDescriptionRunes/2)
	}
	return lines
}

func (m incidentMessages) announcementMessageOptions() []slack.MsgOption {
	headline := ":rotating_light: *Incident declared:* " + m.title()
	contextParts := []string{}
	if sev := m.inc.Edges.Severity; sev != nil {
		contextParts = append(contextParts, escaped(sev.Name, maxNameRunes))
	}
	contextParts = append(contextParts, m.statusText(), "declared by "+m.declaredByText())
	if m.inc.ChatChannelID != "" {
		contextParts = append(contextParts, fmt.Sprintf("<#%s>", m.inc.ChatChannelID))
	}
	blocks := []slack.Block{
		slack.NewSectionBlock(slackintegration.MarkdownBlock(headline), nil, nil),
		slack.NewContextBlock("", slackintegration.MarkdownBlock(strings.Join(contextParts, " · "))),
		slack.NewActionBlock("incident_announcement_actions", m.openButton()),
	}
	return []slack.MsgOption{
		slack.MsgOptionText("Incident declared: "+m.title(), false),
		slack.MsgOptionParse(false),
		slack.MsgOptionBlocks(blocks...),
	}
}

func (m incidentMessages) milestoneMessageOptions(ms *ent.IncidentMilestone) []slack.MsgOption {
	label := milestoneLabel(m.inc.Edges.Milestones, ms)
	headline := fmt.Sprintf("Rezible recorded *%s*", label)
	if ms.Edges.User != nil {
		headline = fmt.Sprintf("%s marked the incident *%s*", mention(ms.Edges.User), label)
	}
	blocks := []slack.Block{slack.NewSectionBlock(slackintegration.MarkdownBlock(headline), nil, nil)}
	if notes := strings.TrimSpace(ms.Description); notes != "" {
		blocks = append(blocks, slack.NewContextBlock("", slackintegration.MarkdownBlock(escaped(notes, maxDescriptionRunes))))
	}
	blocks = append(blocks, slack.NewContextBlock("", slackintegration.MarkdownBlock(slackintegration.SlackDate(ms.Timestamp))))
	return []slack.MsgOption{
		slack.MsgOptionText(fmt.Sprintf("%s: %s", m.title(), label), false),
		slack.MsgOptionParse(false),
		slack.MsgOptionBlocks(blocks...),
	}
}

// milestoneLabel names what the milestone recorded. An impact while mitigated records that the mitigation
// failed.
func milestoneLabel(milestones ent.IncidentMilestones, ms *ent.IncidentMilestone) string {
	switch ms.Kind {
	case im.KindImpact:
		previous := milestonesBefore(milestones, ms).GetLatest(im.KindImpact, im.KindMitigation)
		if previous != nil && previous.Kind == im.KindMitigation {
			return "Mitigation failed"
		}
		return "Still impacted"
	case im.KindMitigation:
		return "Mitigated"
	case im.KindResolution:
		return "Resolved"
	case im.KindDetection:
		return "Detected"
	case im.KindInvestigation:
		return "Investigating"
	}
	return string(ms.Kind)
}

// milestonesBefore are the milestones earlier than ms; equal timestamps are ordered by ID.
func milestonesBefore(milestones ent.IncidentMilestones, ms *ent.IncidentMilestone) ent.IncidentMilestones {
	before := make(ent.IncidentMilestones, 0, len(milestones))
	for _, other := range milestones {
		earlier := other.Timestamp.Before(ms.Timestamp) ||
			(other.Timestamp.Equal(ms.Timestamp) && bytes.Compare(other.ID[:], ms.ID[:]) < 0)
		if earlier {
			before = append(before, other)
		}
	}
	return before
}

// mention links a member with a Slack account, and names anyone else.
func mention(user *ent.User) string {
	if user.ChatID != "" {
		return fmt.Sprintf("<@%s>", user.ChatID)
	}
	return escaped(user.Name, maxNameRunes)
}
