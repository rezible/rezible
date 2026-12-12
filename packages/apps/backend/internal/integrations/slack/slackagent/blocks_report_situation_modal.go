package slackagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/slack-go/slack"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/predicate"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/knowledgegraph"
)

// reportSituationCallbackID is the "Report situation" message action, which opens a situation from a person's
// report that something is wrong, quoting the message it was used on. It reads only that message.
const (
	reportSituationCallbackID          = "report_situation"
	viewCallbackIdReportSituationModal = "report_situation_modal"

	reportSituationTitleBlock        = "title_input"
	reportSituationTitleText         = "title_text"
	reportSituationEnvironmentBlock  = "environment_input"
	reportSituationEnvironmentSelect = "environment_select"
	reportSituationServiceBlock      = "service_input"
	reportSituationServiceSelect     = "service_select"

	// reportSituationMaxServices is how many services the modal offers, Slack's limit for a static select.
	reportSituationMaxServices = 100
	// reportSituationTitleLength is the longest title.
	reportSituationTitleLength = 200
	// reportSituationTextLength is the longest quoted message, which keeps the modal's metadata within Slack's limit.
	reportSituationTextLength = 1500
)

// reportSituationMetadata is the message the report quotes, carried through the modal.
type reportSituationMetadata struct {
	ChannelID string `json:"c"`
	MessageTs string `json:"ts"`
	Text      string `json:"t"`
}

// reference identifies the message, so reporting it again returns the situation it opened.
func (m reportSituationMetadata) reference() string {
	return "slack:message:" + m.ChannelID + ":" + m.MessageTs
}

func (a *App) openReportSituationModal(ctx context.Context, cw *slackintegration.ClientWrapper, ic *slack.InteractionCallback) error {
	meta := reportSituationMetadata{
		ChannelID: ic.Channel.ID,
		MessageTs: ic.Message.Timestamp,
		Text:      slackintegration.TruncateRunes(strings.TrimSpace(ic.Message.Text), reportSituationTextLength),
	}
	// The environment service depends on integrations, so the app reads the active environments itself.
	queryEnvironments := a.db.Client(ctx).Environment.Query().
		Where(environment.ArchivedAtIsNil()).
		Order(environment.ByDisplayName())
	environments, environmentsErr := queryEnvironments.All(ctx)
	if environmentsErr != nil {
		return fmt.Errorf("list environments: %w", environmentsErr)
	}
	listParams := rez.ListKnowledgeEntitiesParams{
		ListParams: ent.ListParams{PageSize: reportSituationMaxServices},
		Categories: []kne.Category{kne.CategoryContainer},
		Predicates: []predicate.KnowledgeEntity{kne.Kind(knowledgegraph.EntityKindService)},
	}
	services, servicesErr := a.knowledge.ListEntities(ctx, listParams)
	if servicesErr != nil {
		return fmt.Errorf("list services: %w", servicesErr)
	}
	view, viewErr := a.makeReportSituationModalView(meta, environments, services.Data)
	if viewErr != nil {
		return viewErr
	}
	return cw.OpenOrUpdateModal(ctx, ic, view)
}

func (a *App) makeReportSituationModalView(meta reportSituationMetadata, environments []*ent.Environment, services []*ent.KnowledgeEntity) (*slack.ModalViewRequest, error) {
	jsonMetadata, jsonErr := json.Marshal(meta)
	if jsonErr != nil {
		return nil, fmt.Errorf("marshal report situation metadata: %w", jsonErr)
	}
	view := &slack.ModalViewRequest{
		Type:            "modal",
		CallbackID:      viewCallbackIdReportSituationModal,
		Title:           slackintegration.PlainTextBlock("Report situation"),
		Close:           slackintegration.PlainTextBlock("Cancel"),
		PrivateMetadata: string(jsonMetadata),
	}
	if len(environments) == 0 {
		view.Blocks = slack.Blocks{BlockSet: []slack.Block{
			slack.NewSectionBlock(slackintegration.PlainTextBlock("There is no environment to report a situation in."), nil, nil),
		}}
		return view, nil
	}
	view.Submit = slackintegration.PlainTextBlock("Report")

	firstLine, _, _ := strings.Cut(meta.Text, "\n")
	titleInput := slack.NewPlainTextInputBlockElement(nil, reportSituationTitleText).
		WithInitialValue(slackintegration.TruncateRunes(strings.TrimSpace(firstLine), reportSituationTitleLength)).
		WithMaxLength(reportSituationTitleLength)

	environmentOptions := make([]*slack.OptionBlockObject, len(environments))
	var productionOptions []*slack.OptionBlockObject
	for i, env := range environments {
		label := slackintegration.TruncateRunes(env.DisplayName, 75)
		environmentOptions[i] = slack.NewOptionBlockObject(env.ID.String(), slackintegration.PlainTextBlock(label), nil)
		if env.IsProduction {
			productionOptions = append(productionOptions, environmentOptions[i])
		}
	}
	environmentSelect := slack.NewOptionsSelectBlockElement(slack.OptTypeStatic, nil, reportSituationEnvironmentSelect, environmentOptions...)
	// The only production environment is where a report is unless the reporter picks another.
	if len(productionOptions) == 1 {
		environmentSelect.InitialOption = productionOptions[0]
	}

	blocks := []slack.Block{
		slack.NewInputBlock(reportSituationTitleBlock, slackintegration.PlainTextBlock("What is happening"), nil, titleInput),
		slack.NewInputBlock(reportSituationEnvironmentBlock, slackintegration.PlainTextBlock("Environment"), nil, environmentSelect),
	}
	// Slack refuses an option without a label, so a service with no name is not offered.
	var serviceOptions []*slack.OptionBlockObject
	for _, service := range services {
		name := strings.TrimSpace(service.State.DisplayName)
		if name == "" {
			continue
		}
		serviceOptions = append(serviceOptions, slack.NewOptionBlockObject(service.ID.String(), slackintegration.PlainTextBlock(slackintegration.TruncateRunes(name, 75)), nil))
	}
	if len(serviceOptions) > 0 {
		serviceSelect := slack.NewOptionsSelectBlockElement(slack.OptTypeStatic, nil, reportSituationServiceSelect, serviceOptions...)
		serviceBlock := slack.NewInputBlock(reportSituationServiceBlock, slackintegration.PlainTextBlock("Service"), nil, serviceSelect)
		serviceBlock.Optional = true
		blocks = append(blocks, serviceBlock)
	}
	view.Blocks = slack.Blocks{BlockSet: blocks}
	return view, nil
}

// readReportSituationSubmission reads what a submitted modal reports.
func (a *App) readReportSituationSubmission(view slack.View) (*rez.ReportSituationParams, error) {
	var meta reportSituationMetadata
	if jsonErr := json.Unmarshal([]byte(view.PrivateMetadata), &meta); jsonErr != nil {
		return nil, fmt.Errorf("unmarshal report situation metadata: %w", jsonErr)
	}
	if view.State == nil {
		return nil, fmt.Errorf("%w: the submission has no values", errs.ErrInvalidInput)
	}
	values := view.State.Values
	reference := meta.reference()
	params := &rez.ReportSituationParams{
		Title:       values[reportSituationTitleBlock][reportSituationTitleText].Value,
		Description: meta.Text,
		Reference:   &reference,
	}
	if environmentID, parseErr := uuid.Parse(values[reportSituationEnvironmentBlock][reportSituationEnvironmentSelect].SelectedOption.Value); parseErr == nil {
		params.EnvironmentID = &environmentID
	}
	if serviceID, parseErr := uuid.Parse(values[reportSituationServiceBlock][reportSituationServiceSelect].SelectedOption.Value); parseErr == nil {
		params.ServiceEntityID = &serviceID
	}
	return params, nil
}

// handleReportSituationSubmission reports the situation as the submitting user. A report Rezible refuses is
// explained on the modal, which stays open.
func (a *App) handleReportSituationSubmission(ctx context.Context, ic *slack.InteractionCallback) (slackintegration.ViewErrors, error) {
	params, readErr := a.readReportSituationSubmission(ic.View)
	if readErr != nil {
		return nil, readErr
	}
	if _, reportErr := a.situations.ReportSituation(ctx, *params); reportErr != nil {
		if errs.CodeOf(reportErr) != errs.CodeInternal {
			return slackintegration.ViewErrors{reportSituationTitleBlock: errs.PublicMessage(reportErr)}, nil
		}
		return nil, fmt.Errorf("report situation: %w", reportErr)
	}
	return nil, nil
}
