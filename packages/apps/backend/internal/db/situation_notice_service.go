package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	sit "github.com/rezible/rezible/ent/situation"
	sitnot "github.com/rezible/rezible/ent/situationnotice"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/messages"
	"github.com/rezible/rezible/pkg/situations"
)

const (
	// NoticeSyncDelay is how long after a situation changes its notices are synced. The change is published
	// inside its transaction, so the delay lets that commit before the sync reads it.
	NoticeSyncDelay = 5 * time.Second
	// MaxNoticesPerHour is how many new notices one installation posts to one channel in an hour.
	MaxNoticesPerHour = 10

	noticeCapReason    = "hourly notice limit reached"
	noticeFailedReason = "delivery failed"
	noticeOffReason    = "notices are turned off"
)

// SituationNoticeService posts a notice of each raised situation through every installation that sends them,
// and edits it as the situation changes. Integrations only render and send; which notices exist, when they
// are sent, the hourly limit and failures are decided here.
type SituationNoticeService struct {
	db             rez.Database
	links          frontend.Links
	clock          rez.Clock
	jobs           rez.JobService
	briefs         rez.SituationBriefService
	outputs        rez.InvestigationOutputService
	investigations rez.InvestigationService
	integrations   rez.IntegrationService
	orgs           rez.OrganizationService
}

func NewSituationNoticeService(db rez.Database, links frontend.Links, clock rez.Clock, jobService rez.JobService, briefs rez.SituationBriefService, outputs rez.InvestigationOutputService, investigations rez.InvestigationService, integrationService rez.IntegrationService, orgs rez.OrganizationService) *SituationNoticeService {
	return &SituationNoticeService{
		db:             db,
		links:          links,
		clock:          clock,
		jobs:           jobService,
		briefs:         briefs,
		outputs:        outputs,
		investigations: investigations,
		integrations:   integrationService,
		orgs:           orgs,
	}
}

func (s *SituationNoticeService) MessageHandlers() []rez.MessageEventHandler {
	return []rez.MessageEventHandler{
		messages.NewEventHandler("db.SituationNoticeService.onSituationUpdated", s.onSituationUpdated),
	}
}

func (s *SituationNoticeService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorker[jobs.SyncSituationNotices](&syncSituationNoticesWorker{service: s}),
		jobs.DefineWorker[jobs.DeliverSituationNotice](&deliverSituationNoticeWorker{service: s}),
	}
}

type syncSituationNoticesWorker struct {
	river.WorkerDefaults[jobs.SyncSituationNotices]
	service *SituationNoticeService
}

func (w *syncSituationNoticesWorker) Work(ctx context.Context, job *river.Job[jobs.SyncSituationNotices]) error {
	return w.service.sync(ctx, job.Args.SituationID)
}

type deliverSituationNoticeWorker struct {
	river.WorkerDefaults[jobs.DeliverSituationNotice]
	service *SituationNoticeService
}

func (w *deliverSituationNoticeWorker) Work(ctx context.Context, job *river.Job[jobs.DeliverSituationNotice]) error {
	return w.service.deliver(ctx, job.Args.NoticeID, job.Attempt >= job.MaxAttempts)
}

// onSituationUpdated decides nothing: it can run before the change commits, so it only schedules the sync,
// which reads the situation when it runs.
func (s *SituationNoticeService) onSituationUpdated(ctx context.Context, ev *rez.EventOnSituationUpdated) error {
	return s.scheduleSync(ctx, ev.SituationID)
}

// scheduleSync schedules a sync of the situation's notices after NoticeSyncDelay.
func (s *SituationNoticeService) scheduleSync(ctx context.Context, situationID uuid.UUID) error {
	dueAt := s.clock.Now().Add(NoticeSyncDelay).Truncate(time.Second).Add(time.Second)
	args := jobs.SyncSituationNotices{SituationID: situationID, DueAt: dueAt}
	if _, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: dueAt}); insertErr != nil {
		return fmt.Errorf("insert situation notice sync job: %w", insertErr)
	}
	return nil
}

// RetrySituationNotices marks the situation's failed notices sending and schedules a sync, which queues their
// delivery.
func (s *SituationNoticeService) RetrySituationNotices(ctx context.Context, situationID uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		querySituation := tx.Situation.Query().
			Where(sit.ID(situationID))
		exists, existsErr := querySituation.Exist(ctx)
		if existsErr != nil {
			return fmt.Errorf("check situation: %w", existsErr)
		}
		if !exists {
			return fmt.Errorf("%w: situation not found", errs.ErrNotFound)
		}
		markSending := tx.SituationNotice.Update().
			Where(sitnot.SituationID(situationID), sitnot.StatusEQ(sitnot.StatusFailed)).
			SetStatus(sitnot.StatusSending).
			ClearError()
		if updateErr := markSending.Exec(ctx); updateErr != nil {
			return fmt.Errorf("mark failed situation notices sending: %w", updateErr)
		}
		return s.scheduleSync(ctx, situationID)
	})
}

// noticeTarget is the installation and channel of a notice, which may not exist yet.
type noticeTarget struct {
	integrationID uuid.UUID
	channelID     string
}

// sync queues a delivery of each notice the raised situation has or is due.
func (s *SituationNoticeService) sync(ctx context.Context, situationID uuid.UUID) error {
	targets, targetsErr := s.noticeTargets(ctx, situationID)
	if targetsErr != nil {
		return targetsErr
	}
	deliveryRunning := false
	for _, target := range targets {
		running, queueErr := s.queueDelivery(ctx, situationID, target)
		if queueErr != nil {
			return fmt.Errorf("notice by installation %s: %w", target.integrationID, queueErr)
		}
		deliveryRunning = deliveryRunning || running
	}
	if deliveryRunning {
		// A running delivery may have read the situation before this change, and a delivery queued while
		// one runs is dropped as a duplicate. The sync runs again once that delivery has had time to finish.
		return river.JobSnooze(NoticeSyncDelay)
	}
	return nil
}

// noticeTargets are the notices of a raised situation by installations that send notices, and, while it is
// open, a new one for each such installation with a notice channel and no notice for it yet. A situation
// raised before an installation chose its channel is announced at its next change, a closed one never.
// Changing the channel later does not move a posted notice.
func (s *SituationNoticeService) noticeTargets(ctx context.Context, situationID uuid.UUID) ([]noticeTarget, error) {
	situation, getErr := s.db.Client(ctx).Situation.Get(ctx, situationID)
	if getErr != nil {
		if ent.IsNotFound(getErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("get situation: %w", getErr)
	}
	if situation.RaisedAt == nil {
		return nil, nil
	}

	installations, listErr := s.integrations.ListInstallations(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list installations: %w", listErr)
	}
	channels := make(map[uuid.UUID]string)
	for _, installation := range installations {
		sender, senderErr := s.sender(installation)
		if senderErr != nil {
			return nil, senderErr
		}
		if sender != nil {
			channels[installation.ID] = sender.SituationNoticeChannel()
		}
	}

	queryNotices := s.db.Client(ctx).SituationNotice.Query().
		Where(sitnot.SituationID(situationID))
	notices, queryErr := queryNotices.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query situation notices: %w", queryErr)
	}
	var targets []noticeTarget
	for _, notice := range notices {
		if _, sends := channels[notice.IntegrationID]; sends {
			targets = append(targets, noticeTarget{integrationID: notice.IntegrationID, channelID: notice.ChannelID})
		}
		delete(channels, notice.IntegrationID)
	}
	if situation.ClosedAt != nil {
		return targets, nil
	}
	for integrationID, channelID := range channels {
		if channelID != "" {
			targets = append(targets, noticeTarget{integrationID: integrationID, channelID: channelID})
		}
	}
	return targets, nil
}

// sender is the installation's notice sender, or nil when it sends none: its integration does not, or is no
// longer available.
func (s *SituationNoticeService) sender(installation *ent.Integration) (integrations.SituationNoticeSender, error) {
	installed, installedErr := s.integrations.AsInstalledIntegration(installation)
	if errors.Is(installedErr, integrations.ErrUnknownIntegration) {
		return nil, nil
	}
	if installedErr != nil {
		return nil, fmt.Errorf("installed integration %s: %w", installation.ID, installedErr)
	}
	sender, supported := installed.(integrations.SituationNoticeSender)
	if !supported {
		return nil, nil
	}
	return sender, nil
}

// queueDelivery saves the notice as sending, creating it if needed, and queues its delivery in the same
// transaction, so a write that fails queues nothing. A new notice is first checked against the hourly limit,
// and skipped when it is reached. Failed and skipped notices are left alone until retried. It returns whether
// a delivery of the notice is already running.
func (s *SituationNoticeService) queueDelivery(ctx context.Context, situationID uuid.UUID, target noticeTarget) (bool, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (bool, error) {
		// A delivery can mark the notice posted and finish between reading it as sending and queuing the job,
		// leaving the new job nothing to do. The row lock waits for that delivery's update, which locks the
		// row, so the status read here is the one the queued job sees. It is the only lock taken.
		lockNotice := func() (*ent.SituationNotice, error) {
			queryNotice := tx.SituationNotice.Query().
				Where(sitnot.SituationID(situationID), sitnot.IntegrationID(target.integrationID)).
				ForUpdate(ent.KeyUpdateLock)
			notice, queryErr := queryNotice.Only(ctx)
			if queryErr != nil {
				if !ent.IsNotFound(queryErr) {
					return nil, fmt.Errorf("get situation notice: %w", queryErr)
				}
			}
			return notice, nil
		}
		notice, queryErr := lockNotice()
		if queryErr != nil {
			return false, queryErr
		}
		if notice == nil {
			if createErr := s.createNotice(ctx, tx, situationID, target); createErr != nil {
				return false, createErr
			}
			notice, queryErr = lockNotice()
			if queryErr != nil {
				return false, queryErr
			}
			if notice == nil {
				return false, fmt.Errorf("situation notice missing after create")
			}
		}
		switch notice.Status {
		case sitnot.StatusSkipped, sitnot.StatusFailed:
			return false, nil
		case sitnot.StatusSending:
		default:
			markSending := tx.SituationNotice.UpdateOneID(notice.ID).
				SetStatus(sitnot.StatusSending).
				ClearError()
			if updateErr := markSending.Exec(ctx); updateErr != nil {
				return false, fmt.Errorf("mark situation notice sending: %w", updateErr)
			}
		}
		result, insertErr := s.jobs.Insert(ctx, jobs.DeliverSituationNotice{NoticeID: notice.ID}, nil)
		if insertErr != nil {
			return false, fmt.Errorf("insert situation notice delivery job: %w", insertErr)
		}
		running := result != nil && result.UniqueSkippedAsDuplicate && result.Job != nil &&
			result.Job.State == rivertype.JobStateRunning
		return running, nil
	})
}

// createNotice creates the notice as sending, or as skipped when the installation has created
// MaxNoticesPerHour notices in the channel in the past hour that were not skipped and have not failed.
// Concurrent syncs ignore the duplicate insert and can overshoot the limit slightly.
func (s *SituationNoticeService) createNotice(ctx context.Context, tx *ent.Client, situationID uuid.UUID, target noticeTarget) error {
	now := s.clock.Now()
	countRecent := tx.SituationNotice.Query().
		Where(
			sitnot.IntegrationID(target.integrationID),
			sitnot.ChannelID(target.channelID),
			sitnot.StatusNotIn(sitnot.StatusSkipped, sitnot.StatusFailed),
			sitnot.CreatedAtGT(now.Add(-time.Hour)),
		)
	recent, countErr := countRecent.Count(ctx)
	if countErr != nil {
		return fmt.Errorf("count recent notices: %w", countErr)
	}
	createNotice := tx.SituationNotice.Create().
		SetSituationID(situationID).
		SetIntegrationID(target.integrationID).
		SetChannelID(target.channelID).
		SetCreatedAt(now).
		SetUpdatedAt(now)
	if recent >= MaxNoticesPerHour {
		createNotice.SetStatus(sitnot.StatusSkipped).
			SetError(noticeCapReason)
	}
	upsertNotice := createNotice.
		OnConflictColumns(sitnot.FieldTenantID, sitnot.FieldSituationID, sitnot.FieldIntegrationID).
		DoNothing()
	if createErr := upsertNotice.Exec(ctx); createErr != nil {
		return fmt.Errorf("create situation notice: %w", createErr)
	}
	return nil
}

// readContent reads what the situation's notice shows, as it is now. The deployment is left out, not the
// notice, when its lookup fails.
func (s *SituationNoticeService) readContent(ctx context.Context, situationID uuid.UUID) (*integrations.SituationNoticeContent, error) {
	querySituation := s.db.Client(ctx).Situation.Query().
		Where(sit.ID(situationID)).
		WithEnvironment().
		WithMergedInto()
	situation, getErr := querySituation.Only(ctx)
	if getErr != nil {
		return nil, fmt.Errorf("get situation: %w", getErr)
	}
	content := &integrations.SituationNoticeContent{Situation: situation, Now: s.clock.Now()}

	content.SituationURL = s.links.Situation(situation)
	if target := situation.Edges.MergedInto; target != nil {
		content.MergedIntoURL = s.links.Situation(target)
	}

	if incidentErr := s.readIncidentLinks(ctx, content); incidentErr != nil {
		return nil, incidentErr
	}

	services, servicesErr := s.briefs.ListBriefServices(ctx, situation.ID)
	if servicesErr != nil {
		return nil, fmt.Errorf("list situation services: %w", servicesErr)
	}
	content.Services = services

	segments, segmentsErr := s.briefs.ListBriefSegments(ctx, situation.ID)
	if segmentsErr != nil {
		return nil, fmt.Errorf("list situation segments: %w", segmentsErr)
	}
	content.Segments = segments

	queryFindings := s.db.Client(ctx).WatchFinding.Query().
		Where(wfd.HasSituationObservationsWith(sitobs.SituationID(situation.ID))).
		WithWatch(func(query *ent.WatchQuery) {
			query.WithKnowledgeEntity()
		}).
		Order(wfd.ByConfirmedAt(), wfd.ByID())
	findings, findingsErr := queryFindings.All(ctx)
	if findingsErr != nil {
		return nil, fmt.Errorf("query situation watch findings: %w", findingsErr)
	}
	for _, finding := range findings {
		entity := finding.Edges.Watch.Edges.KnowledgeEntity
		watched := integrations.SituationNoticeWatchFinding{Service: entity, Status: finding.Edges.Watch.Status}
		content.WatchFindings = append(content.WatchFindings, watched)
	}

	resolved, resolveErr := s.integrations.ResolveInstalled(ctx)
	if resolveErr != nil {
		slog.ErrorContext(ctx, "resolve installed integrations for a situation notice", "error", resolveErr, "situation_id", situation.ID)
	}
	if resolveErr == nil && integrations.ReportedFeature(resolved, integrations.CapabilityDeployments).Available {
		deployment, deploymentErr := s.briefs.LatestDeploymentBefore(ctx, situation.ID)
		if deploymentErr != nil {
			slog.ErrorContext(ctx, "look up the latest deployment for a situation notice",
				"error", deploymentErr,
				"situation_id", situation.ID,
			)
		} else {
			content.Deployment = deployment
		}
	}

	content.Investigation = situations.InvestigationProgress{
		Closed:           situation.ClosedAt != nil,
		Muted:            situation.MutedAt != nil,
		Started:          situation.InvestigationID != nil,
		NotStartedReason: situation.InvestigationNotStartedReason,
	}
	if situation.InvestigationID != nil {
		params := rez.GetInvestigationReportParams{
			InvestigationID: *situation.InvestigationID,
			Selection:       rez.InvestigationReportSelectionCompleted,
		}
		report, reportErr := s.outputs.GetInvestigationReport(ctx, params)
		if reportErr != nil {
			return nil, fmt.Errorf("get investigation report: %w", reportErr)
		}
		content.Report = report
		detail, detailErr := s.investigations.ReadInvestigationDetail(ctx, *situation.InvestigationID)
		if detailErr != nil {
			return nil, fmt.Errorf("read investigation: %w", detailErr)
		}
		content.Investigation.LatestTurn = situations.TurnOutcomeOf(detail.LatestTurn)
		content.Investigation.Active = detail.ActiveTurn != nil
	}
	return content, nil
}

// readIncidentLinks offers the newest unresolved incident the situation is part of, or else declaring one, when
// incident management is on and the situation was not merged into another.
func (s *SituationNoticeService) readIncidentLinks(ctx context.Context, content *integrations.SituationNoticeContent) error {
	client := s.db.Client(ctx)
	queryIncident := client.Incident.Query().
		Where(
			incident.HasSituationsWith(sit.ID(content.Situation.ID)),
			incident.ResponseStateNEQ(incident.ResponseStateResolved),
		).
		Order(incident.ByOpenedAt(sql.OrderDesc()), incident.ByID(sql.OrderDesc()))
	unresolved, incidentErr := queryIncident.First(ctx)
	if incidentErr != nil {
		if !ent.IsNotFound(incidentErr) {
			return fmt.Errorf("query unresolved incident: %w", incidentErr)
		}
	}
	if unresolved != nil {
		content.IncidentURL = s.links.Incident(unresolved)
		return nil
	}

	situation := content.Situation
	if situation.CloseReason != nil && *situation.CloseReason == sit.CloseReasonMerged {
		return nil
	}
	enabled, enabledErr := s.orgs.IsIncidentManagementEnabled(ctx)
	if enabledErr != nil {
		return fmt.Errorf("read incident management: %w", enabledErr)
	}
	if !enabled {
		return nil
	}
	content.DeclareIncidentURL = s.links.DeclareIncident(situation)
	return nil
}

// deliver posts the notice, or edits its message, to show the situation as it is now, then fills in its link
// and channel name. It holds no transaction while it calls the provider. A notice that is not sending was
// delivered by an earlier job, or failed, and is left as it is.
//
// A post the provider accepted is only known once its reference is saved. If the job stops in between, the
// next attempt posts again: finding the earlier message would need the channel's history.
func (s *SituationNoticeService) deliver(ctx context.Context, noticeID uuid.UUID, lastAttempt bool) error {
	client := s.db.Client(ctx)
	notice, getErr := client.SituationNotice.Get(ctx, noticeID)
	if getErr != nil {
		if ent.IsNotFound(getErr) {
			return nil
		}
		return fmt.Errorf("get situation notice: %w", getErr)
	}
	if notice.Status != sitnot.StatusSending {
		return nil
	}
	installation, installationErr := client.Integration.Get(ctx, notice.IntegrationID)
	if installationErr != nil {
		if ent.IsNotFound(installationErr) {
			return nil
		}
		return s.recordFailure(ctx, notice, fmt.Errorf("get notice installation: %w", installationErr), lastAttempt)
	}
	sender, senderErr := s.sender(installation)
	if senderErr != nil {
		return s.recordFailure(ctx, notice, senderErr, lastAttempt)
	}
	if sender == nil {
		if notice.MessageRef != "" {
			return client.SituationNotice.UpdateOneID(notice.ID).
				SetStatus(sitnot.StatusPosted).
				Exec(ctx)
		}
		return client.SituationNotice.UpdateOneID(notice.ID).
			SetStatus(sitnot.StatusSkipped).
			SetError(noticeOffReason).
			Exec(ctx)
	}
	content, contentErr := s.readContent(ctx, notice.SituationID)
	if contentErr != nil {
		return s.recordFailure(ctx, notice, fmt.Errorf("build situation notice: %w", contentErr), lastAttempt)
	}
	if notice.MessageRef == "" {
		// A notice not posted yet goes to the installation's current channel, which an admin may have fixed.
		notice.ChannelID = sender.SituationNoticeChannel()
		if notice.ChannelID == "" {
			return client.SituationNotice.UpdateOneID(notice.ID).
				SetStatus(sitnot.StatusSkipped).
				SetError(noticeOffReason).
				Exec(ctx)
		}
	}

	markPosted := client.SituationNotice.UpdateOneID(notice.ID).
		SetStatus(sitnot.StatusPosted).
		ClearError()
	digest := sender.SituationNoticeDigest(content)
	if notice.MessageRef == "" || digest == "" || notice.ShownDigest != digest {
		attemptedAt := s.clock.Now()
		messageRef, sendErr := s.send(ctx, sender, notice, content)
		if sendErr != nil {
			return s.recordFailure(ctx, notice, sendErr, lastAttempt)
		}
		markPosted.SetShownDigest(digest).
			SetLastAttemptAt(attemptedAt)
		if messageRef != "" {
			markPosted.SetMessageRef(messageRef).
				SetChannelID(notice.ChannelID)
		}
	}
	posted, saveErr := markPosted.Save(ctx)
	if saveErr != nil {
		return fmt.Errorf("save situation notice: %w", saveErr)
	}
	s.fillDetails(ctx, sender, posted)
	return nil
}

// send edits the notice's message, or posts it and returns its reference.
func (s *SituationNoticeService) send(ctx context.Context, sender integrations.SituationNoticeSender, notice *ent.SituationNotice, content *integrations.SituationNoticeContent) (string, error) {
	if notice.MessageRef == "" {
		return sender.PostSituationNotice(ctx, notice.ChannelID, content)
	}
	// An edit that fails may still have been applied, so until the provider confirms one, what the message
	// shows is unknown and the next refresh edits it.
	clearShown := s.db.Client(ctx).SituationNotice.UpdateOneID(notice.ID).
		ClearShownDigest()
	if clearErr := clearShown.Exec(ctx); clearErr != nil {
		return "", fmt.Errorf("clear situation notice digest: %w", clearErr)
	}
	return "", sender.UpdateSituationNotice(ctx, notice.ChannelID, notice.MessageRef, content)
}

// recordFailure returns the failed post or edit, so the job tries again. On the last attempt the notice fails
// with the provider's reason; a posted notice keeps its message and link, so it shows that its update failed.
func (s *SituationNoticeService) recordFailure(ctx context.Context, notice *ent.SituationNotice, sendErr error, lastAttempt bool) error {
	if !lastAttempt {
		return sendErr
	}
	failNotice := s.db.Client(ctx).SituationNotice.UpdateOneID(notice.ID).
		SetStatus(sitnot.StatusFailed).
		SetError(s.deliveryErrorText(sendErr)).
		SetLastAttemptAt(s.clock.Now())
	if failErr := failNotice.Exec(ctx); failErr != nil {
		return errors.Join(sendErr, fmt.Errorf("fail situation notice: %w", failErr))
	}
	return sendErr
}

// fillDetails reads the posted notice's missing link and channel name. They do not fail the delivery: a
// later sync fills in what cannot be read now.
func (s *SituationNoticeService) fillDetails(ctx context.Context, sender integrations.SituationNoticeSender, notice *ent.SituationNotice) {
	if notice.Permalink != "" && notice.ChannelName != "" {
		return
	}
	update := s.db.Client(ctx).SituationNotice.UpdateOneID(notice.ID)
	if notice.Permalink == "" {
		permalink, permalinkErr := sender.SituationNoticeLink(ctx, notice.ChannelID, notice.MessageRef)
		if permalinkErr != nil {
			slog.WarnContext(ctx, "get situation notice link", "error", permalinkErr, "situation_id", notice.SituationID)
		} else {
			update.SetPermalink(permalink)
		}
	}
	if notice.ChannelName == "" {
		channelName, nameErr := sender.ChatChannelName(ctx, notice.ChannelID)
		if nameErr != nil {
			slog.WarnContext(ctx, "get situation notice channel name", "error", nameErr, "situation_id", notice.SituationID)
		} else {
			update.SetChannelName(channelName)
		}
	}
	if updateErr := update.Exec(ctx); updateErr != nil {
		slog.ErrorContext(ctx, "save situation notice details", "error", updateErr, "situation_id", notice.SituationID)
	}
}

// deliveryErrorText is the reason the provider gave, or a generic one: other errors may hold credentials.
func (s *SituationNoticeService) deliveryErrorText(deliveryErr error) string {
	if delivery, isDelivery := errors.AsType[*integrations.NoticeDeliveryError](deliveryErr); isDelivery {
		return delivery.Reason
	}
	return noticeFailedReason
}
