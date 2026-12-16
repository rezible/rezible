package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/rezible/rezible/ent"
	ehc "github.com/rezible/rezible/ent/entityhealthcheck"
	ehp "github.com/rezible/rezible/ent/entityhealthprofile"
	"github.com/rezible/rezible/ent/environment"
	envsegment "github.com/rezible/rezible/ent/environmentsegment"
	"github.com/rezible/rezible/ent/integration"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/entityhealth"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
)

const (
	// entityHealthReadTimeout bounds one poll's range read: its request query, then its error query.
	entityHealthReadTimeout = 2 * integrations.TelemetryReadTimeout
	// entityHealthClaimTTL is how long a poll's claim stays live: the bounded read, then time to commit it.
	entityHealthClaimTTL = entityHealthReadTimeout + time.Minute
	// entityHealthBusyRetry is how long a poll waits while its installation has entityHealthInstallationClaims live
	// claims.
	entityHealthBusyRetry = time.Minute
	// entityHealthInstallationClaims is how many polls may read one installation at once.
	entityHealthInstallationClaims = 2
	// entityHealthAbandonTimeout bounds giving up a failed poll's claim, which runs even once the poll's context is
	// done.
	entityHealthAbandonTimeout = 10 * time.Second
	// entityHealthRescheduleRetry is how long a wake-up that could neither claim nor schedule the next poll on its
	// last attempt snoozes before trying again: one poll interval.
	entityHealthRescheduleRetry = entityhealth.PollInterval
	// entityHealthWakeUpSpacing moves a next poll off the running wake-up's own time, which River's uniqueness would
	// drop as a duplicate of the running job.
	entityHealthWakeUpSpacing = time.Second
)

// entityHealthClaim is what a wake-up's claim decided: the poll it claimed, or how long to wait for a deadline it
// ran early for; neither when it has nothing to do.
type entityHealthClaim struct {
	poll *entityHealthPoll
	wait time.Duration
}

// entityHealthPoll is a granted claim to read one window of a check.
type entityHealthPoll struct {
	args   jobs.RunEntityHealthCheck
	token  uuid.UUID
	window entityhealth.Window
	// schedule is the check's poll schedule at the claimed version.
	schedule entityhealth.Schedule
	// expiryJobID is the wake-up scheduled at the claim's expiry; zero when its insert found it already scheduled.
	expiryJobID int64
	// subjectEntityID, config and reader are the check's subject, configuration and installation when claimed.
	subjectEntityID uuid.UUID
	config          schematypes.RequestErrorRatioObjectiveConfig
	reader          integrations.WatchMetricReader
}

// entityHealthReadInput is what a poll's provider read asked for.
type entityHealthReadInput struct {
	ProfileID uuid.UUID `json:"profile_id"`
	Version   int       `json:"profile_version"`
	CheckID   uuid.UUID `json:"check_id"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
}

// entityHealthRead is what a poll's range read returned: the reader's result and error, when it returned.
type entityHealthRead struct {
	result     *integrations.WatchBucketReadResult
	readErr    error
	finishedAt time.Time
}

// sent reports whether the read dispatched a query.
func (r entityHealthRead) sent() bool {
	return r.result != nil && requestErrorRatioReadRecord{Requests: r.result.RequestRead, Errors: r.result.ErrorRead}.queries() > 0
}

// reading is the read as the window's request error ratio reading. A failed read judges no bucket and keeps the
// safe reason it failed for.
func (r entityHealthRead) reading(window entityhealth.Window, providerReadID *uuid.UUID) entityhealth.Reading {
	ratio := &entityhealth.RequestErrorRatioReading{ProviderReadID: providerReadID}
	switch {
	case r.readErr != nil && r.result != nil && r.result.FailureReason != "":
		ratio.Failure = schematypes.EntityHealthReason(r.result.FailureReason)
	case r.readErr != nil || r.result == nil:
		ratio.Failure = schematypes.EntityHealthReason(integrations.WatchReadUnavailable)
	default:
		for _, bucket := range r.result.Buckets {
			ratio.Buckets = append(ratio.Buckets, entityhealth.BucketCounts{
				Start:    bucket.Start,
				End:      bucket.End,
				Missing:  bucket.Missing,
				Invalid:  bucket.Invalid,
				Requests: bucket.Requests,
				Errors:   bucket.Errors,
			})
		}
	}
	return entityhealth.Reading{Window: window, RequestErrorRatio: ratio}
}

// pollCheck runs one wake-up of a check: it claims the check's latest due window, reads it outside any transaction
// and commits its assessment only while the claim still holds. A wake-up run early for its deadline snoozes until
// it. A wake-up that fails to claim returns the error, so River retries it within the job's attempts; on the last
// attempt it first leaves the check its next regular poll (see rescheduleFailedClaim). A poll that fails after
// claiming, its commit failing or its worker stopping, gives the claim up (see abandonPoll) and returns the error.
// A worker that dies without returning leaves its claim to the wake-up at the claim's expiry.
func (s *EntityHealthService) pollCheck(ctx context.Context, args jobs.RunEntityHealthCheck, finalAttempt bool) error {
	claim, claimErr := s.claimPoll(ctx, args)
	switch {
	case claimErr != nil && finalAttempt:
		return s.rescheduleFailedClaim(ctx, args, claimErr)
	case claimErr != nil:
		return claimErr
	case claim.wait > 0:
		return river.JobSnooze(claim.wait)
	case claim.poll == nil:
		return nil
	}
	read := s.readWindow(ctx, claim.poll)
	var pollErr error
	if stopErr := ctx.Err(); stopErr != nil {
		// The worker stopped during the read, which observed nothing.
		pollErr = fmt.Errorf("entity health poll stopped: %w", stopErr)
	} else if commitErr := s.commitPoll(ctx, claim.poll, read); commitErr != nil {
		pollErr = fmt.Errorf("commit entity health poll: %w", commitErr)
	} else {
		return nil
	}
	abandonCtx, cancelAbandon := context.WithTimeout(context.WithoutCancel(ctx), entityHealthAbandonTimeout)
	defer cancelAbandon()
	abandonErr := s.abandonPoll(abandonCtx, claim.poll, finalAttempt)
	if finalAttempt {
		slog.ErrorContext(ctx, "entity health poll failed on its last attempt, its window skipped",
			"entity_health_check_id", args.CheckID, "error", pollErr)
	} else {
		slog.WarnContext(ctx, "entity health poll failed, to be retried",
			"entity_health_check_id", args.CheckID, "error", pollErr)
	}
	if abandonErr != nil {
		// Giving up rolled back, leaving the claim and the wake-up at its expiry, which polls again. On the final
		// attempt River discards the job.
		return errors.Join(pollErr, fmt.Errorf("abandon entity health poll: %w", abandonErr))
	}
	return pollErr
}

// rescheduleFailedClaim handles a wake-up that failed to claim on the job's last attempt. River discards the job, and
// the check would have no wake-up left, so it schedules the check's next regular poll in one transaction, under the
// locks a claim takes, before returning the claim's error. It schedules nothing for a check that no longer polls at
// the wake-up's version, as after disablement, an edit, retirement or invalidation, nor for a check with a live
// claim, whose wake-up at expiry polls. A check not yet due keeps its due time, whose wake-up is already scheduled.
// A check that is due skips the window the wake-up failed to claim, recording nothing for it, and is due at the next
// regular poll after now, its expired claim cleared so that the claim's late worker cannot abandon it and move the
// schedule back. Either wake-up has the arguments of the regular poll's, so River's uniqueness makes them one job.
// If this transaction fails too, as it can while the database is failing, the job snoozes for a poll interval
// rather than being discarded. A snooze uses no attempt, so the job runs again on its last attempt: it claims afresh
// under the same locks, which ends it for a check that no longer polls or has a live claim, or polls the latest due
// window, or comes back here.
func (s *EntityHealthService) rescheduleFailedClaim(ctx context.Context, args jobs.RunEntityHealthCheck, claimErr error) error {
	rescheduleCtx, cancelReschedule := context.WithTimeout(context.WithoutCancel(ctx), entityHealthAbandonTimeout)
	defer cancelReschedule()
	rescheduleErr := s.db.WithTx(rescheduleCtx, func(ctx context.Context, tx *ent.Client) error {
		// The tenant's health key guards only the claim count, which this does not make.
		target, lockErr := s.lockPollTarget(ctx, tx, args, nil, false)
		if lockErr != nil || target == nil || !target.polls(args.Version) {
			return lockErr
		}
		now := s.clock.Now()
		if target.claimLive(now) {
			return nil
		}
		nextDue := *target.check.NextDueAt
		if !now.Before(nextDue) {
			nextDue = entityhealth.Schedule{Anchor: *target.profile.ActivatedAt}.NextDue(now)
			skip := tx.EntityHealthCheck.UpdateOne(target.check).
				ClearClaimToken().
				ClearClaimExpiresAt().
				SetNextDueAt(nextDue)
			if skipErr := skip.Exec(ctx); skipErr != nil {
				return fmt.Errorf("skip health check's failed window: %w", skipErr)
			}
		}
		_, scheduleErr := s.scheduleWakeUp(ctx, s.nextPoll(args, nextDue))
		return scheduleErr
	})
	if rescheduleErr != nil {
		slog.ErrorContext(ctx, "entity health claim failed on its last attempt and its next poll could not be scheduled, snoozing",
			"entity_health_check_id", args.CheckID, "error", claimErr, "reschedule_error", rescheduleErr,
			"snooze", entityHealthRescheduleRetry)
		return river.JobSnooze(entityHealthRescheduleRetry)
	}
	slog.ErrorContext(ctx, "entity health claim failed on its last attempt, its next poll scheduled",
		"entity_health_check_id", args.CheckID, "error", claimErr)
	return claimErr
}

// abandonPoll gives up a failed poll's claim in one transaction, if the poll still holds it live: it clears the claim and
// cancels the wake-up scheduled at its expiry, so the job's retry claims afresh and no wake-up is left over. On the
// job's final attempt it also skips the failed window, recording nothing for it: the check is due at its next
// regular poll, which is scheduled, so no check is left without a wake-up.
func (s *EntityHealthService) abandonPoll(ctx context.Context, poll *entityHealthPoll, finalAttempt bool) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// The claim's live token guards the check: an edit, invalidation or replacement claim cleared or replaced it,
		// and an expired claim is left to the wake-up at its expiry.
		release := tx.EntityHealthCheck.Update().
			Where(ehc.ID(poll.args.CheckID), ehc.ClaimToken(poll.token), ehc.ClaimExpiresAtGT(s.clock.Now())).
			ClearClaimToken().
			ClearClaimExpiresAt()
		nextDue := poll.schedule.NextDue(poll.window.DueAt())
		if finalAttempt {
			release.SetNextDueAt(nextDue)
		}
		released, releaseErr := release.Save(ctx)
		if releaseErr != nil {
			return fmt.Errorf("release health check claim: %w", releaseErr)
		}
		if released == 0 {
			return nil
		}
		if poll.expiryJobID != 0 {
			if cancelErr := s.jobs.Cancel(ctx, poll.expiryJobID); cancelErr != nil {
				return fmt.Errorf("cancel health claim expiry wake-up: %w", cancelErr)
			}
		}
		if !finalAttempt {
			return nil
		}
		_, scheduleErr := s.scheduleWakeUp(ctx, s.nextPoll(poll.args, nextDue))
		return scheduleErr
	})
}

// claimPoll decides under the check's locks whether the wake-up reads. A wake-up for another version or a check
// that no longer polls does nothing. A live claim, which already has its wake-up at expiry, and a check not yet due
// leave the work to that deadline's wake-up; see untilDeadline. A binding found invalid is invalidated. An installation with its most live claims gets a wake-up a minute later,
// leaving the check's due time as it is. Otherwise the poll claims the latest due window, skipping any missed, with
// a wake-up at the claim's expiry.
func (s *EntityHealthService) claimPoll(ctx context.Context, args jobs.RunEntityHealthCheck) (entityHealthClaim, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (entityHealthClaim, error) {
		var none entityHealthClaim
		target, lockErr := s.lockPollTarget(ctx, tx, args, nil, true)
		if lockErr != nil || target == nil || !target.polls(args.Version) {
			return none, lockErr
		}
		now := s.clock.Now()
		check := target.check
		if target.claimLive(now) {
			return s.untilDeadline(args, *check.ClaimExpiresAt, now), nil
		}
		if now.Before(*check.NextDueAt) {
			return s.untilDeadline(args, *check.NextDueAt, now), nil
		}
		reader, invalidation, bindingErr := s.currentBinding(ctx, tx, target)
		if bindingErr != nil {
			return none, bindingErr
		}
		if invalidation != "" {
			return none, s.invalidateCheck(ctx, tx, check, invalidation, now)
		}
		window, due := entityhealth.Schedule{Anchor: *target.profile.ActivatedAt}.LatestWindow(now)
		if !due {
			return none, nil
		}

		countClaims := tx.EntityHealthCheck.Query().
			Where(ehc.IntegrationID(*check.IntegrationID), ehc.ClaimExpiresAtGT(now), ehc.IDNEQ(check.ID))
		liveClaims, countErr := countClaims.Count(ctx)
		if countErr != nil {
			return none, fmt.Errorf("count installation's live health claims: %w", countErr)
		}
		if liveClaims >= entityHealthInstallationClaims {
			retry := args
			retry.WakeAt = now.Add(entityHealthBusyRetry)
			_, scheduleErr := s.scheduleWakeUp(ctx, retry)
			return none, scheduleErr
		}

		token, expiresAt := uuid.New(), now.Add(entityHealthClaimTTL)
		grantClaim := tx.EntityHealthCheck.UpdateOne(check).
			SetClaimToken(token).
			SetClaimExpiresAt(expiresAt)
		if grantErr := grantClaim.Exec(ctx); grantErr != nil {
			return none, fmt.Errorf("claim health check: %w", grantErr)
		}
		expiry := args
		expiry.WakeAt = expiresAt
		expiryJobID, scheduleErr := s.scheduleWakeUp(ctx, expiry)
		if scheduleErr != nil {
			return none, scheduleErr
		}
		poll := &entityHealthPoll{
			args:            args,
			token:           token,
			window:          window,
			schedule:        entityhealth.Schedule{Anchor: *target.profile.ActivatedAt},
			expiryJobID:     expiryJobID,
			subjectEntityID: target.profile.KnowledgeEntityID,
			config:          *check.Config.RequestErrorRatio,
			reader:          reader,
		}
		return entityHealthClaim{poll: poll}, nil
	})
}

// untilDeadline is a wake-up that ran before the check's deadline: its due time or its claim's expiry. River runs
// scheduled jobs by the database's clock, which can be a little ahead of the service's, so a wake-up meant for the
// deadline or later waits for it, since no other wake-up may follow. One meant for earlier, such as a failed poll's
// retry, does nothing: the deadline's own wake-up covers it.
func (s *EntityHealthService) untilDeadline(args jobs.RunEntityHealthCheck, deadline, now time.Time) entityHealthClaim {
	if args.WakeAt.Before(deadline) {
		return entityHealthClaim{}
	}
	return entityHealthClaim{wait: deadline.Sub(now)}
}

// readWindow reads the poll's window in one range read, bounded below the claim's lifetime.
func (s *EntityHealthService) readWindow(ctx context.Context, poll *entityHealthPoll) entityHealthRead {
	params := integrations.WatchBucketReadParams{
		Definition: poll.config.Read,
		Datasource: poll.config.Datasource,
		Start:      poll.window.Start,
		End:        poll.window.End,
	}
	readCtx, cancelRead := context.WithTimeout(ctx, entityHealthReadTimeout)
	defer cancelRead()
	result, readErr := poll.reader.ReadWatchBuckets(readCtx, params)
	if readErr != nil {
		slog.WarnContext(ctx, "entity health read failed",
			"entity_health_check_id", poll.args.CheckID, "error", readErr)
	}
	return entityHealthRead{result: result, readErr: readErr, finishedAt: s.clock.Now()}
}

// commitPoll records the poll's read, then its assessment only while its claim is live and the version, scope and
// binding it read are still current: it releases the claim, advances the check's due time and schedules its next
// poll. A binding found invalid, including an installation that now reads another datasource, is invalidated. A
// result that cannot be accepted is discarded; its read stays recorded.
func (s *EntityHealthService) commitPoll(ctx context.Context, poll *entityHealthPoll, read entityHealthRead) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		target, lockErr := s.lockPollTarget(ctx, tx, poll.args, &poll.config.IntegrationID, false)
		if lockErr != nil || target == nil {
			return lockErr
		}
		var providerReadID *uuid.UUID
		// A read of an installation deleted meanwhile cannot be recorded, and its check was invalidated.
		if read.sent() && target.installationID != nil {
			readID, recordErr := s.recordRead(ctx, tx, poll, read)
			if recordErr != nil {
				return recordErr
			}
			providerReadID = &readID
		}
		now := s.clock.Now()
		if !target.polls(poll.args.Version) || !target.claimedBy(poll.token, now) {
			slog.InfoContext(ctx, "entity health claim lost, result discarded", "entity_health_check_id", poll.args.CheckID)
			return nil
		}
		_, invalidation, bindingErr := s.currentBinding(ctx, tx, target)
		if bindingErr != nil {
			return bindingErr
		}
		if invalidation == "" && errors.Is(read.readErr, integrations.ErrWatchDatasourceChanged) {
			invalidation = schematypes.EntityHealthBindingDatasourceChanged
		}
		if invalidation != "" {
			return s.invalidateCheck(ctx, tx, target.check, invalidation, now)
		}

		check, profile := target.check, target.profile
		assessment, evaluateErr := entityhealth.Evaluate(check.Config, read.reading(poll.window, providerReadID))
		if evaluateErr != nil {
			return fmt.Errorf("evaluate health check: %w", evaluateErr)
		}
		reasons := assessment.Reasons
		if reasons == nil {
			reasons = []schematypes.EntityHealthReason{}
		}
		createAssessment := tx.EntityHealthAssessment.Create().
			SetProfileID(profile.ID).
			SetProfileVersion(profile.Version).
			SetCheckID(check.ID).
			SetSubjectEntityID(profile.KnowledgeEntityID).
			SetEnvironmentID(profile.EnvironmentID).
			SetNillableEnvironmentSegmentID(check.EnvironmentSegmentID).
			SetKind(check.Kind).
			SetConfig(check.Config).
			SetVerdict(assessment.Verdict).
			SetReasons(reasons).
			SetSufficient(assessment.Sufficient).
			SetEvidence(assessment.Evidence).
			SetEvidenceAt(assessment.EvidenceAt).
			SetRecordedAt(now).
			SetValidUntil(assessment.ValidUntil).
			SetNillableProviderReadID(providerReadID)
		if createErr := createAssessment.Exec(ctx); createErr != nil {
			return fmt.Errorf("record health assessment: %w", createErr)
		}

		nextDue := poll.schedule.NextDue(poll.window.DueAt())
		advance := tx.EntityHealthCheck.UpdateOne(check).
			ClearClaimToken().
			ClearClaimExpiresAt().
			SetNextDueAt(nextDue)
		if advanceErr := advance.Exec(ctx); advanceErr != nil {
			return fmt.Errorf("advance health check: %w", advanceErr)
		}
		_, scheduleErr := s.scheduleWakeUp(ctx, s.nextPoll(poll.args, nextDue))
		return scheduleErr
	})
}

// recordRead records the poll's range read as a session-less provider read of the check's subject.
func (s *EntityHealthService) recordRead(ctx context.Context, tx *ent.Client, poll *entityHealthPoll, read entityHealthRead) (uuid.UUID, error) {
	providerRead := requestErrorRatioProviderRead{
		tool: entityHealthReadTool,
		input: entityHealthReadInput{
			ProfileID: poll.args.ProfileID,
			Version:   poll.args.Version,
			CheckID:   poll.args.CheckID,
			Start:     poll.window.Start,
			End:       poll.window.End,
		},
		subjectEntityID: &poll.subjectEntityID,
		integrationID:   poll.config.IntegrationID,
		result:          read.result,
		failed:          read.readErr != nil,
		finishedAt:      read.finishedAt,
	}
	return providerRead.create(ctx, tx)
}

// invalidateCheck records the binding the poll found invalid, revoking the check's claim and leaving it not due
// until a manager verifies and confirms it again. Other checks continue.
func (s *EntityHealthService) invalidateCheck(ctx context.Context, tx *ent.Client, check *ent.EntityHealthCheck, invalidation schematypes.EntityHealthBindingInvalidation, at time.Time) error {
	slog.InfoContext(ctx, "entity health binding invalid", "entity_health_check_id", check.ID, "invalidation", invalidation)
	health := entityHealthLifecycle{tx: tx, at: at}
	return health.invalidate(ctx, invalidation, ehc.ID(check.ID))
}

// nextPoll is the wake-up of the check's poll due at nextDue, scheduled by the running wake-up. A wake-up, such as a
// busy retry, can run at the next poll's own time, so that poll wakes a little later.
func (s *EntityHealthService) nextPoll(running jobs.RunEntityHealthCheck, nextDue time.Time) jobs.RunEntityHealthCheck {
	next := running
	next.WakeAt = nextDue
	if next.WakeAt.Equal(running.WakeAt) {
		next.WakeAt = next.WakeAt.Add(entityHealthWakeUpSpacing)
	}
	return next
}

// scheduleWakeUp inserts the wake-up at its time, in the transaction in ctx, and returns its job's ID; zero when the
// same wake-up was already scheduled. Its time is in UTC, so the same wake-up has the same unique arguments wherever
// its time was loaded.
func (s *EntityHealthService) scheduleWakeUp(ctx context.Context, args jobs.RunEntityHealthCheck) (int64, error) {
	args.WakeAt = args.WakeAt.UTC()
	inserted, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: args.WakeAt})
	if insertErr != nil {
		return 0, fmt.Errorf("insert run entity health check job: %w", insertErr)
	}
	if inserted.UniqueSkippedAsDuplicate || inserted.Job == nil {
		return 0, nil
	}
	return inserted.Job.ID, nil
}

// entityHealthPollTarget is a check, its profile and environment, locked for a poll's decision.
type entityHealthPollTarget struct {
	profile     *ent.EntityHealthProfile
	check       *ent.EntityHealthCheck
	environment *ent.Environment
	// installationID is the installation share-locked with them; nil when it no longer exists.
	installationID *uuid.UUID
}

// lockPollTarget locks what a poll decides on, in the order every health writer takes it: the profile's entity and
// environment, an installation, the tenant's health key when tenantKey, then the profile and the check. The entity
// and environment locks hold off merges and environment and segment changes, and the installation lock holds off
// its reconfiguration and deletion. The installation is the one read, or the check's own when read is nil. It
// returns nil for a check that does not exist.
func (s *EntityHealthService) lockPollTarget(ctx context.Context, tx *ent.Client, args jobs.RunEntityHealthCheck, read *uuid.UUID, tenantKey bool) (*entityHealthPollTarget, error) {
	queryCheck := tx.EntityHealthCheck.Query().
		Where(ehc.ID(args.CheckID), ehc.ProfileID(args.ProfileID)).
		WithProfile()
	unlocked, queryErr := queryCheck.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("get health check: %w", queryErr)
	}
	profile := unlocked.Edges.Profile
	if _, lockErr := ent.ResolveKnowledgeEntityID(ctx, tx, profile.KnowledgeEntityID); lockErr != nil {
		return nil, fmt.Errorf("lock health profile entity: %w", lockErr)
	}
	lockEnvironment := tx.Environment.Query().
		Where(environment.ID(profile.EnvironmentID)).
		ForShare()
	env, envErr := lockEnvironment.Only(ctx)
	if envErr != nil {
		return nil, fmt.Errorf("lock health profile environment: %w", envErr)
	}
	target := &entityHealthPollTarget{environment: env}
	if read == nil {
		read = unlocked.IntegrationID
	}
	if read != nil {
		lockInstallation := tx.Integration.Query().
			Where(integration.ID(*read)).
			ForShare()
		found, lockErr := lockInstallation.IDs(ctx)
		if lockErr != nil {
			return nil, fmt.Errorf("lock health check installation: %w", lockErr)
		}
		if len(found) == 1 {
			target.installationID = read
		}
	}
	if tenantKey {
		if lockErr := s.db.AcquireTxLocks(ctx, entityHealthTenantLockNamespace, "tenant"); lockErr != nil {
			return nil, fmt.Errorf("lock tenant health claims: %w", lockErr)
		}
	}
	lockProfile := tx.EntityHealthProfile.Query().
		Where(ehp.ID(profile.ID)).
		ForUpdate()
	lockedProfile, profileErr := lockProfile.Only(ctx)
	if profileErr != nil {
		return nil, fmt.Errorf("lock health profile: %w", profileErr)
	}
	lockCheck := tx.EntityHealthCheck.Query().
		Where(ehc.ID(unlocked.ID)).
		ForUpdate()
	lockedCheck, checkErr := lockCheck.Only(ctx)
	if checkErr != nil {
		return nil, fmt.Errorf("lock health check: %w", checkErr)
	}
	target.profile, target.check = lockedProfile, lockedCheck
	return target, nil
}

// bound reports whether the check still reads the installation locked with it.
func (t *entityHealthPollTarget) bound() bool {
	return t.installationID != nil && t.check.IntegrationID != nil && *t.installationID == *t.check.IntegrationID
}

// polls reports whether the check still polls at the version: its profile enabled at that version in a watched,
// active environment, with the check kept, its binding valid and its next poll scheduled.
func (t *entityHealthPollTarget) polls(version int) bool {
	profile, check := t.profile, t.check
	return profile.Version == version &&
		profile.Enabled &&
		profile.RetiredAt == nil &&
		profile.ActivatedAt != nil &&
		t.environment.WatchMode == environment.WatchModeWatched &&
		t.environment.ArchivedAt == nil &&
		check.RemovedAt == nil &&
		check.InvalidatedAt == nil &&
		check.IntegrationID != nil &&
		check.NextDueAt != nil &&
		check.Config.RequestErrorRatio != nil
}

// claimLive reports whether the check has an unexpired claim at now.
func (t *entityHealthPollTarget) claimLive(now time.Time) bool {
	return t.check.ClaimExpiresAt != nil && now.Before(*t.check.ClaimExpiresAt)
}

// claimedBy reports whether the token is the check's live claim at now.
func (t *entityHealthPollTarget) claimedBy(token uuid.UUID, now time.Time) bool {
	return t.check.ClaimToken != nil && *t.check.ClaimToken == token && t.claimLive(now)
}

// currentBinding checks the locked check's binding without a provider call. It returns the installation's reader
// for a valid binding, or why the binding is now invalid: a segment no longer active in the profile's environment,
// an installation removed, or one that can no longer read the datasource the binding was verified against.
func (s *EntityHealthService) currentBinding(ctx context.Context, tx *ent.Client, target *entityHealthPollTarget) (integrations.WatchMetricReader, schematypes.EntityHealthBindingInvalidation, error) {
	check := target.check
	if segmentID := check.EnvironmentSegmentID; segmentID != nil {
		active, segmentErr := tx.EnvironmentSegment.Query().
			Where(
				envsegment.ID(*segmentID),
				envsegment.EnvironmentID(target.profile.EnvironmentID),
				envsegment.ArchivedAtIsNil(),
			).
			Exist(ctx)
		if segmentErr != nil {
			return nil, "", fmt.Errorf("query health check segment: %w", segmentErr)
		}
		if !active {
			return nil, schematypes.EntityHealthBindingSegmentArchived, nil
		}
	}
	if !target.bound() {
		return nil, schematypes.EntityHealthBindingIntegrationRemoved, nil
	}
	reader, lookupErr := integrations.LookupInstallationAs[integrations.WatchMetricReader](ctx, s.reads.integrations, *check.IntegrationID)
	switch {
	// An installation whose integration is no longer available reads none, as reconfiguring it decides.
	case errors.Is(lookupErr, integrations.ErrUnknownIntegration):
		return nil, schematypes.EntityHealthBindingDatasourceChanged, nil
	case errors.Is(lookupErr, errs.ErrNotFound):
		return nil, schematypes.EntityHealthBindingIntegrationRemoved, nil
	case errors.Is(lookupErr, integrations.ErrCapabilityNotSupported):
		return nil, schematypes.EntityHealthBindingDatasourceChanged, nil
	case lookupErr != nil:
		return nil, "", fmt.Errorf("get health check installation: %w", lookupErr)
	}
	// An installation that cannot say which datasource it reads reads none.
	if datasource, datasourceErr := reader.WatchDatasource(); datasourceErr != nil || datasource != check.Config.RequestErrorRatio.Datasource {
		return nil, schematypes.EntityHealthBindingDatasourceChanged, nil
	}
	return reader, "", nil
}
