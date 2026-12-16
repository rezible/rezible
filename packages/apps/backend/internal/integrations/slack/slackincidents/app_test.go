package slackincidents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type AppSuite struct {
	test.Suite
}

func TestAppSuite(t *testing.T) {
	suite.Run(t, &AppSuite{Suite: test.NewSuite()})
}

const (
	testInstallChannel = "C0INSTALL"
	testBotUser        = "UBOT"
)

var testInstallationConfig = fmt.Sprintf(`{"AccessToken": "xoxb-test", "BotUserID": %q, "WebhookChannelId": %q, "Team": {"Id": "T1"}}`,
	testBotUser, testInstallChannel)

// fakeSlack records the Web API calls the app makes. It cannot list pins, so a call to list them fails.
type fakeSlack struct {
	mu       sync.Mutex
	channels []string
	// existing are the workspace's channels, including those the app created.
	existing []fakeChannel
	// failPosts is how many of the next messages fail to post.
	failPosts int
	posts     []url.Values
	updates   []url.Values
	pinned    []string
	messages  int
	// views are the modals opened or pushed.
	views []string
}

func (f *fakeSlack) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if parseErr := r.ParseForm(); parseErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	response := map[string]any{"ok": true}
	switch strings.TrimPrefix(r.URL.Path, "/") {
	case "conversations.create":
		name := r.PostForm.Get("name")
		if slices.ContainsFunc(f.existing, func(c fakeChannel) bool { return c.name == name }) {
			response = map[string]any{"ok": false, "error": "name_taken"}
			break
		}
		f.channels = append(f.channels, name)
		f.existing = append(f.existing, fakeChannel{id: "C0RESP", name: name, creator: testBotUser})
		response["channel"] = map[string]any{"id": "C0RESP", "name": name}
	case "conversations.list":
		channels := make([]map[string]any, len(f.existing))
		for i, c := range f.existing {
			channels[i] = map[string]any{"id": c.id, "name": c.name, "creator": c.creator}
		}
		response["channels"] = channels
	case "chat.postMessage", "chat.postEphemeral":
		if f.failPosts > 0 {
			f.failPosts--
			response = map[string]any{"ok": false, "error": "internal_error"}
			break
		}
		f.posts = append(f.posts, r.PostForm)
		f.messages++
		response["channel"] = r.PostForm.Get("channel")
		response["ts"] = fmt.Sprintf("1700000000.%06d", f.messages)
		response["message_ts"] = response["ts"]
	case "chat.update":
		f.updates = append(f.updates, r.PostForm)
		response["channel"] = r.PostForm.Get("channel")
		response["ts"] = r.PostForm.Get("ts")
	case "pins.add":
		f.pinned = append(f.pinned, r.PostForm.Get("timestamp"))
	case "conversations.info":
		response["channel"] = map[string]any{"id": r.PostForm.Get("channel"), "topic": map[string]any{"value": ""}}
	case "conversations.setTopic":
		response["channel"] = map[string]any{"id": r.PostForm.Get("channel")}
	case "bookmarks.list":
		response["bookmarks"] = []any{}
	case "bookmarks.add":
		response["bookmark"] = map[string]any{"id": "B1"}
	case "conversations.members":
		response["members"] = []string{}
	case "conversations.invite":
		response["channel"] = map[string]any{"id": r.PostForm.Get("channel")}
	case "views.open", "views.push":
		f.views = append(f.views, r.PostForm.Get("view"))
		response["view"] = map[string]any{"id": "V1"}
	default:
		response = map[string]any{"ok": false, "error": "unknown_method " + r.URL.Path}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

type fakeChannel struct {
	id, name, creator string
}

func (f *fakeSlack) postsTo(channel string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	var posts []url.Values
	for _, post := range f.posts {
		if post.Get("channel") == channel {
			posts = append(posts, post)
		}
	}
	return posts
}

func (s *AppSuite) newApp(db rez.Database, jobs rez.JobService, orgs rez.OrganizationService, incidents rez.IncidentDetailsService, management rez.IncidentManagementService) (*App, *fakeSlack) {
	fake := &fakeSlack{}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	s.T().Cleanup(server.Close)
	cfg := s.Config()
	cfg.Integrations.Slack.ApiUrl = server.URL + "/"
	return MakeApp(cfg, frontend.NewLinks(cfg.App), db, jobs, orgs, incidents, management), fake
}

func (s *AppSuite) TestMessagesKeepTheReferenceOfALongTitle() {
	inc := &ent.Incident{ID: uuid.New(), Number: 12, Title: strings.Repeat("Checkout errors ", 100)}
	messages := incidentMessages{inc: inc, incidentUrl: "https://app.test"}
	for prefix, options := range map[string][]slack.MsgOption{
		"Incident declared: INC-12 · Checkout errors": messages.announcementMessageOptions(),
		"Incident details: INC-12 · Checkout errors":  messages.detailsMessageOptions(),
	} {
		_, values, applyErr := slack.UnsafeApplyMsgOptions("", "C1", "", options...)
		s.Require().NoError(applyErr, prefix)
		s.True(strings.HasPrefix(values.Get("text"), prefix), values.Get("text"))
		s.Less(len([]rune(values.Get("text"))), len([]rune(inc.Title)), "the title is cut")
	}
}

func (s *AppSuite) TestDetailsModalDeclaresWithoutSeverityOrType() {
	userID := uuid.New()
	ctx := execution.NewUserContext(s.T().Context(), &ent.UserAuthSession{TenantID: 7, UserID: userID})
	declared := &ent.Incident{ID: uuid.New(), Number: 12, Title: "Checkout errors"}

	management := mocks.NewMockIncidentManagementService(s.T())
	management.EXPECT().
		Declare(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.DeclareIncidentParams) (*ent.Incident, error) {
			s.Equal("Checkout errors", params.Title)
			s.Nil(params.SeverityID)
			s.Nil(params.TypeID)
			s.Equal(userID, params.DeclaredByID)
			return declared, nil
		})
	app, fake := s.newApp(nil, nil, nil, nil, management)
	installation := &ent.Integration{Name: integrationName, InstallationConfig: []byte(testInstallationConfig)}
	submission := &slack.InteractionCallback{
		Type: slack.InteractionTypeViewSubmission,
		User: slack.User{ID: "U1"},
		View: slack.View{
			CallbackID:      viewCallbackIdIncidentDetailsModal,
			PrivateMetadata: `{"cid": "C0CMD"}`,
			State: &slack.ViewState{Values: map[string]map[string]slack.BlockAction{
				incidentModalTitleIds.Block:   {incidentModalTitleIds.Input: {Value: "Checkout errors"}},
				incidentModalSummaryIds.Block: {incidentModalSummaryIds.Input: {Value: ""}},
			}},
		},
	}

	viewErrors, submitErr := app.handleViewSubmissionInteraction(ctx, installation, submission)

	s.Require().NoError(submitErr)
	s.Empty(viewErrors)
	confirmations := fake.postsTo("C0CMD")
	s.Require().Len(confirmations, 1, "the declarer is told where they ran the command")
	s.Equal("U1", confirmations[0].Get("user"))
}

func (s *AppSuite) TestIncidentEventCreatesChannelAndPinsDetails() {
	ctx, db := s.SetupTestDatabase()
	createInstallation := db.Client(ctx).Integration.Create().
		SetProvider("slack").
		SetName(integrationName).
		SetDisplayName("Rezible").
		SetProviderInstallationRef("team:T1").
		SetInstallationConfig(json.RawMessage(testInstallationConfig))
	s.Require().NoError(createInstallation.Exec(ctx))

	declarerID := uuid.New()
	openedAt := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	earlier := &ent.Situation{ID: uuid.New(), Number: 3, Title: "Checkout latency", OpenedAt: openedAt}
	later := &ent.Situation{ID: uuid.New(), Number: 4, Title: "Payment <errors>", OpenedAt: openedAt.Add(time.Hour)}
	inc := &ent.Incident{
		ID:           uuid.New(),
		Number:       12,
		Title:        "Checkout errors after deploy",
		DeclaredByID: &declarerID,
		Edges: ent.IncidentEdges{
			DeclaredBy: &ent.User{ID: declarerID, Name: "Ava", ChatID: "U0AVA"},
			Situations: []*ent.Situation{earlier, later},
		},
	}
	incidents := mocks.NewMockIncidentDetailsService(s.T())
	incidents.EXPECT().
		GetIncident(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, predicate.Incident) (*ent.Incident, error) {
			current := *inc
			return &current, nil
		})
	incidents.EXPECT().
		SetChatDetailsMessage(mock.Anything, inc.ID, mock.Anything).
		RunAndReturn(func(_ context.Context, _ uuid.UUID, messageID string) error {
			inc.ChatDetailsMessageID = messageID
			return nil
		})
	incidents.EXPECT().
		SetChatChannel(mock.Anything, inc.ID, "C0RESP").
		RunAndReturn(func(context.Context, uuid.UUID, string) error {
			inc.ChatChannelID = "C0RESP"
			return nil
		})
	orgs := mocks.NewMockOrganizationService(s.T())
	var inserted []river.JobArgs
	jobs := mocks.NewMockJobService(s.T())
	jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			inserted = append(inserted, args)
			return &rivertype.JobInsertResult{}, nil
		})
	app, fake := s.newApp(db, jobs, orgs, incidents, nil)

	s.Require().NoError(app.onIncidentUpdated(ctx, &rez.EventOnIncidentUpdated{Created: true, IncidentId: inc.ID}))
	s.Require().Len(inserted, 1)
	s.IsType(syncIncidentChannelJobArgs{}, inserted[0])

	s.Require().NoError(app.syncIncidentChannel(ctx, inc.ID))
	s.Require().Len(inserted, 2)
	s.Equal(createIncidentChannelJobArgs{IncidentId: inc.ID}, inserted[1], "an incident without a channel gets one")

	s.Require().NoError(app.createIncidentChannel(ctx, inc.ID))
	s.Equal([]string{"inc-12"}, fake.channels, "the default pattern names the channel by number")
	s.Len(fake.postsTo(testInstallChannel), 1, "the announcement goes to the channel chosen at install")
	s.Require().Len(fake.postsTo("C0RESP"), 1, "the channel job posts the details message")
	s.Equal([]string{inc.ChatDetailsMessageID}, fake.pinned, "the details message is pinned and stored")
	var details slack.Blocks
	s.Require().NoError(json.Unmarshal([]byte(fake.postsTo("C0RESP")[0].Get("blocks")), &details))
	var sections []string
	for _, block := range details.BlockSet {
		if section, isSection := block.(*slack.SectionBlock); isSection && section.Text != nil {
			sections = append(sections, section.Text.Text)
		}
	}
	links := frontend.NewLinks(s.Config().App)
	situations := fmt.Sprintf("*Situations*\n<%s|SIT-4> · Payment &lt;errors&gt;\n<%s|SIT-3> · Checkout latency",
		links.Situation(later), links.Situation(earlier))
	s.Contains(sections, situations, "the details message links the linked situations, newest first")

	for range 2 {
		s.Require().NoError(app.syncIncidentChannel(ctx, inc.ID), "a sync does not list pins")
	}
	s.Len(inserted, 2, "a sync with a stored details message needs no channel job")
	s.Len(fake.postsTo("C0RESP"), 1, "a sync posts nothing new")
	s.Require().Len(fake.updates, 2, "each sync edits the stored message")
	s.Equal(inc.ChatDetailsMessageID, fake.updates[1].Get("ts"))
}

// channelJob is an app whose incident has no response channel yet, with the incident as the mocked service
// stores it.
type channelJob struct {
	ctx  context.Context
	db   rez.Database
	app  *App
	fake *fakeSlack
	inc  *ent.Incident
	// failChannelSaves is how many of the next attempts to store the channel fail.
	failChannelSaves int
}

func (s *AppSuite) newChannelJob() *channelJob {
	ctx, db := s.SetupTestDatabase()
	createInstallation := db.Client(ctx).Integration.Create().
		SetProvider("slack").
		SetName(integrationName).
		SetDisplayName("Rezible").
		SetProviderInstallationRef("team:T1").
		SetInstallationConfig(json.RawMessage(testInstallationConfig))
	s.Require().NoError(createInstallation.Exec(ctx))

	declarerID := uuid.New()
	job := &channelJob{
		ctx: ctx,
		db:  db,
		inc: &ent.Incident{ID: uuid.New(), Number: 12, Title: "Checkout errors", DeclaredByID: &declarerID},
	}
	incidents := mocks.NewMockIncidentDetailsService(s.T())
	incidents.EXPECT().
		GetIncident(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, predicate.Incident) (*ent.Incident, error) {
			current := *job.inc
			return &current, nil
		})
	incidents.EXPECT().
		SetChatChannel(mock.Anything, job.inc.ID, mock.Anything).
		RunAndReturn(func(_ context.Context, _ uuid.UUID, channelID string) error {
			if job.failChannelSaves > 0 {
				job.failChannelSaves--
				return errors.New("database unavailable")
			}
			job.inc.ChatChannelID = channelID
			job.inc.ChatDetailsMessageID = ""
			return nil
		}).
		Maybe()
	incidents.EXPECT().
		SetChatDetailsMessage(mock.Anything, job.inc.ID, mock.Anything).
		RunAndReturn(func(_ context.Context, _ uuid.UUID, messageID string) error {
			job.inc.ChatDetailsMessageID = messageID
			return nil
		}).
		Maybe()
	job.app, job.fake = s.newApp(db, nil, mocks.NewMockOrganizationService(s.T()), incidents, nil)
	return job
}

func (s *AppSuite) TestTakenChannelNameGetsTheNextFreeName() {
	job := s.newChannelJob()
	createOther := job.db.Client(job.ctx).Incident.Create().
		SetSystemAnalysis(job.db.Client(job.ctx).SystemAnalysis.Create().SaveX(job.ctx)).
		SetNumber(3).
		SetTitle("Earlier incident").
		SetChatChannelID("C0CLAIMED")
	s.Require().NoError(createOther.Exec(job.ctx))
	job.fake.existing = []fakeChannel{
		{id: "C0PERSON", name: "inc-12", creator: "U0AVA"},
		{id: "C0CLAIMED", name: "inc-12-2", creator: testBotUser},
	}

	s.Require().NoError(job.app.createIncidentChannel(job.ctx, job.inc.ID))

	s.Equal([]string{"inc-12-3"}, job.fake.channels,
		"a channel someone else created, or another incident's channel, is skipped")
	s.Equal("C0RESP", job.inc.ChatChannelID)
}

func (s *AppSuite) TestNumberedChannelNameFitsSlacksLimit() {
	c := &incidentChannel{
		inc:      &ent.Incident{Number: 12, Title: strings.Repeat("checkout ", 20)},
		settings: &UserSettingsIncidents{ChannelNamePattern: "inc-{number}-{title}"},
	}
	name := c.channelName(12)
	s.Len([]rune(name), maxChannelNameRunes)
	s.True(strings.HasSuffix(name, "-12"), name)
}

func (s *AppSuite) TestChannelJobRetryUsesTheChannelItCreated() {
	for name, fail := range map[string]func(*channelJob){
		"storing the channel failed":         func(job *channelJob) { job.failChannelSaves = 1 },
		"posting the details message failed": func(job *channelJob) { job.fake.failPosts = 1 },
	} {
		s.Run(name, func() {
			job := s.newChannelJob()
			fail(job)

			s.Require().Error(job.app.createIncidentChannel(job.ctx, job.inc.ID))
			s.Require().NoError(job.app.createIncidentChannel(job.ctx, job.inc.ID))

			s.Equal([]string{"inc-12"}, job.fake.channels, "the retry creates no second channel")
			s.Equal("C0RESP", job.inc.ChatChannelID)
			s.Len(job.fake.postsTo("C0RESP"), 1, "the retry posts the details message")
		})
	}
}

func (s *AppSuite) TestNewChannelGetsFreshDetails() {
	job := s.newChannelJob()
	job.inc.ChatDetailsMessageID = "1600000000.000001"

	s.Require().NoError(job.app.createIncidentChannel(job.ctx, job.inc.ID))

	s.Equal("C0RESP", job.inc.ChatChannelID)
	s.Len(job.fake.postsTo("C0RESP"), 1, "the details message is posted in the new channel")
	s.NotEqual("1600000000.000001", job.inc.ChatDetailsMessageID, "the earlier channel's message is not kept")
	s.Len(job.fake.postsTo(testInstallChannel), 1, "the incident is announced")
}

// incidentCommands is an app answering /incident and the pinned message's buttons, as a known Slack user, with
// both Slack apps installed. Commands run in the incident's channel, C0INC, unless the incident is nil.
type incidentCommands struct {
	s            *AppSuite
	ctx          context.Context
	app          *App
	fake         *fakeSlack
	installation *ent.Integration
	inc          *ent.Incident
	incidents    *mocks.MockIncidentDetailsService
	management   *mocks.MockIncidentManagementService
}

func (s *AppSuite) newIncidentCommands(inc *ent.Incident, enabled bool) *incidentCommands {
	ctx, db := s.SetupTestDatabase()
	client := db.Client(ctx)
	for _, name := range []string{integrationName, agentIntegrationName} {
		createInstallation := client.Integration.Create().
			SetProvider("slack").
			SetName(name).
			SetDisplayName("Rezible").
			SetProviderInstallationRef("team:T1").
			SetInstallationConfig(json.RawMessage(testInstallationConfig))
		s.Require().NoError(createInstallation.Exec(ctx))
	}
	installation := client.Integration.Query().FirstX(ctx)
	tenantID, _ := execution.GetContext(ctx).TenantID()
	userCtx := execution.NewUserContext(ctx, &ent.UserAuthSession{TenantID: tenantID, UserID: uuid.New()})

	incidents := mocks.NewMockIncidentDetailsService(s.T())
	incidents.EXPECT().
		GetIncident(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, predicate.Incident) (*ent.Incident, error) {
			if inc == nil {
				return nil, &ent.NotFoundError{}
			}
			current := *inc
			return &current, nil
		}).
		Maybe()
	incidents.EXPECT().GetIncidentMetadata(mock.Anything).Return(&rez.IncidentMetadata{}, nil).Maybe()
	orgs := mocks.NewMockOrganizationService(s.T())
	orgs.EXPECT().IsIncidentManagementEnabled(mock.Anything).Return(enabled, nil).Maybe()
	management := mocks.NewMockIncidentManagementService(s.T())
	app, fake := s.newApp(db, nil, orgs, incidents, management)
	commands := &incidentCommands{
		s:            s,
		ctx:          userCtx,
		app:          app,
		fake:         fake,
		installation: installation,
		inc:          inc,
		incidents:    incidents,
		management:   management,
	}
	return commands
}

// command runs /incident with the text and returns its reply, or the public text of its error.
func (c *incidentCommands) command(text string) string {
	cmd := &slack.SlashCommand{Command: "/incident", Text: text, ChannelID: "C0INC", TriggerID: "T0TRIGGER"}
	blocks, commandErr := c.app.handleIncidentCommand(c.ctx, c.installation, cmd)
	if commandErr != nil {
		c.s.Require().NotEqual(errs.CodeInternal, errs.CodeOf(commandErr), commandErr)
		return errs.PublicMessage(commandErr)
	}
	if blocks == nil {
		return ""
	}
	encoded, encodeErr := json.Marshal(blocks)
	c.s.Require().NoError(encodeErr)
	return string(encoded)
}

// button clicks the pinned message's button and returns the public text of its error.
func (c *incidentCommands) button(actionID string) string {
	ic := &slack.InteractionCallback{TriggerID: "T0TRIGGER"}
	action := &slack.BlockAction{ActionID: actionID, Value: c.inc.ID.String()}
	makeView := c.app.makeButtonDetailsModalView
	if actionID == actionCallbackIdIncidentMilestoneModalButton {
		makeView = c.app.makeButtonMilestoneModalView
	}
	clickErr := c.app.openIncidentModalFromButton(c.ctx, c.installation, ic, action, makeView)
	if clickErr != nil {
		c.s.Require().NotEqual(errs.CodeInternal, errs.CodeOf(clickErr), clickErr)
		return errs.PublicMessage(clickErr)
	}
	return ""
}

// submit saves a modal opened before, with the metadata and inputs, and returns the public text of its error,
// which Slack shows on the modal.
func (c *incidentCommands) submit(callbackID string, metadata string, values map[string]map[string]slack.BlockAction) string {
	submission := &slack.InteractionCallback{
		Type: slack.InteractionTypeViewSubmission,
		User: slack.User{ID: "U1"},
		View: slack.View{CallbackID: callbackID, PrivateMetadata: metadata, State: &slack.ViewState{Values: values}},
	}
	_, submitErr := c.app.handleViewSubmissionInteraction(c.ctx, c.installation, submission)
	if submitErr != nil {
		c.s.Require().NotEqual(errs.CodeInternal, errs.CodeOf(submitErr), submitErr)
		return errs.PublicMessage(submitErr)
	}
	return ""
}

// submitDetails saves the details modal for the incident, or declares one when the ID is nil.
func (c *incidentCommands) submitDetails(incidentID uuid.UUID) string {
	metadata := `{"cid": "C0CMD"}`
	if incidentID != uuid.Nil {
		metadata = fmt.Sprintf(`{"iid": %q}`, incidentID)
	}
	return c.submit(viewCallbackIdIncidentDetailsModal, metadata, map[string]map[string]slack.BlockAction{
		incidentModalTitleIds.Block:   {incidentModalTitleIds.Input: {Value: "Checkout outage, all regions"}},
		incidentModalSummaryIds.Block: {incidentModalSummaryIds.Input: {Value: ""}},
	})
}

// submitStatus records the status modal's milestone for the incident.
func (c *incidentCommands) submitStatus(incidentID uuid.UUID, kind im.Kind) string {
	return c.submit(viewCallbackIdIncidentMilestoneModal, fmt.Sprintf(`{"iid": %q}`, incidentID), map[string]map[string]slack.BlockAction{
		incidentMilestoneModalKindIds.Block: {incidentMilestoneModalKindIds.Input: {SelectedOption: slack.OptionBlockObject{Value: kind.String()}}},
	})
}

func (s *AppSuite) TestAnExternalIncidentTakesNoResponseChangesFromSlack() {
	external := &ent.Incident{
		ID:                  uuid.New(),
		Number:              3,
		Title:               "Search outage",
		ResponseState:       incident.ResponseStateStarted,
		Provider:            new("provider-a"),
		ProviderNamespace:   new("incidents"),
		ProviderResourceRef: new("incident-1"),
		ChatChannelID:       "C0INC",
	}
	c := s.newIncidentCommands(external, true)
	rejected := errs.PublicMessage(errExternalIncident)

	for _, text := range []string{"", "update", "status"} {
		s.Equal(rejected, c.command(text), "/incident %q", text)
	}
	s.Equal(rejected, c.button(actionCallbackIdIncidentDetailsModalButton))
	s.Equal(rejected, c.button(actionCallbackIdIncidentMilestoneModalButton))
	s.Empty(c.fake.views, "no modal opens")

	channel, loadErr := c.app.loadIncidentChannel(c.ctx, external.ID)
	s.Require().NoError(loadErr)
	s.Nil(channel, "its channel is not synced")

	// A modal opened before the incident was known to be external is refused by the services on submit, and the
	// refusal is shown on the modal.
	c.incidents.EXPECT().UpdateIncident(mock.Anything, external.ID, mock.Anything).Return(nil, errExternalIncident).Once()
	s.Equal(rejected, c.submitDetails(external.ID), "a stale details modal")
	c.management.EXPECT().
		AddMilestone(mock.Anything, mock.MatchedBy(func(params rez.AddIncidentMilestoneParams) bool {
			return params.IncidentID == external.ID && params.Kind == im.KindMitigation
		})).
		Return(nil, errExternalIncident).
		Once()
	s.Equal(rejected, c.submitStatus(external.ID, im.KindMitigation), "a stale status modal")
}

func (s *AppSuite) TestIncidentManagementOffStopsOnlyDeclaringFromSlack() {
	helpText := strings.SplitN(new(App).helpText(), "\n", 2)[0]
	managed := func(state incident.ResponseState, channelID string) *ent.Incident {
		return &ent.Incident{ID: uuid.New(), Number: 4, Title: "Checkout outage", ResponseState: state, ChatChannelID: channelID}
	}

	s.Run("outside an incident channel only help answers", func() {
		c := s.newIncidentCommands(nil, false)
		s.Contains(c.command(""), textIncidentManagementOff)
		s.Contains(c.command("new"), textIncidentManagementOff)
		s.Contains(c.command("help"), helpText)
		s.Empty(c.fake.views)
	})

	s.Run("an open incident's channel keeps working", func() {
		c := s.newIncidentCommands(managed(incident.ResponseStateStarted, "C0INC"), false)
		for _, text := range []string{"", "update", "status"} {
			s.Empty(c.command(text), "/incident %q", text)
		}
		s.Empty(c.button(actionCallbackIdIncidentDetailsModalButton))
		s.Empty(c.button(actionCallbackIdIncidentMilestoneModalButton))
		s.Len(c.fake.views, 5, "every command and button opens its modal")
		channel, loadErr := c.app.loadIncidentChannel(c.ctx, c.inc.ID)
		s.Require().NoError(loadErr)
		s.NotNil(channel, "its channel keeps syncing")
	})

	s.Run("a resolved incident's details can still be updated", func() {
		c := s.newIncidentCommands(managed(incident.ResponseStateResolved, "C0INC"), false)
		s.Empty(c.command(""))
		s.Empty(c.command("update"))
		s.Empty(c.button(actionCallbackIdIncidentDetailsModalButton))
		s.Len(c.fake.views, 3)
		resolved := errs.PublicMessage(errIncidentResolved)
		s.Contains(c.command("status"), resolved, "its status can't change, so it can't reopen")
		s.Equal(resolved, c.button(actionCallbackIdIncidentMilestoneModalButton))

		c.incidents.EXPECT().UpdateIncident(mock.Anything, c.inc.ID, mock.Anything).Return(c.inc, nil).Once()
		s.Empty(c.submitDetails(c.inc.ID), "the update is saved")

		channel, loadErr := c.app.loadIncidentChannel(c.ctx, c.inc.ID)
		s.Require().NoError(loadErr)
		s.NotNil(channel, "its channel keeps syncing")
	})

	s.Run("stale modals can't declare or reopen", func() {
		c := s.newIncidentCommands(managed(incident.ResponseStateResolved, "C0INC"), false)
		off := errs.New(errs.CodeConflict, "Incident management is off for this organization.")
		c.management.EXPECT().Declare(mock.Anything, mock.Anything).Return(nil, off).Once()
		s.Equal(errs.PublicMessage(off), c.submitDetails(uuid.Nil), "a declare modal opened before it was turned off")
		c.management.EXPECT().
			AddMilestone(mock.Anything, mock.MatchedBy(func(params rez.AddIncidentMilestoneParams) bool {
				return params.IncidentID == c.inc.ID && params.Kind == im.KindImpact
			})).
			Return(nil, off).
			Once()
		s.Equal(errs.PublicMessage(off), c.submitStatus(c.inc.ID, im.KindImpact), "a status modal opened before it resolved")
		s.Empty(c.fake.postsTo("C0CMD"), "nothing is confirmed")
	})

	s.Run("a resolved incident without a channel gets none", func() {
		c := s.newIncidentCommands(managed(incident.ResponseStateResolved, ""), false)
		channel, loadErr := c.app.loadIncidentChannel(c.ctx, c.inc.ID)
		s.Require().NoError(loadErr)
		s.Nil(channel)
	})
}
