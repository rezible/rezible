package slackagent

import (
	"context"

	"github.com/google/uuid"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/mock"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/test/mocks"
)

// submittedReport is the report modal as Slack submits it, built from the view the message action opened.
func (s *AppSuite) submittedReport(app *App, text string, environments []*ent.Environment, services []*ent.KnowledgeEntity, title string, service *uuid.UUID) (*slack.ModalViewRequest, slack.View) {
	meta := reportSituationMetadata{ChannelID: "C1", MessageTs: "1700000000.000001", Text: text}
	opened, viewErr := app.makeReportSituationModalView(meta, environments, services)
	s.Require().NoError(viewErr)
	values := map[string]map[string]slack.BlockAction{
		reportSituationTitleBlock: {reportSituationTitleText: {Value: title}},
	}
	if environment := s.inputBlock(opened, reportSituationEnvironmentBlock); environment != nil {
		if selected := environment.Element.(*slack.SelectBlockElement).InitialOption; selected != nil {
			values[reportSituationEnvironmentBlock] = map[string]slack.BlockAction{
				reportSituationEnvironmentSelect: {SelectedOption: *selected},
			}
		}
	}
	if service != nil {
		values[reportSituationServiceBlock] = map[string]slack.BlockAction{
			reportSituationServiceSelect: {SelectedOption: slack.OptionBlockObject{Value: service.String()}},
		}
	}
	return opened, slack.View{PrivateMetadata: opened.PrivateMetadata, State: &slack.ViewState{Values: values}}
}

// inputBlock is the view's input block with the ID; nil when the view has none.
func (s *AppSuite) inputBlock(view *slack.ModalViewRequest, blockID string) *slack.InputBlock {
	for _, block := range view.Blocks.BlockSet {
		if input, isInput := block.(*slack.InputBlock); isInput && input.BlockID == blockID {
			return input
		}
	}
	return nil
}

func (s *AppSuite) TestReportSituationShortcutReportsTheMessage() {
	production := &ent.Environment{ID: uuid.New(), DisplayName: "Production", IsProduction: true}
	staging := &ent.Environment{ID: uuid.New(), DisplayName: "Staging"}
	checkout := &ent.KnowledgeEntity{ID: uuid.New(), State: schematypes.KnowledgeGraphSubjectState{DisplayName: "Checkout"}}
	unnamed := &ent.KnowledgeEntity{ID: uuid.New()}
	situations := mocks.NewMockSituationService(s.T())
	var reports []rez.ReportSituationParams
	situations.EXPECT().
		ReportSituation(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.ReportSituationParams) (*ent.Situation, error) {
			reports = append(reports, params)
			return &ent.Situation{ID: uuid.New()}, nil
		}).
		Twice()
	app := &App{situations: situations}

	message := "Checkout hangs for EU customers\nsince noon"
	opened, submitted := s.submittedReport(app, message, []*ent.Environment{staging, production}, []*ent.KnowledgeEntity{unnamed, checkout}, "Checkout hangs", &checkout.ID)
	titleBlock := s.inputBlock(opened, reportSituationTitleBlock)
	s.Require().NotNil(titleBlock)
	s.Equal("Checkout hangs for EU customers", titleBlock.Element.(*slack.PlainTextInputBlockElement).InitialValue, "the message's first line is the suggested title")
	serviceBlock := s.inputBlock(opened, reportSituationServiceBlock)
	s.Require().NotNil(serviceBlock)
	serviceSelect := serviceBlock.Element.(*slack.SelectBlockElement)
	s.Require().Len(serviceSelect.Options, 1, "a service without a name is not offered, since Slack refuses an empty label")
	s.Equal("Checkout", serviceSelect.Options[0].Text.Text)

	viewErrors, submitErr := app.handleReportSituationSubmission(s.T().Context(), &slack.InteractionCallback{View: submitted})
	s.Require().NoError(submitErr)
	s.Empty(viewErrors)
	_, resubmitted := s.submittedReport(app, message, []*ent.Environment{staging, production}, nil, "Checkout is down", nil)
	_, resubmitErr := app.handleReportSituationSubmission(s.T().Context(), &slack.InteractionCallback{View: resubmitted})
	s.Require().NoError(resubmitErr)

	s.Require().Len(reports, 2)
	reported := reports[0]
	s.Require().NotNil(reported.EnvironmentID)
	s.Equal(production.ID, *reported.EnvironmentID, "the only production environment is chosen unless another is picked")
	s.Equal(&checkout.ID, reported.ServiceEntityID)
	s.Require().NotNil(reported.Reference)
	s.Require().NotNil(reports[1].Reference)
	s.Equal(*reported.Reference, *reports[1].Reference, "reporting the same message again gives the same reference")
}

func (s *AppSuite) TestReportSituationShortcutExplainsARefusedReport() {
	production := &ent.Environment{ID: uuid.New(), DisplayName: "Production", IsProduction: true}
	otherProduction := &ent.Environment{ID: uuid.New(), DisplayName: "Production EU", IsProduction: true}
	situations := mocks.NewMockSituationService(s.T())
	var reported rez.ReportSituationParams
	situations.EXPECT().
		ReportSituation(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.ReportSituationParams) (*ent.Situation, error) {
			reported = params
			return nil, errs.New(errs.CodeInvalidInput, "Choose the environment where it is happening.")
		})
	app := &App{situations: situations}

	_, submitted := s.submittedReport(app, "Something is wrong", []*ent.Environment{production, otherProduction}, nil, "Something is wrong", nil)
	viewErrors, submitErr := app.handleReportSituationSubmission(s.T().Context(), &slack.InteractionCallback{View: submitted})
	s.Require().NoError(submitErr)
	s.Nil(reported.EnvironmentID, "with several production environments none is chosen for the reporter")
	s.Equal("Choose the environment where it is happening.", viewErrors[reportSituationTitleBlock], "the modal stays open with the reason")
}
