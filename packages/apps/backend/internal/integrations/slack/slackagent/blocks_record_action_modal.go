package slackagent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	sit "github.com/rezible/rezible/ent/situation"
	sitnot "github.com/rezible/rezible/ent/situationnotice"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/pkg/errs"
)

// recordActionCallbackID is the "Record action" message action, which records the message as an action a
// responder took during a situation. It reads only the message it was used on.
const (
	recordActionCallbackID          = "record_situation_action"
	viewCallbackIdRecordActionModal = "record_situation_action_modal"

	recordActionSituationBlock  = "situation_input"
	recordActionSituationSelect = "situation_select"
	recordActionKindBlock       = "kind_input"
	recordActionKindSelect      = "kind_select"
	recordActionTitleBlock      = "title_input"
	recordActionTitleText       = "title_text"
	recordActionRemedialBlock   = "remedial_input"
	recordActionRemedialBoxes   = "remedial_checkboxes"
	recordActionRemedialValue   = "remedial"

	// recordActionMaxSituations is how many open situations the modal offers.
	recordActionMaxSituations = 50
	// recordActionTitleLength is the longest prefilled title.
	recordActionTitleLength = 150
)

// recordActionMetadata is the message the action records, carried through the modal.
type recordActionMetadata struct {
	ChannelID string `json:"c"`
	MessageTs string `json:"ts"`
	Text      string `json:"t"`
}

// reference identifies the message, so recording it again records it once.
func (m recordActionMetadata) reference() string {
	return "slack:message:" + m.ChannelID + ":" + m.MessageTs
}

var recordActionKindLabels = []struct {
	kind  sae.ActionKind
	label string
}{
	{sae.ActionKindManual, "Manual intervention"},
	{sae.ActionKindRollback, "Rollback"},
	{sae.ActionKindDeploy, "Deploy"},
	{sae.ActionKindConfig, "Configuration change"},
	{sae.ActionKindOther, "Other"},
}

// recordActionSituations are the open situations to choose from, with the one whose notice thread the message is
// in, when it is, first.
func (a *App) recordActionSituations(ctx context.Context, ic *slack.InteractionCallback) ([]*ent.Situation, *uuid.UUID, error) {
	threadTs := ic.Message.ThreadTimestamp
	if threadTs == "" {
		threadTs = ic.Message.Timestamp
	}
	queryNotice := a.db.Client(ctx).SituationNotice.Query().
		Where(sitnot.ChannelID(ic.Channel.ID), sitnot.MessageRef(threadTs))
	notice, noticeErr := queryNotice.First(ctx)
	if noticeErr != nil {
		if !ent.IsNotFound(noticeErr) {
			return nil, nil, fmt.Errorf("query situation notice of the thread: %w", noticeErr)
		}
	}
	params := rez.ListSituationsParams{
		ListParams: ent.ListParams{PageSize: recordActionMaxSituations},
		Stages:     []rez.SituationStage{rez.SituationStageCandidate, rez.SituationStageRaised},
	}
	listed, listErr := a.situations.ListSituations(ctx, params)
	if listErr != nil {
		return nil, nil, fmt.Errorf("list open situations: %w", listErr)
	}
	situations := make([]*ent.Situation, 0, len(listed.Data))
	var selected *uuid.UUID
	for _, item := range listed.Data {
		if notice != nil && item.Situation.ID == notice.SituationID {
			selected = &item.Situation.ID
			situations = append([]*ent.Situation{item.Situation}, situations...)
			continue
		}
		situations = append(situations, item.Situation)
	}
	return situations, selected, nil
}

func (a *App) openRecordActionModal(ctx context.Context, cw *slackintegration.ClientWrapper, ic *slack.InteractionCallback) error {
	meta := recordActionMetadata{ChannelID: ic.Channel.ID, MessageTs: ic.Message.Timestamp, Text: ic.Message.Text}
	situations, selected, situationsErr := a.recordActionSituations(ctx, ic)
	if situationsErr != nil {
		return situationsErr
	}
	view, viewErr := a.makeRecordActionModalView(meta, situations, selected)
	if viewErr != nil {
		return viewErr
	}
	return cw.OpenOrUpdateModal(ctx, ic, view)
}

func (a *App) makeRecordActionModalView(meta recordActionMetadata, situations []*ent.Situation, selected *uuid.UUID) (*slack.ModalViewRequest, error) {
	jsonMetadata, jsonErr := json.Marshal(meta)
	if jsonErr != nil {
		return nil, fmt.Errorf("marshal record action metadata: %w", jsonErr)
	}
	view := &slack.ModalViewRequest{
		Type:            "modal",
		CallbackID:      viewCallbackIdRecordActionModal,
		Title:           slackintegration.PlainTextBlock("Record action"),
		Close:           slackintegration.PlainTextBlock("Cancel"),
		PrivateMetadata: string(jsonMetadata),
	}
	if len(situations) == 0 {
		view.Blocks = slack.Blocks{BlockSet: []slack.Block{
			slack.NewSectionBlock(slackintegration.PlainTextBlock("There is no open situation to record this action on."), nil, nil),
		}}
		return view, nil
	}
	view.Submit = slackintegration.PlainTextBlock("Record")

	situationOptions := make([]*slack.OptionBlockObject, len(situations))
	var initialSituation *slack.OptionBlockObject
	for i, situation := range situations {
		label := truncateRunes(fmt.Sprintf("#%d %s", situation.Number, situation.Title), 75)
		situationOptions[i] = slack.NewOptionBlockObject(situation.ID.String(), slackintegration.PlainTextBlock(label), nil)
		if selected != nil && situation.ID == *selected {
			initialSituation = situationOptions[i]
		}
	}
	situationSelect := slack.NewOptionsSelectBlockElement(slack.OptTypeStatic, nil, recordActionSituationSelect, situationOptions...)
	if initialSituation != nil {
		situationSelect.InitialOption = initialSituation
	}

	kindOptions := make([]*slack.OptionBlockObject, len(recordActionKindLabels))
	for i, kind := range recordActionKindLabels {
		kindOptions[i] = slack.NewOptionBlockObject(string(kind.kind), slackintegration.PlainTextBlock(kind.label), nil)
	}
	kindSelect := slack.NewOptionsSelectBlockElement(slack.OptTypeStatic, nil, recordActionKindSelect, kindOptions...)
	kindSelect.InitialOption = kindOptions[0]

	titleInput := slack.NewPlainTextInputBlockElement(nil, recordActionTitleText).
		WithInitialValue(truncateRunes(strings.TrimSpace(meta.Text), recordActionTitleLength)).
		WithMaxLength(recordActionTitleLength)

	remedialOption := slack.NewOptionBlockObject(recordActionRemedialValue, slackintegration.PlainTextBlock("This was a fix for the situation"), nil)
	remedialBoxes := slack.NewCheckboxGroupsBlockElement(recordActionRemedialBoxes, remedialOption)
	remedialBlock := slack.NewInputBlock(recordActionRemedialBlock, slackintegration.PlainTextBlock("Remedy"), nil, remedialBoxes)
	remedialBlock.Optional = true

	view.Blocks = slack.Blocks{BlockSet: []slack.Block{
		slack.NewInputBlock(recordActionSituationBlock, slackintegration.PlainTextBlock("Situation"), nil, situationSelect),
		slack.NewInputBlock(recordActionTitleBlock, slackintegration.PlainTextBlock("What was done"), nil, titleInput),
		slack.NewInputBlock(recordActionKindBlock, slackintegration.PlainTextBlock("Kind"), nil, kindSelect),
		remedialBlock,
	}}
	return view, nil
}

// recordActionSubmission is what a submitted modal records.
type recordActionSubmission struct {
	situationID uuid.UUID
	params      rez.RecordSituationActionParams
}

func (a *App) readRecordActionSubmission(view slack.View) (*recordActionSubmission, error) {
	var meta recordActionMetadata
	if jsonErr := json.Unmarshal([]byte(view.PrivateMetadata), &meta); jsonErr != nil {
		return nil, fmt.Errorf("unmarshal record action metadata: %w", jsonErr)
	}
	if view.State == nil {
		return nil, fmt.Errorf("%w: the submission has no values", errs.ErrInvalidInput)
	}
	values := view.State.Values
	situationID, parseErr := uuid.Parse(values[recordActionSituationBlock][recordActionSituationSelect].SelectedOption.Value)
	if parseErr != nil {
		return nil, fmt.Errorf("%w: no situation selected", errs.ErrInvalidInput)
	}
	occurredAt := slackintegration.ConvertSlackTs(meta.MessageTs)
	if occurredAt.IsZero() {
		return nil, fmt.Errorf("%w: invalid message timestamp %q", errs.ErrInvalidInput, meta.MessageTs)
	}
	reference := meta.reference()
	params := rez.RecordSituationActionParams{
		Reference:  &reference,
		Kind:       sae.ActionKind(values[recordActionKindBlock][recordActionKindSelect].SelectedOption.Value),
		Title:      values[recordActionTitleBlock][recordActionTitleText].Value,
		Body:       meta.Text,
		OccurredAt: occurredAt,
	}
	for _, option := range values[recordActionRemedialBlock][recordActionRemedialBoxes].SelectedOptions {
		if option.Value == recordActionRemedialValue {
			params.Remedial = true
		}
	}
	return &recordActionSubmission{situationID: situationID, params: params}, nil
}

func (a *App) handleRecordActionSubmission(ctx context.Context, ic *slack.InteractionCallback) (slackintegration.ViewErrors, error) {
	submission, readErr := a.readRecordActionSubmission(ic.View)
	if readErr != nil {
		return nil, readErr
	}
	if _, recordErr := a.situations.RecordSituationAction(ctx, submission.situationID, submission.params); recordErr != nil {
		if errs.CodeOf(recordErr) != errs.CodeInternal {
			return slackintegration.ViewErrors{recordActionTitleBlock: errs.PublicMessage(recordErr)}, nil
		}
		return nil, fmt.Errorf("record situation action: %w", recordErr)
	}
	return nil, nil
}

// truncateRunes cuts text to at most limit runes.
func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit-1]) + "…"
}

// recordActionCommandPrefixRe and recordActionCommandRe are the explicit command a mention records an action with: "record action SIT-12: what
// was done", or "record fix SIT-12: ..." for a fix. Any other mention is chat.
var (
	recordActionCommandPrefixRe = regexp.MustCompile(`(?i)^record\s+(action|fix)\b`)
	recordActionCommandRe       = regexp.MustCompile(`(?is)^record\s+(action|fix)\s+([^\s:]+)\s*:\s*(\S.*)$`)
)

const recordActionCommandUsage = "To record an action, mention Rezible with `record action SIT-12: what was done`, or `record fix SIT-12: ...` for a fix."

// recordActionCommand is an action a mention records on a situation.
type recordActionCommand struct {
	number   int
	remedial bool
	text     string
}

// readRecordActionCommand reads the mention's text, without the mention, as a record action command. It
// reports whether the text starts as one, so a malformed command is answered instead of chatted to.
func (a *App) readRecordActionCommand(text string) (*recordActionCommand, bool) {
	if !recordActionCommandPrefixRe.MatchString(text) {
		return nil, false
	}
	match := recordActionCommandRe.FindStringSubmatch(text)
	if match == nil {
		return nil, true
	}
	number, isReference := ent.ParseSituationReference(match[2])
	if !isReference {
		return nil, true
	}
	return &recordActionCommand{
		number:   number,
		remedial: strings.EqualFold(match[1], "fix"),
		text:     strings.TrimSpace(match[3]),
	}, true
}

// recordMentionedAction records the command's action as the mentioning user, from the message it was sent in,
// and tells only them how it went.
func (a *App) recordMentionedAction(userCtx context.Context, cw *slackintegration.ClientWrapper, data *slackevents.AppMentionEvent, command *recordActionCommand) error {
	if command == nil {
		return a.replyEphemeral(userCtx, cw, data, recordActionCommandUsage)
	}
	situation, situationErr := a.situations.GetSituation(userCtx, sit.Number(command.number))
	if situationErr != nil {
		if ent.IsNotFound(situationErr) {
			return a.replyEphemeral(userCtx, cw, data, fmt.Sprintf("There is no situation SIT-%d.", command.number))
		}
		return fmt.Errorf("get situation of record action command: %w", situationErr)
	}
	occurredAt := slackintegration.ConvertSlackTs(data.TimeStamp)
	if occurredAt.IsZero() {
		return fmt.Errorf("invalid mention timestamp %q", data.TimeStamp)
	}
	firstLine, _, _ := strings.Cut(command.text, "\n")
	meta := recordActionMetadata{ChannelID: data.Channel, MessageTs: data.TimeStamp}
	reference := meta.reference()
	params := rez.RecordSituationActionParams{
		Reference:  &reference,
		Kind:       sae.ActionKindManual,
		Title:      truncateRunes(strings.TrimSpace(firstLine), recordActionTitleLength),
		Body:       command.text,
		OccurredAt: occurredAt,
		Remedial:   command.remedial,
	}
	if _, recordErr := a.situations.RecordSituationAction(userCtx, situation.ID, params); recordErr != nil {
		if errs.CodeOf(recordErr) != errs.CodeInternal {
			return a.replyEphemeral(userCtx, cw, data, errs.PublicMessage(recordErr))
		}
		return fmt.Errorf("record mentioned situation action: %w", recordErr)
	}
	return a.replyEphemeral(userCtx, cw, data, fmt.Sprintf("Recorded the action on %s.", situation.Reference()))
}
