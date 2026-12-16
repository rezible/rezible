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
	dbTestSuite
}

func TestSituationNoticeServiceSuite(t *testing.T) {
	suite.Run(t, &SituationNoticeServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// situationNoticeServiceFixture holds the database the SituationNoticeServiceSuite tests use.
type situationNoticeServiceFixture struct {
	s   *SituationNoticeServiceSuite
	tdb rez.Database
}

func (s *SituationNoticeServiceSuite) newSituationNoticeServiceFixture(ctx context.Context, tdb rez.Database) *situationNoticeServiceFixture {
	return &situationNoticeServiceFixture{s: s, tdb: tdb}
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
	installation := s.createTestIntegration(ctx, tdb, "chat")
	f := &noticeHarness{sender: &scriptedNoticeSender{noticeSender: noticeSender{installation: installation, channel: "channel-1"}}}
	briefs := mocks.NewMockSituationBriefService(s.T())
	briefs.EXPECT().ListBriefServices(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	briefs.EXPECT().ListBriefSegments(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	installations := mocks.NewMockIntegrationService(s.T())
	installations.EXPECT().ListInstallations(mock.Anything).Return([]*ent.Integration{installation}, nil).Maybe()
	installations.EXPECT().ResolveInstalled(mock.Anything).Return(nil, nil).Maybe()
	installations.EXPECT().
		AsInstalledIntegration(mock.Anything).
		RunAndReturn(func(*ent.Integration) (rez.InstalledIntegration, error) {
			if f.senderErr != nil {
				return nil, f.senderErr
			}
			return f.sender, nil
		}).
		Maybe()
	noticeJobs := mocks.NewMockJobService(s.T())
	noticeJobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			if f.insertErr != nil {
				return nil, f.insertErr
			}
			if sync, isSync := args.(jobs.SyncSituationNotices); isSync {
				f.syncs = append(f.syncs, sync)
				return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
			}
			if f.deliveryRunning {
				running := &rivertype.JobRow{State: rivertype.JobStateRunning}
				return &rivertype.JobInsertResult{Job: running, UniqueSkippedAsDuplicate: true}, nil
			}
			f.deliveries = append(f.deliveries, args.(jobs.DeliverSituationNotice))
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
		}).
		Maybe()
	f.notices = NewSituationNoticeService(tdb, frontend.NewLinks(s.Config().App), test.NewClock(noticeTestOpenedAt.Add(time.Minute)), noticeJobs, briefs, nil, nil, installations, &OrganizationService{db: tdb})
	return f
}

// deliverQueued runs each queued delivery, and returns the error of the last.
func (f *noticeHarness) deliverQueued(ctx context.Context, lastAttempt bool) error {
	var deliverErr error
	for _, delivery := range f.deliveries {
		deliverErr = f.notices.deliver(ctx, delivery.NoticeID, lastAttempt)
	}
	f.deliveries = nil
	return deliverErr
}

func (f *situationNoticeServiceFixture) onlyNotice(ctx context.Context, situationID uuid.UUID) *ent.SituationNotice {
	notice, getErr := f.tdb.Client(ctx).SituationNotice.Query().
		Where(sitnot.SituationID(situationID)).
		Only(ctx)
	f.s.Require().NoError(getErr)
	return notice
}

func (s *SituationNoticeServiceSuite) TestFailedSyncSavesNoNotice() {
	cases := map[string]func(f *noticeHarness){
		"the write fails":                 func(f *noticeHarness) { f.insertErr = errors.New("database unavailable") },
		"the installation cannot be read": func(f *noticeHarness) { f.senderErr = errors.New("decode installation config") },
	}
	for name, fail := range cases {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
			situation := noticeFixture.createRaisedSituation(ctx, 1)
			f := s.newNoticeHarness(ctx, tdb)
			fail(f)

			s.Require().Error(f.notices.sync(ctx, situation.ID))

			exists, existsErr := tdb.Client(ctx).SituationNotice.Query().
				Where(sitnot.SituationID(situation.ID)).
				Exist(ctx)
			s.Require().NoError(existsErr)
			s.False(exists, "the notice was not saved")
			s.Empty(f.deliveries)
		})
	}
}

func (s *SituationNoticeServiceSuite) TestFailedDeliveryFailsOnLastAttempt() {
	cases := []struct {
		name   string
		fail   func(f *noticeHarness)
		reason string
	}{
		{
			name: "the provider refuses the post",
			fail: func(f *noticeHarness) {
				f.sender.deliveryErr = &integrations.NoticeDeliveryError{Reason: "channel_not_found", Err: errors.New("slack: channel_not_found")}
			},
			reason: "channel_not_found",
		},
		{
			name:   "the installation cannot be read",
			fail:   func(f *noticeHarness) { f.senderErr = errors.New("decode installation config") },
			reason: noticeFailedReason,
		},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			ctx, tdb := s.SetupTestDatabase()
			noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
			situation := noticeFixture.createRaisedSituation(ctx, 1)
			f := s.newNoticeHarness(ctx, tdb)
			s.Require().NoError(f.notices.sync(ctx, situation.ID))
			s.Require().Len(f.deliveries, 1)
			queued := f.deliveries
			tc.fail(f)

			s.Require().Error(f.deliverQueued(ctx, false))
			s.Equal(sitnot.StatusSending, noticeFixture.onlyNotice(ctx, situation.ID).Status, "an attempt that is not the last stays sending")

			f.deliveries = queued
			s.Require().Error(f.deliverQueued(ctx, true))
			failed := noticeFixture.onlyNotice(ctx, situation.ID)
			s.Equal(sitnot.StatusFailed, failed.Status)
			s.Equal(tc.reason, failed.Error)
			s.Empty(failed.MessageRef)
		})
	}
}

func (s *SituationNoticeServiceSuite) TestFailedNoticeIsRetriedOnce() {
	ctx, tdb := s.SetupTestDatabase()
	noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
	situation := noticeFixture.createRaisedSituation(ctx, 1)
	f := s.newNoticeHarness(ctx, tdb)
	f.sender.digest = "shown"
	createNotice := tdb.Client(ctx).SituationNotice.Create().
		SetSituationID(situation.ID).
		SetIntegrationID(f.sender.installation.ID).
		SetChannelID("channel-1").
		SetStatus(sitnot.StatusFailed).
		SetError("channel_not_found")
	s.Require().NoError(createNotice.Exec(ctx))

	s.Run("a later sync leaves the failed notice alone", func() {
		s.Require().NoError(f.notices.sync(ctx, situation.ID))
		s.Empty(f.deliveries)

		stillFailed := noticeFixture.onlyNotice(ctx, situation.ID)
		s.Equal(sitnot.StatusFailed, stillFailed.Status)
		s.Equal("channel_not_found", stillFailed.Error)
	})

	s.Run("a retry posts once", func() {
		f.sender.deliveryErr = nil
		f.sender.channel = "channel-2"
		posts := f.sender.posts

		s.Require().NoError(f.notices.RetrySituationNotices(ctx, situation.ID))
		s.Equal(sitnot.StatusSending, noticeFixture.onlyNotice(ctx, situation.ID).Status)
		s.Require().Len(f.syncs, 1)
		s.Require().NoError(f.notices.sync(ctx, situation.ID))
		s.Require().Len(f.deliveries, 1)
		// The delivery is queued again before the first runs.
		f.deliveries = append(f.deliveries, f.deliveries[0])
		s.Require().NoError(f.deliverQueued(ctx, false))

		s.Equal(posts+1, f.sender.posts)
		posted := noticeFixture.onlyNotice(ctx, situation.ID)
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
	noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
	situation := noticeFixture.createRaisedSituation(ctx, 1)
	f := s.newNoticeHarness(ctx, tdb)
	s.Require().NoError(f.notices.sync(ctx, situation.ID))
	f.sender.channel = ""

	s.Require().NoError(f.deliverQueued(ctx, false))

	skipped := noticeFixture.onlyNotice(ctx, situation.ID)
	s.Equal(sitnot.StatusSkipped, skipped.Status)
	s.Equal(noticeOffReason, skipped.Error)
	s.Zero(f.sender.posts)
}

func (s *SituationNoticeServiceSuite) TestUnconfirmedEditIsMadeAgain() {
	ctx, tdb := s.SetupTestDatabase()
	noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
	situation := noticeFixture.createRaisedSituation(ctx, 1)
	f := s.newNoticeHarness(ctx, tdb)
	f.sender.digest = "first"
	s.Require().NoError(f.notices.sync(ctx, situation.ID))
	s.Require().NoError(f.deliverQueued(ctx, false))

	// The edit to the second state may have been applied, though it failed.
	f.sender.digest = "second"
	f.sender.deliveryErr = errors.New("request timed out")
	s.Require().NoError(f.notices.sync(ctx, situation.ID))
	s.Require().Error(f.deliverQueued(ctx, false))
	s.Empty(noticeFixture.onlyNotice(ctx, situation.ID).ShownDigest, "what the message shows is unknown")

	f.sender.digest = "first"
	f.sender.deliveryErr = nil
	s.Require().NoError(f.notices.sync(ctx, situation.ID))
	s.Require().NoError(f.deliverQueued(ctx, false))

	s.Equal(2, f.sender.edits, "the message is edited back to the first state")
	refreshed := noticeFixture.onlyNotice(ctx, situation.ID)
	s.Equal(sitnot.StatusPosted, refreshed.Status)
	s.Equal("first", refreshed.ShownDigest)
}

func (s *SituationNoticeServiceSuite) TestHourlyLimit() {
	ctx, tdb := s.SetupTestDatabase()
	noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
	f := s.newNoticeHarness(ctx, tdb)
	for number := range MaxNoticesPerHour {
		sending := noticeFixture.createRaisedSituation(ctx, number+1)
		s.Require().NoError(f.notices.sync(ctx, sending.ID))
	}
	s.Require().Len(f.deliveries, MaxNoticesPerHour)
	f.deliveries = nil

	situation := noticeFixture.createRaisedSituation(ctx, MaxNoticesPerHour+1)
	s.Require().NoError(f.notices.sync(ctx, situation.ID))

	skipped := noticeFixture.onlyNotice(ctx, situation.ID)
	s.Equal(sitnot.StatusSkipped, skipped.Status)
	s.Equal(noticeCapReason, skipped.Error)
	s.Empty(f.deliveries)

	s.Run("a failed notice does not count", func() {
		sending, firstErr := tdb.Client(ctx).SituationNotice.Query().
			Where(sitnot.StatusEQ(sitnot.StatusSending)).
			First(ctx)
		s.Require().NoError(firstErr)
		s.Require().NoError(sending.Update().SetStatus(sitnot.StatusFailed).Exec(ctx))
		fixed := noticeFixture.createRaisedSituation(ctx, MaxNoticesPerHour+2)

		s.Require().NoError(f.notices.sync(ctx, fixed.ID))

		s.Equal(sitnot.StatusSending, noticeFixture.onlyNotice(ctx, fixed.ID).Status)
	})

	s.Run("a notice created over an hour ago stops counting", func() {
		ageNotices := tdb.Client(ctx).SituationNotice.Update().
			SetCreatedAt(noticeTestOpenedAt.Add(-time.Hour))
		s.Require().NoError(ageNotices.Exec(ctx))
		later := noticeFixture.createRaisedSituation(ctx, MaxNoticesPerHour+3)

		s.Require().NoError(f.notices.sync(ctx, later.ID))

		s.Equal(sitnot.StatusSending, noticeFixture.onlyNotice(ctx, later.ID).Status)
	})
}

func (s *SituationNoticeServiceSuite) TestRefreshWhileDeliveryRuns() {
	ctx, tdb := s.SetupTestDatabase()
	noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
	situation := noticeFixture.createRaisedSituation(ctx, 1)
	f := s.newNoticeHarness(ctx, tdb)
	f.sender.digest = "first"
	s.Require().NoError(f.notices.sync(ctx, situation.ID))
	running := f.deliveries
	f.deliveries = nil

	// The situation changes after the running delivery read it, and the refresh finds that delivery running.
	f.deliveryRunning = true
	syncErr := f.notices.sync(ctx, situation.ID)
	_, snoozed := errors.AsType[*river.JobSnoozeError](syncErr)
	s.Require().True(snoozed, "the sync is snoozed: %v", syncErr)
	s.Empty(f.deliveries)

	// The running delivery finishes with what it read, then the snoozed sync runs again.
	f.deliveries = running
	s.Require().NoError(f.deliverQueued(ctx, false))
	f.deliveryRunning = false
	f.sender.digest = "second"
	s.Require().NoError(f.notices.sync(ctx, situation.ID))
	s.Require().NoError(f.deliverQueued(ctx, false))

	s.Equal(1, f.sender.posts, "one message")
	s.Equal(1, f.sender.edits)
	notice := noticeFixture.onlyNotice(ctx, situation.ID)
	s.Equal(sitnot.StatusPosted, notice.Status)
	s.Equal("second", notice.ShownDigest, "it shows the latest state")
}

func (s *SituationNoticeServiceSuite) TestUnchangedRefreshFillsMissingDetails() {
	ctx, tdb := s.SetupTestDatabase()
	noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
	situation := noticeFixture.createRaisedSituation(ctx, 1)
	f := s.newNoticeHarness(ctx, tdb)
	f.sender.digest = "shown"
	createNotice := tdb.Client(ctx).SituationNotice.Create().
		SetSituationID(situation.ID).
		SetIntegrationID(f.sender.installation.ID).
		SetChannelID("channel-1").
		SetMessageRef("message-1").
		SetShownDigest("shown")
	notice, createErr := createNotice.Save(ctx)
	s.Require().NoError(createErr)

	s.Require().NoError(f.notices.deliver(ctx, notice.ID, false))

	refreshed := noticeFixture.onlyNotice(ctx, situation.ID)
	s.Equal(sitnot.StatusPosted, refreshed.Status)
	s.Equal("https://chat.test/message-1", refreshed.Permalink)
	s.Equal("incidents", refreshed.ChannelName)
	s.Zero(f.sender.edits, "the message already shows the situation")
}

func (s *SituationNoticeServiceSuite) TestFailingDeploymentLookupOmitsDeployment() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newSituationNoticeServiceFixture(ctx, tdb)
	situation := f.createRaisedSituation(ctx, 1)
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
		ResolveInstalled(mock.Anything).
		Return(resolutions(&noticeSender{installation: &ent.Integration{ID: uuid.New()}, capabilities: []string{integrations.CapabilityDeployments}}), nil)
	notices := NewSituationNoticeService(tdb, frontend.NewLinks(s.Config().App), test.NewClock(noticeTestOpenedAt), nil, briefs, nil, nil, installations, &OrganizationService{db: tdb})

	content, readErr := notices.readContent(ctx, situation.ID)

	s.Require().NoError(readErr, "the notice is still sent")
	s.Equal([]*ent.KnowledgeEntity{checkout}, content.Services)
	s.Equal(eu, content.Segments)
	s.Nil(content.Deployment)
}

func (s *SituationNoticeServiceSuite) TestNoticeOffersTheUnresolvedIncidentOrDeclaringOne() {
	ctx, tdb := s.SetupTestDatabase()
	noticeFixture := s.newSituationNoticeServiceFixture(ctx, tdb)
	situation := noticeFixture.createRaisedSituation(ctx, 1)
	f := s.newNoticeHarness(ctx, tdb)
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

	unresolved, readErr := f.notices.readContent(ctx, situation.ID)
	s.Require().NoError(readErr)
	s.Contains(unresolved.IncidentURL, linked.Reference())
	s.Empty(unresolved.DeclareIncidentURL)

	s.Require().NoError(linked.Update().SetResponseState(incident.ResponseStateResolved).Exec(ctx))
	resolved, resolvedReadErr := f.notices.readContent(ctx, situation.ID)
	s.Require().NoError(resolvedReadErr)
	s.Empty(resolved.IncidentURL)
	s.Contains(resolved.DeclareIncidentURL, situation.Reference()+"?declare=incident")
}

func (f *situationNoticeServiceFixture) createRaisedSituation(ctx context.Context, number int) *ent.Situation {
	createSituation := f.tdb.Client(ctx).Situation.Create().
		SetNumber(number).
		SetEnvironmentID(f.s.ProductionEnvironmentID(ctx, f.tdb)).
		SetTitle("Checkout errors").
		SetOpenedAt(noticeTestOpenedAt).
		SetRaisedAt(noticeTestOpenedAt)
	situation, situationErr := createSituation.Save(ctx)
	f.s.Require().NoError(situationErr)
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
