package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rezible/rezible/pkg/execution"

	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/errs"
)

// ArgsWithWorkerExecutionContext lets a job's args choose the identity its worker runs with,
// instead of the default tenant actor.
type ArgsWithWorkerExecutionContext interface {
	WorkerExecutionContext() execution.ActorKind
}

// SetContextualArgs populates context-derived fields before River encodes arguments and calculates uniqueness. Ordinary arguments are unchanged.
func SetContextualArgs(ctx context.Context, args JobArgs) error {
	if tenantArgs, hasTenantID := args.(tenantIDArgs); hasTenantID {
		tenantID, tenantOK := execution.GetContext(ctx).TenantID()
		if !tenantOK {
			return errs.ErrTenantContextMissing
		}
		if current := tenantArgs.tenantID(); current != 0 && current != tenantID {
			return fmt.Errorf("%w: job tenant does not match the inserting context", errs.ErrForbidden)
		}
		tenantArgs.setTenantID(tenantID)
	}
	return nil
}

type tenantIDArgs interface {
	tenantID() int
	setTenantID(int)
}

// TenantArgs scopes job uniqueness to the enqueueing tenant; it does not affect
// the worker's identity. Embed it by value and define Kind on a pointer receiver
// so context fields can be populated. Other unique fields must also carry
// river:"unique" tags.
type TenantArgs struct {
	TenantID int `json:"tenant_id" river:"unique"`
}

func (a *TenantArgs) tenantID() int {
	return a.TenantID
}

func (a *TenantArgs) setTenantID(tenantID int) {
	a.TenantID = tenantID
}

type ProcessProviderEventArgs struct {
	TenantArgs
	Event rez.ProviderEvent `json:"event" river:"unique"`
}

func (*ProcessProviderEventArgs) Kind() string {
	return "process-provider-event"
}

func (*ProcessProviderEventArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type ReobserveNormalizedEvent struct {
	EventId uuid.UUID
	At      time.Time
}

func (ReobserveNormalizedEvent) Kind() string { return "reobserve-normalized-event" }

type ProjectNormalizedEvent struct {
	EventId uuid.UUID
}

func (ProjectNormalizedEvent) Kind() string {
	return "project-normalized-event"
}

// ProjectNormalizedEventMaxAttempts is the projection job's attempt budget. The projection worker stops retrying
// missing relationship endpoints before it runs out.
const ProjectNormalizedEventMaxAttempts = 25

func (ProjectNormalizedEvent) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: ProjectNormalizedEventMaxAttempts,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

type SyncIntegrationSourceEvents struct {
	IntegrationId uuid.UUID `json:"integration_id"`
	Sources       []string  `json:"sources"`
	SyncReason    string    `json:"sync_reason,omitempty"`
}

func (SyncIntegrationSourceEvents) Kind() string {
	return "sync-integration-events"
}

// SyncScheduledIntegrationSources queues a sync of the scheduled sources of every installation whose integration
// declares them, in every organization.
type SyncScheduledIntegrationSources struct{}

func (SyncScheduledIntegrationSources) Kind() string {
	return "sync-scheduled-integration-sources"
}

// WorkerExecutionContext runs the job as the system, since it lists installations across organizations.
func (SyncScheduledIntegrationSources) WorkerExecutionContext() execution.ActorKind {
	return execution.KindSystem
}

// DeleteExpiredAuthSessions deletes the expired sign-in sessions of every organization.
type DeleteExpiredAuthSessions struct{}

func (DeleteExpiredAuthSessions) Kind() string {
	return "delete-expired-auth-sessions"
}

// WorkerExecutionContext runs the job as the system, since sessions span organizations.
func (DeleteExpiredAuthSessions) WorkerExecutionContext() execution.ActorKind {
	return execution.KindSystem
}

type SendIncidentDebriefRequests struct {
	IncidentId uuid.UUID
}

func (SendIncidentDebriefRequests) Kind() string {
	return "send-incident-debrief-requests"
}

type GenerateIncidentDebriefResponse struct {
	DebriefId uuid.UUID
}

func (GenerateIncidentDebriefResponse) Kind() string {
	return "generate-incident-debrief-response"
}

type GenerateIncidentDebriefSuggestions struct {
	DebriefId uuid.UUID
}

func (GenerateIncidentDebriefSuggestions) Kind() string {
	return "generate-incident-debrief-suggestions"
}

type ScanOncallShifts struct{}

func (ScanOncallShifts) Kind() string {
	return "scan-oncall-shifts"
}

type EnsureShiftHandoverSent struct {
	ShiftId uuid.UUID
}

func (EnsureShiftHandoverSent) Kind() string { return "ensure-shift-handover-sent" }

type EnsureShiftHandoverReminderSent struct {
	ShiftId uuid.UUID
}

func (EnsureShiftHandoverReminderSent) Kind() string { return "ensure-shift-handover-reminder-sent" }

type GenerateShiftMetrics struct {
	ShiftId uuid.UUID
}

func (GenerateShiftMetrics) Kind() string {
	return "generate-shift-metrics"
}

const AgentTurnsQueue = "agent-turns"

type InvokeAgentTurn struct {
	AgentSessionID uuid.UUID `json:"agent_session_id"`
	AgentTurnID    uuid.UUID `json:"agent_turn_id" river:"unique"`
}

func (InvokeAgentTurn) Kind() string {
	return "invoke-agent-turn"
}

func (InvokeAgentTurn) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       AgentTurnsQueue,
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// PruneAgentTranscripts removes the transcripts of agent sessions past retention in every organization.
type PruneAgentTranscripts struct{}

func (PruneAgentTranscripts) Kind() string {
	return "prune-agent-transcripts"
}

// WorkerExecutionContext runs the job as the system, since sessions span organizations.
func (PruneAgentTranscripts) WorkerExecutionContext() execution.ActorKind {
	return execution.KindSystem
}

// RunEntityHealthCheck wakes one check of an entity health profile at WakeAt: to poll its due window, to retry a
// poll its installation was too busy for, or to recover a claim that expired. Stored state decides whether anything
// is due; a wake-up for another version of the profile, or one that finds nothing due, does nothing. It is unique by
// args, so scheduling one wake-up again is one job.
type RunEntityHealthCheck struct {
	ProfileID uuid.UUID `json:"profile_id" river:"unique"`
	Version   int       `json:"version" river:"unique"`
	CheckID   uuid.UUID `json:"check_id" river:"unique"`
	WakeAt    time.Time `json:"wake_at" river:"unique"`
}

func (RunEntityHealthCheck) Kind() string {
	return "run-entity-health-check"
}

// InsertOpts allows seven attempts: with River's default backoff of attempt⁴ seconds, the six retries span about 38
// minutes, so a check outlasts a short database or installation outage. A wake-up that fails to claim, or a poll
// whose read fails to commit, on the last attempt skips its window and schedules the check's next regular poll. A
// last attempt that cannot schedule it snoozes, which uses no attempt, and tries again.
func (RunEntityHealthCheck) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 7,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// PruneEntityHealthEvidence removes entity health assessments and health check provider reads past retention in
// every organization.
type PruneEntityHealthEvidence struct{}

func (PruneEntityHealthEvidence) Kind() string {
	return "prune-entity-health-evidence"
}

// WorkerExecutionContext runs the job as the system, since retention spans organizations.
func (PruneEntityHealthEvidence) WorkerExecutionContext() execution.ActorKind {
	return execution.KindSystem
}

type ReconcileInvestigation struct {
	InvestigationID uuid.UUID `json:"investigation_id"`
}

func (ReconcileInvestigation) Kind() string {
	return "reconcile-investigation"
}

// SettleAlertEpisode recomputes an alert episode's state at a deadline: a window timeout, a supersession
// or the episode's closing time. It is unique by args, so repeated scheduling of one deadline is one job.
type SettleAlertEpisode struct {
	EpisodeID uuid.UUID `json:"episode_id"`
	DueAt     time.Time `json:"due_at"`
}

func (SettleAlertEpisode) Kind() string {
	return "settle-alert-episode"
}

func (SettleAlertEpisode) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// ProcessSituationObservation places a changed observation into a situation, or refreshes the situations
// observing it. It is not unique: a trigger dropped while an identical job runs would miss the change, so its
// handler is idempotent instead.
type ProcessSituationObservation struct {
	Ref rez.SituationObservationRef `json:"ref"`
}

func (ProcessSituationObservation) Kind() string {
	return "process-situation-observation"
}

// RefreshObservationScopes computes again, at DueAt, the scopes of the observations of unclosed situations,
// after the knowledge structure they resolve through changed. DueAt is a delay after the change, rounded up to
// the second, and the job is unique by args: the changes within the delay are one refresh, and a change while a
// refresh runs schedules another rather than being dropped.
type RefreshObservationScopes struct {
	TenantArgs
	DueAt time.Time `json:"due_at" river:"unique"`
}

func (*RefreshObservationScopes) Kind() string {
	return "refresh-observation-scopes"
}

func (*RefreshObservationScopes) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// SituationsQueue runs situation evaluations, which may wait on a model judge, apart from the default queue.
const SituationsQueue = "situations"

// EvaluateSituation brings a situation's closure, investigation and judgment up to date. An immediate
// trigger has no due time and is not unique: a trigger dropped while an identical job runs would miss the
// change, so its handler is idempotent instead. A deadline carries its due time and is unique by args, so
// repeated scheduling of one deadline is one job.
type EvaluateSituation struct {
	SituationID uuid.UUID  `json:"situation_id"`
	DueAt       *time.Time `json:"due_at,omitempty"`
}

func (EvaluateSituation) Kind() string {
	return "evaluate-situation"
}

func (a EvaluateSituation) InsertOpts() river.InsertOpts {
	if a.DueAt == nil {
		return river.InsertOpts{Queue: SituationsQueue}
	}
	return river.InsertOpts{Queue: SituationsQueue, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// DeliverSituationNotice posts a situation notice, or edits its message, to show the situation as it is when the
// job runs. It is unique while queued or running, so one delivery of a notice runs at a time.
type DeliverSituationNotice struct {
	NoticeID uuid.UUID `json:"notice_id"`
}

func (DeliverSituationNotice) Kind() string {
	return "deliver-situation-notice"
}

func (DeliverSituationNotice) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 5,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// SyncSituationNotices queues the deliveries of a situation's chat notices at DueAt. DueAt is a delay after the change,
// rounded up to the second, and the job is unique by args: changes within a second are one sync, and a
// change while a sync runs schedules another rather than being dropped.
type SyncSituationNotices struct {
	SituationID uuid.UUID `json:"situation_id" river:"unique"`
	DueAt       time.Time `json:"due_at" river:"unique"`
}

func (SyncSituationNotices) Kind() string {
	return "sync-situation-notices"
}

func (SyncSituationNotices) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

type SendReviewRequestMessage struct{ ReviewID uuid.UUID }

func (SendReviewRequestMessage) Kind() string { return "send-review-request-message" }
func (SendReviewRequestMessage) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// RunWatchChecks records a watch's results due by DueAt, the due time of its next unrecorded bucket or of an
// assessment deadline, reassesses the watch, and schedules the next. It is unique by args, so scheduling one due time again is one job. A
// failed provider read is retried until the last attempt, which records it; the phases read before it are recorded,
// and the watch is held for the job's retries until a cutoff, which cancels the job and records the failed read's
// buckets as failed. Each attempt reads under a fresh claim issued to the job's ID.
type RunWatchChecks struct {
	WatchID uuid.UUID `json:"watch_id" river:"unique"`
	DueAt   time.Time `json:"due_at" river:"unique"`
}

func (RunWatchChecks) Kind() string {
	return "run-watch-checks"
}

func (RunWatchChecks) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// ExpireWatchReadClaim reconciles a watch's read claim once it lapses at ExpiresAt: it charges the claim's
// outstanding reservation and clears it. It is scheduled with each acquisition or renewal, and does nothing once the
// watch has another claim or expiry.
type ExpireWatchReadClaim struct {
	WatchID   uuid.UUID `json:"watch_id" river:"unique"`
	ClaimID   uuid.UUID `json:"claim_id" river:"unique"`
	ExpiresAt time.Time `json:"expires_at" river:"unique"`
}

func (ExpireWatchReadClaim) Kind() string {
	return "expire-watch-read-claim"
}

func (ExpireWatchReadClaim) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 5,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// SettleWatchRetryHold settles the work a watch's retry hold for JobID protects once RetryUntil passes. It does
// nothing once the watch has another hold or none.
type SettleWatchRetryHold struct {
	WatchID    uuid.UUID `json:"watch_id" river:"unique"`
	JobID      int64     `json:"job_id" river:"unique"`
	RetryUntil time.Time `json:"retry_until" river:"unique"`
}

func (SettleWatchRetryHold) Kind() string {
	return "settle-watch-retry-hold"
}

func (SettleWatchRetryHold) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 5,
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// VerifyWatchOutcome computes the outcome verification of a watch whose assessment settled the regression its
// allowed finding reported, from stored state.
// It is not unique: a verification dropped while another runs could miss a situation linked meanwhile, and
// recomputing is idempotent.
type VerifyWatchOutcome struct {
	WatchID uuid.UUID `json:"watch_id"`
}

func (VerifyWatchOutcome) Kind() string {
	return "verify-watch-outcome"
}

// StartLearningExtraction starts an extraction run's extractor session, now or, for a run deferred until its
// agent's budget resets, at DueAt. A deferred run's start is unique by args, so it is scheduled once per reset. An
// immediate start is not unique: a run reset or retried while its earlier start job is still running needs a new
// one, and a start finding the run no longer pending does nothing.
type StartLearningExtraction struct {
	RunID uuid.UUID `json:"run_id" river:"unique"`
	DueAt time.Time `json:"due_at" river:"unique"`
}

func (StartLearningExtraction) Kind() string {
	return "start-learning-extraction"
}

func (a StartLearningExtraction) InsertOpts() river.InsertOpts {
	if a.DueAt.IsZero() {
		return river.InsertOpts{}
	}
	return river.InsertOpts{
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: UniqueStateNonCompleted,
		},
	}
}

// AttributeDeploymentChanges recomputes a deployment's ChangeLink rows from stored state. It is not unique: an
// attribution dropped while another runs could miss a proposal recorded meanwhile, and recomputing is idempotent.
type AttributeDeploymentChanges struct {
	ChangePointID uuid.UUID `json:"change_point_id"`
}

func (AttributeDeploymentChanges) Kind() string {
	return "attribute-deployment-changes"
}
