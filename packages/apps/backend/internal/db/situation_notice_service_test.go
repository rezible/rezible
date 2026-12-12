package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	sitnot "github.com/rezible/rezible/ent/situationnotice"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

var noticeTestOpenedAt = time.Date(2026, 10, 16, 9, 30, 0, 0, time.UTC)

type SituationNoticeServiceSuite struct {
	test.Suite
}

func TestSituationNoticeServiceSuite(t *testing.T) {
	suite.Run(t, &SituationNoticeServiceSuite{Suite: test.NewSuite()})
}

// noticeHarness is a notice service whose installations are one sender, and whose queued jobs are kept for the
// test to run.
type noticeHarness struct {
	notices    *SituationNoticeService
	sender     *scriptedNoticeSender
	deliveries []jobs.DeliverSituationNotice
	syncs      []jobs.SyncSituationNotices
	// insertErr fails every job insert when set.
	insertErr error
	// deliveryRunning makes a delivery's insert find one of the notice already running.
	deliveryRunning bool
	// senderErr fails reading the installation's settings when set.
	senderErr error
}

func (s *SituationNoticeServiceSuite) newNoticeHarness(ctx context.Context, tdb rez.Database) *noticeHarness {
	installation := createTestIntegration(ctx, s.Require(), tdb, "chat")
	h := &noticeHarness{sender: &scriptedNoticeSender{noticeSender: noticeSender{installation: installation, channel: "channel-1"}}}
	briefs := mocks.NewMockSituationBriefService(s.T())
	briefs.EXPECT().ListBriefServices(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	briefs.EXPECT().ListBriefSegments(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	installations := mocks.NewMockIntegrationService(s.T())
	installations.EXPECT().ListInstallations(mock.Anything).Return([]*ent.Integration{installation}, nil).Maybe()
	installations.EXPECT().ListAllInstalled(mock.Anything).Return(nil, nil).Maybe()
	installations.EXPECT().
		AsInstalledIntegration(mock.Anything).
		RunAndReturn(func(*ent.Integration) (rez.InstalledIntegration, error) {
			if h.senderErr != nil {
				return nil, h.senderErr
			}
			return h.sender, nil
		}).
		Maybe()
	noticeJobs := mocks.NewMockJobService(s.T())
	noticeJobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			if h.insertErr != nil {
				return nil, h.insertErr
			}
			if sync, isSync := args.(jobs.SyncSituationNotices); isSync {
				h.syncs = append(h.syncs, sync)
				return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
			}
			if h.deliveryRunning {
				running := &rivertype.JobRow{State: rivertype.JobStateRunning}
				return &rivertype.JobInsertResult{Job: running, UniqueSkippedAsDuplicate: true}, nil
			}
			h.deliveries = append(h.deliveries, args.(jobs.DeliverSituationNotice))
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
		}).
		Maybe()
	h.notices = NewSituationNoticeService(tdb, frontend.NewLinks(s.Config().App), test.NewClock(noticeTestOpenedAt.Add(time.Minute)), noticeJobs, briefs, nil, nil, installations, &OrganizationService{db: tdb})
	return h
}

// deliverQueued runs each queued delivery, and returns the error of the last.
func (h *noticeHarness) deliverQueued(ctx context.Context, lastAttempt bool) error {
	var deliverErr error
	for _, delivery := range h.deliveries {
		deliverErr = h.notices.deliver(ctx, delivery.NoticeID, lastAttempt)
	}
	h.deliveries = nil
	return deliverErr
}

func (s *SituationNoticeServiceSuite) onlyNotice(ctx context.Context, tdb rez.Database, situationID uuid.UUID) *ent.SituationNotice {
	notice, getErr := tdb.Client(ctx).SituationNotice.Query().
		Where(sitnot.SituationID(situationID)).
		Only(ctx)
	s.Require().NoError(getErr)
	return notice
}

func (s *SituationNoticeServiceSuite) TestFailedSyncSavesNoNotice() {
	cases := map[string]func(h *noticeHarness){
		"the write fails":                 func(h *noticeHarness) { h.insertErr = errors.New("database unavailable") },
		"the installation cannot be read": func(h *noticeHarness) { h.senderErr = errors.New("decode installation config") },
	}
	for name, fail := range cases {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			situation := s.createRaisedSituation(ctx, tdb, 1)
			h := s.newNoticeHarness(ctx, tdb)
			fail(h)

			s.Require().Error(h.notices.sync(ctx, situation.ID))

			exists, existsErr := tdb.Client(ctx).SituationNotice.Query().
				Where(sitnot.SituationID(situation.ID)).
				Exist(ctx)
			s.Require().NoError(existsErr)
			s.False(exists, "the notice was not saved")
			s.Empty(h.deliveries)
		})
	}
}

func (s *SituationNoticeServiceSuite) TestFailedDeliveryFailsOnLastAttempt() {
	cases := []struct {
		name   string
		fail   func(h *noticeHarness)
		reason string
	}{
		{
			name: "the provider refuses the post",
			fail: func(h *noticeHarness) {
				h.sender.deliveryErr = &integrations.NoticeDeliveryError{Reason: "channel_not_found", Err: errors.New("slack: channel_not_found")}
			},
			reason: "channel_not_found",
		},
		{
			name:   "the installation cannot be read",
			fail:   func(h *noticeHarness) { h.senderErr = errors.New("decode installation config") },
			reason: noticeFailedReason,
		},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			ctx, tdb := s.SetupTestDatabase()
			situation := s.createRaisedSituation(ctx, tdb, 1)
			h := s.newNoticeHarness(ctx, tdb)
			s.Require().NoError(h.notices.sync(ctx, situation.ID))
			s.Require().Len(h.deliveries, 1)
			queued := h.deliveries
			tc.fail(h)

			s.Require().Error(h.deliverQueued(ctx, false))
			s.Equal(sitnot.StatusSending, s.onlyNotice(ctx, tdb, situation.ID).Status, "an attempt that is not the last stays sending")

			h.deliveries = queued
			s.Require().Error(h.deliverQueued(ctx, true))
			failed := s.onlyNotice(ctx, tdb, situation.ID)
			s.Equal(sitnot.StatusFailed, failed.Status)
			s.Equal(tc.reason, failed.Error)
			s.Empty(failed.MessageRef)
		})
	}
}

func (s *SituationNoticeServiceSuite) TestFailedNoticeIsRetriedOnce() {
	ctx, tdb := s.SetupTestDatabase()
	situation := s.createRaisedSituation(ctx, tdb, 1)
	h := s.newNoticeHarness(ctx, tdb)
	h.sender.digest = "shown"
	createNotice := tdb.Client(ctx).SituationNotice.Create().
		SetSituationID(situation.ID).
		SetIntegrationID(h.sender.installation.ID).
		SetChannelID("channel-1").
		SetStatus(sitnot.StatusFailed).
		SetError("channel_not_found")
	s.Require().NoError(createNotice.Exec(ctx))

	s.Run("a later sync leaves the failed notice alone", func() {
		s.Require().NoError(h.notices.sync(ctx, situation.ID))
		s.Empty(h.deliveries)

		stillFailed := s.onlyNotice(ctx, tdb, situation.ID)
		s.Equal(sitnot.StatusFailed, stillFailed.Status)
		s.Equal("channel_not_found", stillFailed.Error)
	})

	s.Run("a retry posts once", func() {
		h.sender.deliveryErr = nil
		h.sender.channel = "channel-2"
		posts := h.sender.posts

		s.Require().NoError(h.notices.RetrySituationNotices(ctx, situation.ID))
		s.Equal(sitnot.StatusSending, s.onlyNotice(ctx, tdb, situation.ID).Status)
		s.Require().Len(h.syncs, 1)
		s.Require().NoError(h.notices.sync(ctx, situation.ID))
		s.Require().Len(h.deliveries, 1)
		// The delivery is queued again before the first runs.
		h.deliveries = append(h.deliveries, h.deliveries[0])
		s.Require().NoError(h.deliverQueued(ctx, false))

		s.Equal(posts+1, h.sender.posts)
		posted := s.onlyNotice(ctx, tdb, situation.ID)
		s.Equal(sitnot.StatusPosted, posted.Status)
		s.Empty(posted.Error)
		s.Equal("message-1", posted.MessageRef)
		s.Equal("channel-2", posted.ChannelID, "it is posted to the channel chosen since")
		s.Equal("shown", posted.ShownDigest)
		s.Equal("https://chat.test/message-1", posted.Permalink)
	})
}

func (s *SituationNoticeServiceSuite) TestNoticeNotPostedBeforeNoticesTurnedOffIsSkipped() {
	ctx, tdb := s.SetupTestDatabase()
	situation := s.createRaisedSituation(ctx, tdb, 1)
	h := s.newNoticeHarness(ctx, tdb)
	s.Require().NoError(h.notices.sync(ctx, situation.ID))
	h.sender.channel = ""

	s.Require().NoError(h.deliverQueued(ctx, false))

	skipped := s.onlyNotice(ctx, tdb, situation.ID)
	s.Equal(sitnot.StatusSkipped, skipped.Status)
	s.Equal(noticeOffReason, skipped.Error)
	s.Zero(h.sender.posts)
}

func (s *SituationNoticeServiceSuite) TestUnconfirmedEditIsMadeAgain() {
	ctx, tdb := s.SetupTestDatabase()
	situation := s.createRaisedSituation(ctx, tdb, 1)
	h := s.newNoticeHarness(ctx, tdb)
	h.sender.digest = "first"
	s.Require().NoError(h.notices.sync(ctx, situation.ID))
	s.Require().NoError(h.deliverQueued(ctx, false))

	// The edit to the second state may have been applied, though it failed.
	h.sender.digest = "second"
	h.sender.deliveryErr = errors.New("request timed out")
	s.Require().NoError(h.notices.sync(ctx, situation.ID))
	s.Require().Error(h.deliverQueued(ctx, false))
	s.Empty(s.onlyNotice(ctx, tdb, situation.ID).ShownDigest, "what the message shows is unknown")

	h.sender.digest = "first"
	h.sender.deliveryErr = nil
	s.Require().NoError(h.notices.sync(ctx, situation.ID))
	s.Require().NoError(h.deliverQueued(ctx, false))

	s.Equal(2, h.sender.edits, "the message is edited back to the first state")
	refreshed := s.onlyNotice(ctx, tdb, situation.ID)
	s.Equal(sitnot.StatusPosted, refreshed.Status)
	s.Equal("first", refreshed.ShownDigest)
}

func (s *SituationNoticeServiceSuite) TestHourlyLimit() {
	ctx, tdb := s.SetupTestDatabase()
	h := s.newNoticeHarness(ctx, tdb)
	for number := range MaxNoticesPerHour {
		sending := s.createRaisedSituation(ctx, tdb, number+1)
		s.Require().NoError(h.notices.sync(ctx, sending.ID))
	}
	s.Require().Len(h.deliveries, MaxNoticesPerHour)
	h.deliveries = nil

	situation := s.createRaisedSituation(ctx, tdb, MaxNoticesPerHour+1)
	s.Require().NoError(h.notices.sync(ctx, situation.ID))

	skipped := s.onlyNotice(ctx, tdb, situation.ID)
	s.Equal(sitnot.StatusSkipped, skipped.Status)
	s.Equal(noticeCapReason, skipped.Error)
	s.Empty(h.deliveries)

	s.Run("a failed notice does not count", func() {
		sending, firstErr := tdb.Client(ctx).SituationNotice.Query().
			Where(sitnot.StatusEQ(sitnot.StatusSending)).
			First(ctx)
		s.Require().NoError(firstErr)
		s.Require().NoError(sending.Update().SetStatus(sitnot.StatusFailed).Exec(ctx))
		fixed := s.createRaisedSituation(ctx, tdb, MaxNoticesPerHour+2)

		s.Require().NoError(h.notices.sync(ctx, fixed.ID))

		s.Equal(sitnot.StatusSending, s.onlyNotice(ctx, tdb, fixed.ID).Status)
	})

	s.Run("a notice created over an hour ago stops counting", func() {
		ageNotices := tdb.Client(ctx).SituationNotice.Update().
			SetCreatedAt(noticeTestOpenedAt.Add(-time.Hour))
		s.Require().NoError(ageNotices.Exec(ctx))
		later := s.createRaisedSituation(ctx, tdb, MaxNoticesPerHour+3)

		s.Require().NoError(h.notices.sync(ctx, later.ID))

		s.Equal(sitnot.StatusSending, s.onlyNotice(ctx, tdb, later.ID).Status)
	})
}

func (s *SituationNoticeServiceSuite) TestRefreshWhileDeliveryRuns() {
	ctx, tdb := s.SetupTestDatabase()
	situation := s.createRaisedSituation(ctx, tdb, 1)
	h := s.newNoticeHarness(ctx, tdb)
	h.sender.digest = "first"
	s.Require().NoError(h.notices.sync(ctx, situation.ID))
	running := h.deliveries
	h.deliveries = nil

	// The situation changes after the running delivery read it, and the refresh finds that delivery running.
	h.deliveryRunning = true
	syncErr := h.notices.sync(ctx, situation.ID)
	_, snoozed := errors.AsType[*river.JobSnoozeError](syncErr)
	s.Require().True(snoozed, "the sync is snoozed: %v", syncErr)
	s.Empty(h.deliveries)

	// The running delivery finishes with what it read, then the snoozed sync runs again.
	h.deliveries = running
	s.Require().NoError(h.deliverQueued(ctx, false))
	h.deliveryRunning = false
	h.sender.digest = "second"
	s.Require().NoError(h.notices.sync(ctx, situation.ID))
	s.Require().NoError(h.deliverQueued(ctx, false))

	s.Equal(1, h.sender.posts, "one message")
	s.Equal(1, h.sender.edits)
	notice := s.onlyNotice(ctx, tdb, situation.ID)
	s.Equal(sitnot.StatusPosted, notice.Status)
	s.Equal("second", notice.ShownDigest, "it shows the latest state")
}

func (s *SituationNoticeServiceSuite) TestUnchangedRefreshFillsMissingDetails() {
	ctx, tdb := s.SetupTestDatabase()
	situation := s.createRaisedSituation(ctx, tdb, 1)
	h := s.newNoticeHarness(ctx, tdb)
	h.sender.digest = "shown"
	createNotice := tdb.Client(ctx).SituationNotice.Create().
		SetSituationID(situation.ID).
		SetIntegrationID(h.sender.installation.ID).
		SetChannelID("channel-1").
		SetMessageRef("message-1").
		SetShownDigest("shown")
	notice, createErr := createNotice.Save(ctx)
	s.Require().NoError(createErr)

	s.Require().NoError(h.notices.deliver(ctx, notice.ID, false))

	refreshed := s.onlyNotice(ctx, tdb, situation.ID)
	s.Equal(sitnot.StatusPosted, refreshed.Status)
	s.Equal("https://chat.test/message-1", refreshed.Permalink)
	s.Equal("incidents", refreshed.ChannelName)
	s.Zero(h.sender.edits, "the message already shows the situation")
}

func (s *SituationNoticeServiceSuite) TestFailingDeploymentLookupOmitsDeployment() {
	ctx, tdb := s.SetupTestDatabase()
	situation := s.createRaisedSituation(ctx, tdb, 1)
	checkout := &ent.KnowledgeEntity{ID: uuid.New()}

	briefs := mocks.NewMockSituationBriefService(s.T())
	briefs.EXPECT().
		ListBriefServices(mock.Anything, situation.ID).
		Return([]*ent.KnowledgeEntity{checkout}, nil)
	eu := []rez.EnvironmentScopeSegment{{ID: uuid.New(), Path: []string{"EU"}}}
	briefs.EXPECT().
		ListBriefSegments(mock.Anything, situation.ID).
		Return(eu, nil)
	briefs.EXPECT().
		LatestDeploymentBefore(mock.Anything, situation.ID).
		Return(nil, errors.New("changes lookup failed"))
	installations := mocks.NewMockIntegrationService(s.T())
	installations.EXPECT().
		ListAllInstalled(mock.Anything).
		Return([]rez.InstalledIntegration{&noticeSender{capabilities: []string{integrations.CapabilityDeployments}}}, nil)
	notices := NewSituationNoticeService(tdb, frontend.NewLinks(s.Config().App), test.NewClock(noticeTestOpenedAt), nil, briefs, nil, nil, installations, &OrganizationService{db: tdb})

	content, readErr := notices.readContent(ctx, situation.ID)

	s.Require().NoError(readErr, "the notice is still sent")
	s.Equal([]*ent.KnowledgeEntity{checkout}, content.Services)
	s.Equal(eu, content.Segments)
	s.Nil(content.Deployment)
}

func (s *SituationNoticeServiceSuite) TestNoticeOffersTheUnresolvedIncidentOrDeclaringOne() {
	ctx, tdb := s.SetupTestDatabase()
	situation := s.createRaisedSituation(ctx, tdb, 1)
	h := s.newNoticeHarness(ctx, tdb)
	client := tdb.Client(ctx)
	organizationID, organizationErr := client.Organization.Query().OnlyID(ctx)
	s.Require().NoError(organizationErr)
	enableIncidents := client.OrganizationPreferences.Create().
		SetOrganizationID(organizationID).
		SetEnableIncidentManagement(true)
	s.Require().NoError(enableIncidents.Exec(ctx))
	createIncident := client.Incident.Create().
		SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(ctx)).
		SetNumber(1).
		SetTitle("Checkout outage").
		AddSituationIDs(situation.ID)
	linked, createErr := createIncident.Save(ctx)
	s.Require().NoError(createErr)

	unresolved, readErr := h.notices.readContent(ctx, situation.ID)
	s.Require().NoError(readErr)
	s.Contains(unresolved.IncidentURL, linked.Reference())
	s.Empty(unresolved.DeclareIncidentURL)

	s.Require().NoError(linked.Update().SetResponseState(incident.ResponseStateResolved).Exec(ctx))
	resolved, resolvedReadErr := h.notices.readContent(ctx, situation.ID)
	s.Require().NoError(resolvedReadErr)
	s.Empty(resolved.IncidentURL)
	s.Contains(resolved.DeclareIncidentURL, situation.Reference()+"?declare=incident")
}

func (s *SituationNoticeServiceSuite) createRaisedSituation(ctx context.Context, tdb rez.Database, number int) *ent.Situation {
	createSituation := tdb.Client(ctx).Situation.Create().
		SetNumber(number).
		SetEnvironmentID(s.ProductionEnvironmentID(ctx, tdb)).
		SetTitle("Checkout errors").
		SetOpenedAt(noticeTestOpenedAt).
		SetRaisedAt(noticeTestOpenedAt)
	situation, situationErr := createSituation.Save(ctx)
	s.Require().NoError(situationErr)
	return situation
}

// noticeSender is an installation that sends notices to its channel, if any, and is never expected to send one.
type noticeSender struct {
	installation *ent.Integration
	capabilities []string
	channel      string
}

func (f *noticeSender) Integration() *ent.Integration {
	return f.installation
}

func (f *noticeSender) Config() rez.IntegrationInstallationConfig {
	return nil
}

func (f *noticeSender) Capabilities() []string {
	return f.capabilities
}

func (f *noticeSender) SituationNoticeChannel() string {
	return f.channel
}

func (f *noticeSender) PostSituationNotice(context.Context, string, *integrations.SituationNoticeContent) (string, error) {
	return "", errors.New("unexpected post")
}

func (f *noticeSender) UpdateSituationNotice(context.Context, string, string, *integrations.SituationNoticeContent) error {
	return errors.New("unexpected update")
}

// SituationNoticeDigest is empty, so every refresh edits the message.
func (f *noticeSender) SituationNoticeDigest(*integrations.SituationNoticeContent) string {
	return ""
}

func (f *noticeSender) SituationNoticeLink(context.Context, string, string) (string, error) {
	return "", errors.New("unexpected link")
}

func (f *noticeSender) ChatChannelName(context.Context, string) (string, error) {
	return "", errors.New("unexpected channel name")
}

// scriptedNoticeSender posts and edits with the given result, counting each, and gives the given digest.
type scriptedNoticeSender struct {
	noticeSender
	digest      string
	deliveryErr error
	posts       int
	edits       int
}

func (f *scriptedNoticeSender) PostSituationNotice(context.Context, string, *integrations.SituationNoticeContent) (string, error) {
	f.posts++
	if f.deliveryErr != nil {
		return "", f.deliveryErr
	}
	return "message-1", nil
}

func (f *scriptedNoticeSender) UpdateSituationNotice(context.Context, string, string, *integrations.SituationNoticeContent) error {
	f.edits++
	return f.deliveryErr
}

func (f *scriptedNoticeSender) SituationNoticeDigest(*integrations.SituationNoticeContent) string {
	return f.digest
}

func (f *scriptedNoticeSender) SituationNoticeLink(context.Context, string, string) (string, error) {
	return "https://chat.test/message-1", nil
}

func (f *scriptedNoticeSender) ChatChannelName(context.Context, string) (string, error) {
	return "incidents", nil
}
