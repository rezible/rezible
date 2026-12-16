package slackagent

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/slack-go/slack"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

var noticeTestOpenedAt = time.Date(2026, 10, 16, 9, 30, 0, 0, time.UTC)

const noticeTestSituationURL = "https://rezible.test/situations/SIT-12"

// deployedIn is a deployment's change point in the environment.
func (s *AppSuite) deployedIn(environment *ent.Environment) rez.ChangePoint {
	return rez.ChangePoint{ChangePoint: &ent.ChangePoint{Edges: ent.ChangePointEdges{Environment: environment}}}
}

func (s *AppSuite) noticeService(name string) *ent.KnowledgeEntity {
	return &ent.KnowledgeEntity{
		ID:    uuid.New(),
		State: schematypes.KnowledgeGraphSubjectState{DisplayName: name},
	}
}

// noticeContent is a raised situation's notice content, with a report and no deployment.
func (s *AppSuite) noticeContent() *noticeContent {
	situation := &ent.Situation{
		ID:       uuid.New(),
		Number:   12,
		Title:    "Checkout errors",
		OpenedAt: noticeTestOpenedAt,
		RaisedAt: new(noticeTestOpenedAt.Add(10 * time.Minute)),
	}
	situation.Edges.Environment = &ent.Environment{DisplayName: "Production"}
	report := &ent.InvestigationReport{
		Summary:   "Errors began when the payments dependency started timing out.",
		CreatedAt: noticeTestOpenedAt.Add(20 * time.Minute),
	}
	return &noticeContent{
		Situation:    situation,
		Services:     []*ent.KnowledgeEntity{s.noticeService("Checkout"), s.noticeService("Payments")},
		Report:       report,
		SituationURL: noticeTestSituationURL,
		Now:          noticeTestOpenedAt.Add(30 * time.Minute),
	}
}

// renderedText is every text the notice's message shows, including its notification text.
func (s *AppSuite) renderedText(content *noticeContent) string {
	texts := []string{content.fallbackText()}
	for _, object := range s.textObjects(content) {
		texts = append(texts, object.text)
	}
	return strings.Join(texts, "\n")
}

// markdownText is the notice's text that Slack reads as markup: its mrkdwn text and notification text.
func (s *AppSuite) markdownText(content *noticeContent) string {
	texts := []string{content.fallbackText()}
	for _, object := range s.textObjects(content) {
		if object.kind == slack.MarkdownType {
			texts = append(texts, object.text)
		}
	}
	return strings.Join(texts, "\n")
}

type noticeTextObject struct {
	kind     string
	text     string
	verbatim bool
}

// textObjects are the texts in the notice's blocks, with their text type; a button's URL has none.
func (s *AppSuite) textObjects(content *noticeContent) []noticeTextObject {
	encoded, encodeErr := json.Marshal(content.blocks())
	s.Require().NoError(encodeErr)
	var decoded any
	s.Require().NoError(json.Unmarshal(encoded, &decoded))

	var objects []noticeTextObject
	var collect func(value any)
	collect = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			kind, _ := typed["type"].(string)
			verbatim, _ := typed["verbatim"].(bool)
			for key, field := range typed {
				if text, isText := field.(string); isText && (key == "text" || key == "url") {
					objects = append(objects, noticeTextObject{kind: kind, text: text, verbatim: verbatim})
					continue
				}
				collect(field)
			}
		case []any:
			for _, item := range typed {
				collect(item)
			}
		}
	}
	collect(decoded)
	return objects
}

// headerText is the text of the notice's header block.
func (s *AppSuite) headerText(content *noticeContent) *slack.TextBlockObject {
	header, isHeader := content.blocks()[0].(*slack.HeaderBlock)
	s.Require().True(isHeader, "the notice starts with a header")
	return header.Text
}

func (s *AppSuite) TestNoticeWording() {
	stages := []struct {
		name  string
		setup func(content *noticeContent)
		stage string
	}{
		{
			name:  "raised",
			setup: func(*noticeContent) {},
			stage: "Raised",
		},
		{
			name: "muted",
			setup: func(content *noticeContent) {
				content.Situation.MutedAt = new(noticeTestOpenedAt.Add(15 * time.Minute))
				content.Situation.MuteReason = new(sit.MuteReasonExpected)
			},
			stage: "Muted (expected)",
		},
		{
			name: "held",
			setup: func(content *noticeContent) {
				content.Situation.HoldUntil = new(noticeTestOpenedAt.Add(2 * time.Hour))
			},
			stage: "Held until <!date^",
		},
		{
			name: "closed by a person",
			setup: func(content *noticeContent) {
				content.Situation.ClosedAt = new(noticeTestOpenedAt.Add(time.Hour))
				content.Situation.CloseReason = new(sit.CloseReasonClosed)
			},
			stage: "Closed by a person",
		},
		{
			name: "closed by a person while muted",
			setup: func(content *noticeContent) {
				content.Situation.MutedAt = new(noticeTestOpenedAt.Add(15 * time.Minute))
				content.Situation.MuteReason = new(sit.MuteReasonExpected)
				content.Situation.ClosedAt = new(noticeTestOpenedAt.Add(time.Hour))
				content.Situation.CloseReason = new(sit.CloseReasonClosed)
			},
			stage: "Closed by a person",
		},
		{
			name: "stabilized",
			setup: func(content *noticeContent) {
				content.Situation.ClosedAt = new(noticeTestOpenedAt.Add(time.Hour))
				content.Situation.CloseReason = new(sit.CloseReasonStabilized)
			},
			stage: "Closed: signals stopped",
		},
		{
			name: "dismissed",
			setup: func(content *noticeContent) {
				content.Situation.ClosedAt = new(noticeTestOpenedAt.Add(time.Hour))
				content.Situation.CloseReason = new(sit.CloseReasonDismissed)
			},
			stage: "Closed: dismissed after it was muted",
		},
		{
			name: "merged",
			setup: func(content *noticeContent) {
				content.Situation.ClosedAt = new(noticeTestOpenedAt.Add(time.Hour))
				content.Situation.CloseReason = new(sit.CloseReasonMerged)
				content.Situation.Edges.MergedInto = &ent.Situation{ID: uuid.New(), Number: 20}
				content.MergedIntoURL = "https://rezible.test/situations/SIT-20"
			},
			stage: "Merged into <https://rezible.test/situations/SIT-20|SIT-20>",
		},
	}
	for _, stage := range stages {
		s.Run(stage.name, func() {
			content := s.noticeContent()
			stage.setup(content)

			text := s.renderedText(content)

			s.True(strings.HasPrefix(text, "SIT-12"), "the notification text leads with the reference")
			s.Contains(text, stage.stage)
			s.Contains(text, "Checkout")
			s.Contains(text, "Payments")
			s.Contains(text, slackintegration.SlackDate(noticeTestOpenedAt))
			s.Contains(text, noticeTestSituationURL)
			s.Contains(text, slackintegration.SlackDate(content.Report.CreatedAt), "the interpretation is dated")
			s.Contains(text, content.Report.Summary)
			for _, claim := range []string{"healthy", "resolved", "fixed", "safe"} {
				s.NotContains(strings.ToLower(text), claim)
			}
		})
	}
}

func (s *AppSuite) TestNoticeInterpretationWithoutAReport() {
	finishedAt := noticeTestOpenedAt.Add(25 * time.Minute)
	clock := slackintegration.SlackClock(finishedAt)
	failed := situations.InvestigationProgress{
		Started:    true,
		LatestTurn: &situations.TurnOutcome{Status: agentturn.StatusFailed, FinishedAt: &finishedAt},
	}
	// interpretation is the text after its label.
	interpretation := func(progress situations.InvestigationProgress, closed bool) string {
		content := s.noticeContent()
		content.Report = nil
		content.Investigation = progress
		content.Investigation.Closed = closed
		text := content.interpretationText()
		s.Require().True(strings.HasPrefix(text, "*Rezible's interpretation:* "), text)
		return strings.TrimPrefix(text, "*Rezible's interpretation:* ")
	}
	const startOffer = "A person can start one from the situation page."
	const retryOffer = "Retry from the situation page."

	s.Run("a failed open investigation offers a retry", func() {
		text := interpretation(failed, false)
		s.Contains(text, "failed")
		s.Contains(text, clock)
		s.Contains(text, retryOffer)
	})

	s.Run("a closed situation leads with the close and offers nothing", func() {
		text := interpretation(failed, true)
		s.True(strings.HasPrefix(text, "Closed"), text)
		s.Contains(text, "failed")
		s.Contains(text, clock)
		s.NotContains(text, retryOffer)
		s.NotContains(interpretation(situations.InvestigationProgress{}, true), startOffer)
	})

	s.Run("an investigation in progress is not led by the close", func() {
		running := situations.InvestigationProgress{
			Started:    true,
			Active:     true,
			LatestTurn: &situations.TurnOutcome{Status: agentturn.StatusRunning},
		}
		text := interpretation(running, true)
		s.Contains(text, "In progress")
		s.NotContains(text, "Closed")
	})

	s.Run("an unknown finish time is left out", func() {
		stopped := situations.InvestigationProgress{
			Started:    true,
			LatestTurn: &situations.TurnOutcome{Status: agentturn.StatusAborted},
		}
		text := interpretation(stopped, false)
		s.Contains(text, "stopped")
		s.NotContains(text, "<!date", "no time is shown")
		s.NotContains(text, retryOffer)
	})

	s.Run("an investigation that did not start can be started unless the situation is muted", func() {
		s.True(strings.HasSuffix(interpretation(situations.InvestigationProgress{}, false), startOffer))

		limitReached := situations.InvestigationProgress{NotStartedReason: new(sit.InvestigationNotStartedReasonAutomaticLimit)}
		s.True(strings.HasSuffix(interpretation(limitReached, false), startOffer))

		limitReached.Muted = true
		s.NotContains(interpretation(limitReached, false), startOffer)
	})
}

func (s *AppSuite) TestNoticeInterpretationWithAReport() {
	failedAt := noticeTestOpenedAt.Add(40 * time.Minute)
	const retryOffer = "Retry from the situation page."

	s.Run("a failed latest turn adds the failure and the retry", func() {
		content := s.noticeContent()
		content.Investigation = situations.InvestigationProgress{
			Started:    true,
			LatestTurn: &situations.TurnOutcome{Status: agentturn.StatusFailed, FinishedAt: &failedAt},
		}
		text := content.interpretationText()
		s.Contains(text, slackintegration.SlackDate(content.Report.CreatedAt), "the report is dated")
		s.Contains(text, content.Report.Summary)
		s.Contains(text, "failed")
		s.Contains(text, slackintegration.SlackClock(failedAt))
		s.Contains(text, retryOffer)
		s.Less(strings.Index(text, content.Report.Summary), strings.Index(text, "failed"), "the report leads")

		content.Investigation.Closed = true
		closed := content.interpretationText()
		s.Contains(closed, slackintegration.SlackClock(failedAt))
		s.NotContains(closed, retryOffer, "a closed situation offers nothing")
	})
}

func (s *AppSuite) TestNoticeDigestFollowsWhatIsShown() {
	content := s.noticeContent()
	digest := content.digest()
	s.NotEmpty(digest)

	content.Now = content.Now.Add(time.Minute)
	content.Situation.UpdatedAt = content.Now
	s.Equal(digest, content.digest(), "a change that shows nothing new keeps the digest")

	content.Investigation = situations.InvestigationProgress{
		Started:    true,
		LatestTurn: &situations.TurnOutcome{Status: agentturn.StatusFailed, FinishedAt: &content.Now},
	}
	s.NotEqual(digest, content.digest())
}

func (s *AppSuite) TestNoticeWordingOfEnvironments() {
	s.Run("environment", func() {
		content := s.noticeContent()

		s.Contains(s.renderedText(content), "Production", "the situation's environment by its display name")
	})

	s.Run("segments", func() {
		content := s.noticeContent()
		content.Segments = []rez.EnvironmentScopeSegment{{ID: uuid.New(), Path: []string{"EU"}}, {ID: uuid.New(), Path: []string{"US", "Cell 3"}}}

		text := s.renderedText(content)
		s.Contains(text, "EU")
		s.Contains(text, "US / Cell 3")
	})

	s.Run("markup and length", func() {
		content := s.noticeContent()
		content.Situation.Edges.Environment = &ent.Environment{DisplayName: "_prod_ " + strings.Repeat("x", 200)}

		var environment *noticeTextObject
		for _, object := range s.textObjects(content) {
			if strings.HasPrefix(object.text, "Environment\n") {
				environment = &object
			}
		}
		s.Require().NotNil(environment)
		s.Equal(slack.PlainTextType, environment.kind, "plain text shows _prod_ as sent")
		s.True(strings.HasPrefix(environment.text, "Environment\n_prod_ x"))
		s.True(strings.HasSuffix(environment.text, "…"), "a long environment is cut visibly")
		s.LessOrEqual(len([]rune(environment.text)), len("Environment\n")+maxNoticeEnvironmentRunes)
	})

}

func (s *AppSuite) TestNoticeWordingOfDeployments() {
	deployedAt := noticeTestOpenedAt.Add(-40 * time.Minute)
	deployment := func(status string) *rez.ServiceDeployment {
		return &rez.ServiceDeployment{
			Service:    s.noticeService("Checkout"),
			Deployment: s.deployedIn(&ent.Environment{DisplayName: "Production"}),
			DeployedAt: deployedAt,
			Segment:    &rez.EnvironmentScopeSegment{ID: uuid.New(), Path: []string{"EU"}},
			Relation:   rez.EnvironmentScopeSame,
			Status:     status,
			Version:    "v2.4.1",
			Sha:        "4f9c2a1b7d3e",
		}
	}

	s.Run("succeeded", func() {
		content := s.noticeContent()
		content.Deployment = deployment(projections.DeploymentStatusSucceeded)

		text := s.renderedText(content)

		s.Contains(text, "v2.4.1")
		s.Contains(text, slackintegration.SlackDate(deployedAt))
		s.NotContains(text, "failed")
		s.NotContains(text, "<http", "the deployment is not a link")
	})

	s.Run("failed", func() {
		content := s.noticeContent()
		content.Deployment = deployment(projections.DeploymentStatusFailed)

		s.Contains(s.renderedText(content), "failed")
	})

	s.Run("without a version", func() {
		content := s.noticeContent()
		content.Deployment = deployment(projections.DeploymentStatusSucceeded)
		content.Deployment.Version = ""

		s.Contains(s.renderedText(content), "4f9c2a1", "the short SHA stands in for the version")
	})

	s.Run("that states no segment where one was observed", func() {
		content := s.noticeContent()
		content.Deployment = deployment(projections.DeploymentStatusSucceeded)
		content.Deployment.Segment = nil
		content.Deployment.Relation = rez.EnvironmentScopeMayOverlap

		s.Contains(s.renderedText(content), "segment not stated", "never worded as a match")
	})

	s.Run("none", func() {
		content := s.noticeContent()

		s.NotContains(s.renderedText(content), "Last deployment")
	})
}

func (s *AppSuite) TestNoticeEscapesForeignText() {
	const foreign = "<!channel> <@U123> <https://evil|click> @here #general https://evil.example"
	content := s.noticeContent()
	content.Situation.Title = "Checkout " + foreign
	content.Services = []*ent.KnowledgeEntity{s.noticeService("Checkout " + foreign)}
	content.Deployment = &rez.ServiceDeployment{
		Service:    s.noticeService("Checkout"),
		Deployment: s.deployedIn(&ent.Environment{DisplayName: "Production " + foreign}),
		DeployedAt: noticeTestOpenedAt.Add(-time.Hour),
		Relation:   rez.EnvironmentScopeSame,
		Version:    "v1 " + foreign,
	}
	content.Report.Summary = "Errors " + foreign

	markdown := s.markdownText(content)

	for _, markup := range []string{"<!channel>", "<@U123>", "<https://evil|click>"} {
		s.NotContains(markdown, markup)
	}
	escaped := "&lt;!channel&gt; &lt;@U123&gt; &lt;https://evil|click&gt; @here #general https://evil.example"
	s.Equal(5, strings.Count(markdown, escaped),
		"the notification text, service, environment, version and summary are escaped")

	// Slack would otherwise link a bare channel name or URL and parse a bare mention by itself.
	for _, object := range s.textObjects(content) {
		if object.kind == slack.MarkdownType {
			s.True(object.verbatim, "mrkdwn is shown verbatim: %q", object.text)
		}
	}
	_, sent, applyErr := slack.UnsafeApplyMsgOptions("xoxb-test", "C0AAA1", "https://slack.test/api/", content.messageOptions()...)
	s.Require().NoError(applyErr)
	s.Equal("none", sent.Get("parse"), "the notification text is not parsed")
	s.Contains(sent.Get("text"), escaped)

	header := s.headerText(content)
	s.Equal(slack.PlainTextType, header.Type, "plain text cannot form mentions or links")
	s.Equal("SIT-12 · Checkout "+foreign, header.Text)
}

func (s *AppSuite) TestNoticeHeaderFitsSlackLimit() {
	content := s.noticeContent()
	content.Situation.Title = strings.Repeat("Checkout errors & timeouts ", 10)

	header := s.headerText(content)

	s.Len([]rune(header.Text), 150)
	s.True(strings.HasPrefix(header.Text, "SIT-12 · "), "cutting the title keeps the reference")
	s.True(strings.HasSuffix(header.Text, "…"))
}

func (s *AppSuite) TestValidateUserSettings() {
	intg := &Integration{}

	s.NoError(intg.ValidateUserSettings([]byte(`{}`)))
	s.NoError(intg.ValidateUserSettings([]byte(`{"situation_notice_channel_id": ""}`)))
	s.NoError(intg.ValidateUserSettings([]byte(`{"situation_notice_channel_id": "C0123ABC"}`)))
	s.NoError(intg.ValidateUserSettings([]byte(`{"situation_notice_channel_id": "G0123ABC"}`)))

	for _, invalid := range []string{`"#incidents"`, `"c0123abc"`, `"U0123ABC"`, `"C"`, `42`} {
		settings := []byte(`{"situation_notice_channel_id": ` + invalid + `}`)
		s.Error(intg.ValidateUserSettings(settings), "%s is not a channel ID", invalid)
	}
}

func (s *AppSuite) TestInstalledIntegrationListsChatChannels() {
	slackAPI := s.fakeSlackAPI(map[string]string{
		"conversations.list": `{"ok": true, "channels": [{"id": "C456", "name": "incidents"}]}`,
	})

	cfg := s.Config()
	cfg.Integrations.Slack.ApiUrl = slackAPI.url
	app := MakeApp(cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	intg, intgErr := app.MakeIntegration(&slackintegration.AppServiceDependencies{})
	s.Require().NoError(intgErr)
	installation := &ent.Integration{
		Provider:                slackintegration.ProviderName,
		Name:                    integrationName,
		ProviderInstallationRef: slackintegration.InstallationIds{TeamId: "T1"}.InstallationTargetResourceRef(),
		InstallationConfig:      []byte(`{"AccessToken": "xoxb-test", "BotUserID": "B1", "Team": {"Id": "T1"}}`),
	}
	installed, installedErr := intg.GetInstalledIntegration(installation)
	s.Require().NoError(installedErr)

	querier, supportedErr := integrations.As[integrations.ChatChannelQuerier](installed)
	s.Require().NoError(supportedErr)
	page, listErr := querier.ListChatChannels(s.T().Context(), integrations.ListChatChannelsParams{})

	s.Require().NoError(listErr)
	s.Equal([]integrations.ChatChannel{{ID: "C456", Name: "incidents"}}, page.Channels)
}

func (s *AppSuite) TestNoticeStatesWatchRecovery() {
	alertOnly := s.noticeContent()
	s.NotContains(s.renderedText(alertOnly), "*Watch:*", "a situation without findings shows none")

	content := s.noticeContent()
	content.Report = nil
	content.WatchFindings = []integrations.SituationNoticeWatchFinding{
		{Service: s.noticeService("Checkout"), Status: schematypes.WatchStatusRecoveryUnverified},
	}
	text := s.renderedText(content)
	s.Contains(text, "Checkout")
	s.Contains(text, "unverified")
	s.Contains(text, "*Rezible's interpretation:*", "it is shown without an investigation output")
	s.NotEqual(alertOnly.digest(), content.digest())

	content.WatchFindings[0].Status = schematypes.WatchStatusRecovered
	s.Contains(s.renderedText(content), "Recovered")

	// Past the first few, findings are counted, and an unverified one stays visible in the count.
	content.WatchFindings = nil
	for range 4 {
		watched := integrations.SituationNoticeWatchFinding{Service: s.noticeService(strings.Repeat("Checkout", 40)), Status: schematypes.WatchStatusRecovered}
		content.WatchFindings = append(content.WatchFindings, watched)
	}
	content.WatchFindings = append(content.WatchFindings, integrations.SituationNoticeWatchFinding{Status: schematypes.WatchStatusRecoveryUnverified})
	bounded := s.renderedText(content)
	s.Equal(3, strings.Count(bounded, "Error rate rose after a deployment"))
	s.Contains(bounded, "2 more", "the findings past the first three are counted")
	s.Contains(bounded, "1 with recovery unverified")
	s.NotContains(bounded, strings.Repeat("Checkout", 40), "long service names are cut")
}
