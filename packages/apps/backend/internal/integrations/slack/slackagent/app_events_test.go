package slackagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/stretchr/testify/mock"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	slackintegration "github.com/rezible/rezible/internal/integrations/slack"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/test/mocks"
)

func (s *AppSuite) TestUserHomeView() {
	ctx := execution.NewTenantContext(s.T().Context(), 7)

	s.Run("a known Slack user", func() {
		known := &ent.User{ID: uuid.New(), TenantID: 7}
		users := mocks.NewMockUserService(s.T())
		users.EXPECT().
			Get(mock.Anything, mock.Anything).
			Return(known, nil)
		app := &App{users: users}

		view, viewErr := app.userHomeView(ctx, "U1")

		s.Require().NoError(viewErr)
		s.Equal(known.ID.String(), view.ExternalID)
	})

	s.Run("a Slack user the member sync has not seen", func() {
		users := mocks.NewMockUserService(s.T())
		users.EXPECT().
			Get(mock.Anything, mock.Anything).
			Return(nil, &ent.NotFoundError{})
		app := &App{users: users}

		view, viewErr := app.userHomeView(ctx, "U2")

		s.Require().NoError(viewErr)
		s.Equal(slack.VTHomeTab, view.Type)
		s.Equal(slackintegration.UnknownUserBlocks(), view.Blocks.BlockSet)
	})
}

func (s *AppSuite) TestMentionFromUnknownUserIsToldWhy() {
	slackAPI := s.fakeSlackAPI(map[string]string{
		"chat.postEphemeral": `{"ok": true, "message_ts": "1700000000.000002"}`,
	})

	users := mocks.NewMockUserService(s.T())
	users.EXPECT().
		Get(mock.Anything, mock.Anything).
		Return(nil, &ent.NotFoundError{})
	app := &App{users: users}
	installation := &ent.Integration{
		Name:               integrationName,
		InstallationConfig: []byte(`{"AccessToken": "xoxb-test", "BotUserID": "B1", "Team": {"Id": "T1"}}`),
	}
	cw, clientErr := slackintegration.NewClientWrapper(installation, slack.OptionAPIURL(slackAPI.url))
	s.Require().NoError(clientErr)
	mention := &slackevents.AppMentionEvent{
		User:      "U2",
		Channel:   "C1",
		TimeStamp: "1700000000.000001",
		Text:      "<@B1> what is happening?",
	}

	mentionErr := app.onMentionEvent(execution.NewTenantContext(s.T().Context(), 7), cw, mention)

	s.Require().NoError(mentionErr)
	ephemeral := slackAPI.form("chat.postEphemeral")
	s.Require().NotNil(ephemeral, "the mentioning user is replied to")
	s.Equal("U2", ephemeral.Get("user"))
	s.Equal("C1", ephemeral.Get("channel"))
	s.Equal("1700000000.000001", ephemeral.Get("thread_ts"))
	s.Equal(slackintegration.UnknownUserText, ephemeral.Get("text"))
}

// fakeSlackAPI is a Slack Web API that answers each listed method with its JSON body and records the form
// each call posted. A call to any other method fails the test.
type fakeSlackAPI struct {
	url   string
	mu    sync.Mutex
	forms map[string]url.Values
}

func (s *AppSuite) fakeSlackAPI(responses map[string]string) *fakeSlackAPI {
	api := &fakeSlackAPI{forms: make(map[string]url.Values)}
	handler := func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/")
		body, known := responses[method]
		if !known {
			s.Failf("unexpected Slack call", "%s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		s.NoError(r.ParseForm())
		api.mu.Lock()
		api.forms[method] = r.PostForm
		api.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, writeErr := w.Write([]byte(body))
		s.NoError(writeErr)
	}
	server := httptest.NewServer(http.HandlerFunc(handler))
	s.T().Cleanup(server.Close)
	api.url = server.URL + "/"
	return api
}

// form is what the last call to the method posted, or nil when it was not called.
func (f *fakeSlackAPI) form(method string) url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.forms[method]
}

// stubThreadClassifier decides whether a thread message wants a reply.
type stubThreadClassifier struct {
	shouldReply bool
}

func (c stubThreadClassifier) Run(context.Context, rezai.ClassifyAgentThreadResponseInput) (rezai.ClassifyAgentThreadResponseOutput, error) {
	return rezai.ClassifyAgentThreadResponseOutput{ShouldReply: c.shouldReply}, nil
}

func (s *AppSuite) TestThreadReplyOverBudgetIsAnsweredWithTheBudget() {
	for name, shouldReply := range map[string]bool{"a reply that would start agent work": true, "a reply that would not": false} {
		s.Run(name, func() {
			slackAPI := s.fakeSlackAPI(map[string]string{
				"conversations.replies": `{"ok": true, "messages": [{"user": "U1", "text": "what changed?", "ts": "1700000000.000002"}], "has_more": false}`,
				"users.info":            `{"ok": true, "users": [{"id": "U1", "profile": {"real_name_normalized": "Sam"}}]}`,
				"chat.postMessage":      `{"ok": true, "channel": "C1", "ts": "1700000000.000003"}`,
			})

			binding := &ent.AgentSessionBinding{
				ID:                  uuid.New(),
				AgentSessionID:      uuid.New(),
				ProviderNamespace:   "T1",
				ProviderResourceRef: "thread:C1:1700000000.000001",
				Edges: ent.AgentSessionBindingEdges{Integration: &ent.Integration{
					Name:               integrationName,
					InstallationConfig: []byte(`{"AccessToken": "xoxb-test", "BotUserID": "B1", "Team": {"Id": "T1"}}`),
				}},
			}
			agents := mocks.NewMockAiAgentSessionService(s.T())
			agents.EXPECT().
				LookupAgentSessionBinding(mock.Anything, mock.Anything).
				Return(binding, nil)
			if shouldReply {
				agents.EXPECT().
					RequestAgentTurn(mock.Anything, binding.AgentSessionID, mock.Anything).
					Return(nil, errs.ErrAgentTokenBudgetUsed).
					Once()
			}
			var cfg rez.Config
			cfg.Integrations.Slack.ApiUrl = slackAPI.url
			app := &App{cfg: cfg, agents: agents, responseClassifier: stubThreadClassifier{shouldReply: shouldReply}}
			args := HandleBoundAgentThreadMessagedArgs{BindingId: binding.ID, MessageTs: "1700000000.000002"}

			jobErr := app.handleBoundAgentThreadMessagedJob(execution.NewTenantContext(s.T().Context(), 7), args)

			s.Require().NoError(jobErr)
			posted := slackAPI.form("chat.postMessage")
			if !shouldReply {
				s.Nil(posted, "no reply")
				return
			}
			s.Require().NotNil(posted, "the thread is answered")
			s.Equal("C1", posted.Get("channel"))
			s.Equal("1700000000.000001", posted.Get("thread_ts"))
			s.Equal(errs.PublicMessage(errs.ErrAgentTokenBudgetUsed), posted.Get("text"))
		})
	}
}

func (s *AppSuite) TestMentionRecordsAnExplicitActionCommand() {
	slackAPI := s.fakeSlackAPI(map[string]string{
		"chat.postEphemeral": `{"ok": true, "message_ts": "1700000000.000002"}`,
	})
	responder := &ent.User{ID: uuid.New(), TenantID: 7}
	users := mocks.NewMockUserService(s.T())
	users.EXPECT().
		Get(mock.Anything, mock.Anything).
		Return(responder, nil)
	situation := &ent.Situation{ID: uuid.New(), Number: 3}
	situations := mocks.NewMockSituationService(s.T())
	situations.EXPECT().
		GetSituation(mock.Anything, mock.Anything).
		Return(situation, nil)
	var recorded rez.RecordSituationActionParams
	situations.EXPECT().
		RecordSituationAction(mock.Anything, situation.ID, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ uuid.UUID, params rez.RecordSituationActionParams) (*ent.SystemAnalysisEntry, error) {
			userID, hasUser := execution.GetContext(ctx).UserID()
			s.True(hasUser, "the mentioning user records it")
			s.Equal(responder.ID, userID)
			recorded = params
			return &ent.SystemAnalysisEntry{}, nil
		})
	app := &App{users: users, situations: situations}
	installation := &ent.Integration{
		Name:               integrationName,
		InstallationConfig: []byte(`{"AccessToken": "xoxb-test", "BotUserID": "B1", "Team": {"Id": "T1"}}`),
	}
	cw, clientErr := slackintegration.NewClientWrapper(installation, slack.OptionAPIURL(slackAPI.url))
	s.Require().NoError(clientErr)
	mention := &slackevents.AppMentionEvent{
		User:            "U2",
		Channel:         "C1",
		TimeStamp:       "1700000000.000001",
		ThreadTimeStamp: "1699999000.000001",
		Text:            "<@B1> record fix SIT-3: Restarted the payment workers\nQueue drained after.",
	}

	s.Require().NoError(app.onMentionEvent(execution.NewTenantContext(s.T().Context(), 7), cw, mention))

	s.Equal("Restarted the payment workers", recorded.Title)
	s.True(recorded.Remedial)
	s.Require().NotNil(recorded.Reference)
	s.Equal("slack:message:C1:1700000000.000001", *recorded.Reference, "the same reference as the message shortcut")
	s.Equal(slackintegration.ConvertSlackTs("1700000000.000001"), recorded.OccurredAt)
	ephemeral := slackAPI.form("chat.postEphemeral")
	s.Require().NotNil(ephemeral)
	s.Equal("U2", ephemeral.Get("user"))
	s.Equal("1699999000.000001", ephemeral.Get("thread_ts"))
}

func (s *AppSuite) TestMalformedActionCommandIsAnsweredNotChattedTo() {
	app := &App{}
	command, isCommand := app.readRecordActionCommand("record action without a situation")
	s.True(isCommand)
	s.Nil(command)

	_, chat := app.readRecordActionCommand("record actions are what we need here?")
	s.False(chat, "other mentions stay chat")
}
