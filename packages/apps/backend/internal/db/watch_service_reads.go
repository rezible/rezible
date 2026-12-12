package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/watches"
)

const (
	// watchReadTimeout bounds one range read: its request query, then its error query.
	watchReadTimeout = 2 * integrations.TelemetryReadTimeout
	// watchReadClaimTTL is how long a read claim stays live once issued or renewed: one bounded read, then time to
	// reconcile and commit it.
	watchReadClaimTTL = watchReadTimeout + time.Minute
	// watchRetryAllowance is how long after a check job's first retryable failure its retry hold lasts: River's
	// backoffs before the job's remaining attempts, which are seconds, and the claims those attempts read under.
	watchRetryAllowance = 5 * time.Minute
	// watchClaimCleanupTimeout bounds releasing the claim of a check that failed, which runs even once the check's
	// context is done.
	watchClaimCleanupTimeout = 10 * time.Second
)

// watchReadClaim is a claim issued to one owner of a watch's check.
type watchReadClaim struct {
	watchID uuid.UUID
	id      uuid.UUID
	owner   rez.WatchCheckOwner
}

// reconcileReadState applies what time has decided about the locked watch's claim and retry hold, the same way for
// every caller: an expired claim charges its whole outstanding reservation, since a crashed owner leaves no evidence
// of the queries it dispatched, and is cleared; then a retry hold whose cutoff has passed with no claim live is
// settled. A claim that expired keeps its job ID while its retry hold remains. definition is the watch's, locked at
// least for share, nil for a standalone watch.
func (s *WatchService) reconcileReadState(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) (*ent.Watch, error) {
	if watch.ReadClaimID != nil && !now.Before(*watch.ReadClaimExpiresAt) {
		expire := tx.Watch.UpdateOne(watch).
			AddReadsConsumed(watch.ReadsReserved).
			SetReadsReserved(0).
			ClearReadClaimID().
			ClearReadClaimExpiresAt()
		if watch.RetryUntil == nil {
			expire.ClearReadJobID()
		}
		expired, expireErr := expire.Save(ctx)
		if expireErr != nil {
			return nil, fmt.Errorf("expire watch read claim: %w", expireErr)
		}
		watch = expired
	}
	if watch.ReadClaimID == nil && watch.RetryUntil != nil && !now.Before(*watch.RetryUntil) {
		return s.settleRetryHold(ctx, tx, watch, definition, now)
	}
	return watch, nil
}

// settleRetryHold clears the watch's retry hold, whose cutoff has passed, and reassesses and schedules the watch from
// its recorded results. The watch keeps the hold's job ID until another owner claims it, so no retry of that job
// starts after the cutoff.
func (s *WatchService) settleRetryHold(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) (*ent.Watch, error) {
	clearHold := tx.Watch.UpdateOne(watch).
		ClearRetryUntil()
	cleared, clearErr := clearHold.Save(ctx)
	if clearErr != nil {
		return nil, fmt.Errorf("clear watch retry hold: %w", clearErr)
	}
	results, resultsErr := s.recordedResults(ctx, tx, cleared.ID)
	if resultsErr != nil {
		return nil, resultsErr
	}
	assessed, assessErr := s.assess(ctx, tx, cleared, definition, results, nil, now)
	if assessErr != nil {
		return nil, assessErr
	}
	if scheduleErr := s.scheduleNext(ctx, assessed, results); scheduleErr != nil {
		return nil, scheduleErr
	}
	return assessed, nil
}

// readBlocked is whether the watch, reconciled, refuses owner its reads: while another owner holds a live claim,
// including another attempt of the same job, or another job holds a retry hold, and to the job whose retry hold was
// settled at its cutoff, which is the job ID a watch keeps with neither.
func (s *WatchService) readBlocked(watch *ent.Watch, owner rez.WatchCheckOwner) bool {
	switch {
	case watch.ReadClaimID != nil:
		return true
	case watch.RetryUntil != nil:
		return owner.JobID == nil || *owner.JobID != *watch.ReadJobID
	case watch.ReadJobID != nil:
		return owner.JobID != nil && *owner.JobID == *watch.ReadJobID
	}
	return false
}

// acquireReadClaim issues a fresh claim on the locked, reconciled and unblocked watch to owner, keeping any retry
// cutoff.
func (s *WatchService) acquireReadClaim(ctx context.Context, tx *ent.Client, watch *ent.Watch, owner rez.WatchCheckOwner, now time.Time) (*watchReadClaim, error) {
	claim := &watchReadClaim{watchID: watch.ID, id: uuid.New(), owner: owner}
	acquire := tx.Watch.UpdateOne(watch).
		SetReadClaimID(claim.id).
		SetNillableReadJobID(owner.JobID)
	if owner.JobID == nil {
		acquire.ClearReadJobID()
	}
	if renewErr := s.renewReadClaim(ctx, acquire, claim, now); renewErr != nil {
		return nil, renewErr
	}
	return claim, nil
}

// renewReadClaim saves update with the claim live for watchReadClaimTTL from now, and schedules the check that
// expires it then. A check scheduled for an earlier expiry no longer matches.
func (s *WatchService) renewReadClaim(ctx context.Context, update *ent.WatchUpdateOne, claim *watchReadClaim, now time.Time) error {
	// Stored times keep microseconds, and the expiry check finds the claim by its exact expiry.
	expiresAt := now.Add(watchReadClaimTTL).Truncate(time.Microsecond)
	if saveErr := update.SetReadClaimExpiresAt(expiresAt).Exec(ctx); saveErr != nil {
		return fmt.Errorf("save watch read claim: %w", saveErr)
	}
	args := jobs.ExpireWatchReadClaim{WatchID: claim.watchID, ClaimID: claim.id, ExpiresAt: expiresAt}
	if _, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: expiresAt}); insertErr != nil {
		return fmt.Errorf("insert expire watch read claim job: %w", insertErr)
	}
	return nil
}

// withReadClaim runs fn on the watch, locked as lockWatch locks it, while claim is its live claim, and reports
// whether it was. A claim replaced or released authorizes nothing. A claim that has expired is reconciled instead,
// as its expiry check would, and the reconciliation commits.
func (s *WatchService) withReadClaim(ctx context.Context, claim *watchReadClaim, fn func(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) error) (bool, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (bool, error) {
		watch, definition, lockErr := s.lockWatch(ctx, tx, claim.watchID)
		if lockErr != nil || watch == nil {
			return false, lockErr
		}
		if watch.ReadClaimID == nil || *watch.ReadClaimID != claim.id {
			return false, nil
		}
		now := s.clock.Now()
		if !now.Before(*watch.ReadClaimExpiresAt) {
			_, reconcileErr := s.reconcileReadState(ctx, tx, watch, definition, now)
			return false, reconcileErr
		}
		return true, fn(ctx, tx, watch, definition, now)
	})
}

// watchReservation is what asking to reserve a read's queries decided.
type watchReservation int

const (
	// reservationLost is a claim no longer held: the read is not sent and what was read is discarded.
	reservationLost watchReservation = iota
	// reservationCutoff is a retry hold whose cutoff has passed: no further phase starts, and what was read
	// commits.
	reservationCutoff
	// reservationRefused is a read that would pass the read limit, sent without a query.
	reservationRefused
	reservationGranted
)

// reserveRead reserves the queries one range read can send, within the read limit counting the queries charged and
// those reserved, and renews the claim for the read. No read starts once the watch's retry cutoff has passed.
func (s *WatchService) reserveRead(ctx context.Context, claim *watchReadClaim, maxReads int) (watchReservation, error) {
	reservation := reservationLost
	_, reserveErr := s.withReadClaim(ctx, claim, func(ctx context.Context, tx *ent.Client, watch *ent.Watch, _ *ent.AutoWatchDefinition, now time.Time) error {
		switch {
		case watch.RetryUntil != nil && !now.Before(*watch.RetryUntil):
			reservation = reservationCutoff
			return nil
		case watch.ReadsConsumed+watch.ReadsReserved+watches.ReadsPerBucket > maxReads:
			reservation = reservationRefused
			return nil
		}
		reservation = reservationGranted
		reserve := tx.Watch.UpdateOne(watch).
			AddReadsReserved(watches.ReadsPerBucket)
		return s.renewReadClaim(ctx, reserve, claim, now)
	})
	return reservation, reserveErr
}

// reconcileRead charges a reserved read the queries it sent and releases the rest of its reservation. It reports
// whether the claim was still held; when it was not, the claim's expiry or a stop charged the whole reservation
// instead. A read that failed retryably at failedAt holds the watch for the claim's job, keeping any earlier cutoff,
// and releases the claim.
func (s *WatchService) reconcileRead(ctx context.Context, claim *watchReadClaim, sent int, failedAt *time.Time) (bool, error) {
	return s.withReadClaim(ctx, claim, func(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) error {
		reconcile := tx.Watch.UpdateOne(watch).
			AddReadsConsumed(sent).
			AddReadsReserved(-watches.ReadsPerBucket)
		if failedAt == nil {
			return reconcile.Exec(ctx)
		}
		reconciled, reconcileErr := reconcile.Save(ctx)
		if reconcileErr != nil {
			return reconcileErr
		}
		held, holdErr := s.holdRetry(ctx, tx, reconciled, s.retryCutoff(reconciled, *failedAt))
		if holdErr != nil {
			return holdErr
		}
		_, releaseErr := s.releaseReadClaim(ctx, tx, held, definition, now)
		return releaseErr
	})
}

// retryCutoff is the end of the retry hold of a watch whose read first failed retryably at failedAt: the earlier of
// the watch's end and the failure plus the retry allowance.
func (s *WatchService) retryCutoff(watch *ent.Watch, failedAt time.Time) time.Time {
	cutoff := failedAt.Add(watchRetryAllowance)
	if watch.EndsAt != nil && watch.EndsAt.Before(cutoff) {
		return *watch.EndsAt
	}
	return cutoff
}

// abandonReadClaim releases the claim of a check that failed before committing, so the job's retry can acquire one
// at once. A reservation not yet reconciled is charged in full, since its read may have been sent.
func (s *WatchService) abandonReadClaim(ctx context.Context, claim *watchReadClaim) error {
	_, abandonErr := s.withReadClaim(ctx, claim, func(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) error {
		abandon := tx.Watch.UpdateOne(watch).
			AddReadsConsumed(watch.ReadsReserved).
			SetReadsReserved(0)
		abandoned, abandonErr := abandon.Save(ctx)
		if abandonErr != nil {
			return abandonErr
		}
		_, releaseErr := s.releaseReadClaim(ctx, tx, abandoned, definition, now)
		return releaseErr
	})
	return abandonErr
}

// stopReads makes the stop of the locked watch end its reads: it charges the claim's outstanding reservation in
// full and clears the claim and any retry hold, so a late worker can neither read further nor commit.
func (s *WatchService) stopReads(update *ent.WatchUpdateOne, watch *ent.Watch) {
	update.AddReadsConsumed(watch.ReadsReserved).
		SetReadsReserved(0).
		ClearReadClaimID().
		ClearReadClaimExpiresAt().
		ClearReadJobID().
		ClearRetryUntil()
}

// releaseReadClaim clears the locked watch's claim, which has nothing reserved, keeping a retry hold and its job.
// A hold whose cutoff has passed is settled now that no read is in flight.
func (s *WatchService) releaseReadClaim(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) (*ent.Watch, error) {
	release := tx.Watch.UpdateOne(watch).
		ClearReadClaimID().
		ClearReadClaimExpiresAt()
	if watch.RetryUntil == nil {
		release.ClearReadJobID()
	}
	released, releaseErr := release.Save(ctx)
	if releaseErr != nil {
		return nil, fmt.Errorf("release watch read claim: %w", releaseErr)
	}
	return s.reconcileReadState(ctx, tx, released, definition, now)
}

// holdRetry reserves the locked watch, whose live claim belongs to a River job, for that job until retryUntil after
// its first retryable failure, and schedules the hold's settlement at the cutoff. A hold already set keeps its
// cutoff, which is never recomputed.
func (s *WatchService) holdRetry(ctx context.Context, tx *ent.Client, watch *ent.Watch, retryUntil time.Time) (*ent.Watch, error) {
	if watch.RetryUntil != nil {
		return watch, nil
	}
	if watch.ReadJobID == nil {
		return nil, fmt.Errorf("watch %s has no job to hold its retry for", watch.ID)
	}
	retryUntil = retryUntil.Truncate(time.Microsecond)
	hold := tx.Watch.UpdateOne(watch).
		SetRetryUntil(retryUntil)
	held, holdErr := hold.Save(ctx)
	if holdErr != nil {
		return nil, fmt.Errorf("hold watch retry: %w", holdErr)
	}
	args := jobs.SettleWatchRetryHold{WatchID: watch.ID, JobID: *watch.ReadJobID, RetryUntil: retryUntil}
	if _, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: retryUntil}); insertErr != nil {
		return nil, fmt.Errorf("insert settle watch retry hold job: %w", insertErr)
	}
	return held, nil
}

// expireReadClaim reconciles the claim the check was scheduled for, once it has expired. A check for a claim
// released, replaced or renewed since does nothing. It reconciles only watch state and never starts a check.
func (s *WatchService) expireReadClaim(ctx context.Context, args jobs.ExpireWatchReadClaim) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		watch, definition, lockErr := s.lockWatch(ctx, tx, args.WatchID)
		if lockErr != nil || watch == nil {
			return lockErr
		}
		current := watch.ReadClaimID != nil && *watch.ReadClaimID == args.ClaimID &&
			watch.ReadClaimExpiresAt.Equal(args.ExpiresAt)
		if !current {
			return nil
		}
		now := s.clock.Now()
		if now.Before(args.ExpiresAt) {
			return fmt.Errorf("watch %s read claim expires at %s", watch.ID, args.ExpiresAt)
		}
		_, reconcileErr := s.reconcileReadState(ctx, tx, watch, definition, now)
		return reconcileErr
	})
}

// settleRetryHoldAtCutoff settles the retry hold the wake-up was scheduled for, by the rule acquisition applies,
// unless a claim is live, whose completion or expiry settles it. A wake-up for a hold cleared or replaced since does
// nothing.
func (s *WatchService) settleRetryHoldAtCutoff(ctx context.Context, args jobs.SettleWatchRetryHold) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		watch, definition, lockErr := s.lockWatch(ctx, tx, args.WatchID)
		if lockErr != nil || watch == nil {
			return lockErr
		}
		current := watch.RetryUntil != nil && watch.RetryUntil.Equal(args.RetryUntil) &&
			watch.ReadJobID != nil && *watch.ReadJobID == args.JobID
		if !current {
			return nil
		}
		now := s.clock.Now()
		if now.Before(args.RetryUntil) {
			return fmt.Errorf("watch %s retry hold lasts until %s", watch.ID, args.RetryUntil)
		}
		_, reconcileErr := s.reconcileReadState(ctx, tx, watch, definition, now)
		return reconcileErr
	})
}

// watchCheckPlan is a check's claim on the watch, the watch as planned, and the results recorded then with those
// read since, in the order read.
type watchCheckPlan struct {
	claim     *watchReadClaim
	watch     *ent.Watch
	plannedAt time.Time
	progress  *watchProgress
	results   []*ent.WatchCheckResult
	reads     []*runRead
}

func (s *WatchService) RunWatchChecks(ctx context.Context, watchID uuid.UUID, owner rez.WatchCheckOwner) error {
	plan, planErr := s.planWatchCheck(ctx, watchID, owner)
	if planErr != nil || plan == nil {
		return planErr
	}
	completed, checkErr := s.readPlannedRuns(ctx, plan)
	if checkErr == nil && completed {
		checkErr = s.commitWatchCheck(ctx, plan)
	}
	if checkErr != nil {
		// A claim the failure left live would refuse the job's retry until it expired. The release runs, bounded,
		// even when the failure was the check's context ending, with the check's execution identity.
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), watchClaimCleanupTimeout)
		abandonErr := s.abandonReadClaim(cleanupCtx, plan.claim)
		cancelCleanup()
		if abandonErr != nil {
			return errors.Join(checkErr, fmt.Errorf("release watch read claim: %w", abandonErr))
		}
	}
	return checkErr
}

// planWatchCheck decides under the watch's lock what the check does, and claims the watch only when it reads. A
// check finds nothing to do for a missing watch, while another owner's live claim or retry hold covers it, or for a
// job whose retry hold its cutoff settled, including when this check settled it. Before
// its start, it schedules the check for its first bucket; once it has ended, or when nothing is due to read, it
// reassesses from the results recorded and schedules the next check.
func (s *WatchService) planWatchCheck(ctx context.Context, watchID uuid.UUID, owner rez.WatchCheckOwner) (*watchCheckPlan, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*watchCheckPlan, error) {
		watch, definition, lockErr := s.lockWatch(ctx, tx, watchID)
		if lockErr != nil || watch == nil {
			return nil, lockErr
		}
		now := s.clock.Now()
		watch, reconcileErr := s.reconcileReadState(ctx, tx, watch, definition, now)
		if reconcileErr != nil {
			return nil, reconcileErr
		}
		if s.readBlocked(watch, owner) {
			slog.DebugContext(ctx, "watch check left to the watch's read owner", "watch_id", watch.ID)
			return nil, nil
		}
		results, resultsErr := s.recordedResults(ctx, tx, watch.ID)
		if resultsErr != nil {
			return nil, resultsErr
		}
		ended := watches.Ended(watch.EndsAt, now)
		if now.Before(watch.StartsAt) && !ended {
			return nil, s.scheduleNext(ctx, watch, results)
		}
		progress := newWatchProgress(watch, results)
		if ended || !progress.readsDue(now) {
			// What the assessment left pending is settled from the results recorded, without a read, and the
			// check completes any retry hold of its own.
			if watch.RetryUntil != nil {
				cleared, clearErr := s.releaseRetryHold(ctx, tx, watch)
				if clearErr != nil {
					return nil, clearErr
				}
				watch = cleared
			}
			assessed, assessErr := s.assess(ctx, tx, watch, definition, results, nil, now)
			if assessErr != nil {
				return nil, assessErr
			}
			return nil, s.scheduleNext(ctx, assessed, results)
		}
		claim, claimErr := s.acquireReadClaim(ctx, tx, watch, owner, now)
		if claimErr != nil {
			return nil, claimErr
		}
		return &watchCheckPlan{claim: claim, watch: watch, plannedAt: now, progress: progress, results: results}, nil
	})
}

// releaseRetryHold clears the locked watch's retry hold once the check it protects has completed.
func (s *WatchService) releaseRetryHold(ctx context.Context, tx *ent.Client, watch *ent.Watch) (*ent.Watch, error) {
	clearHold := tx.Watch.UpdateOne(watch).
		ClearRetryUntil()
	if watch.ReadClaimID == nil {
		clearHold.ClearReadJobID()
	}
	cleared, clearErr := clearHold.Save(ctx)
	if clearErr != nil {
		return nil, fmt.Errorf("clear watch retry hold: %w", clearErr)
	}
	return cleared, nil
}

// readsDue is whether any bucket is due to read at now.
func (p *watchProgress) readsDue(now time.Time) bool {
	return len(p.baselineDue(now)) > 0 || len(p.evalDue(now)) > 0 || len(p.recoveryDue(now)) > 0
}

// readPlannedRuns reads each phase's due buckets as planned, outside any transaction, buffering what each read
// returned. It reports false when the claim was lost, and the results read are discarded. A transient read failure
// before the owner's final attempt is returned once the queries it sent are charged and the claim released.
func (s *WatchService) readPlannedRuns(ctx context.Context, plan *watchCheckPlan) (bool, error) {
	for _, phase := range []wcr.Phase{wcr.PhaseBaseline, wcr.PhaseEvaluation, wcr.PhaseRecovery} {
		// A read already started may finish after the end or the retry cutoff, but none starts at or after them.
		now := s.clock.Now()
		if watches.Ended(plan.watch.EndsAt, now) || (plan.watch.RetryUntil != nil && !now.Before(*plan.watch.RetryUntil)) {
			break
		}
		var due []time.Time
		switch phase {
		case wcr.PhaseBaseline:
			due = plan.progress.baselineDue(plan.plannedAt)
		case wcr.PhaseEvaluation:
			due = plan.progress.evalDue(plan.plannedAt)
		default:
			due = plan.progress.recoveryDue(plan.plannedAt)
		}
		if len(due) == 0 {
			continue
		}
		run := bucketRun{watch: plan.watch, phase: phase, starts: due}
		read, reservation, readErr := s.readRun(ctx, plan.claim, run)
		if readErr != nil {
			return false, readErr
		}
		if reservation == reservationLost {
			slog.InfoContext(ctx, "watch read claim lost, results discarded", "watch_id", plan.watch.ID, "phase", phase)
			return false, nil
		}
		if reservation == reservationCutoff {
			break
		}
		plan.reads = append(plan.reads, read)
		for _, result := range read.results {
			plan.progress.recorded[phase][result.BucketStart.Unix()] = result
		}
		plan.results = append(plan.results, read.results...)
		// A delayed run whose evaluation results first confirm the regression reads the recovery buckets already
		// due before a passed deadline settles it.
		if phase == wcr.PhaseEvaluation && plan.progress.recoveryDeadline == nil {
			slices.SortFunc(plan.results, watches.CompareResults)
			confirmation, confirmErr := s.assessment(plan.watch, plan.results, plan.plannedAt)
			if confirmErr != nil {
				return false, confirmErr
			}
			if confirmation.ConfirmedAt != nil {
				plan.progress.watchRecovery(*confirmation.ConfirmedAt)
			}
		}
	}
	return true, nil
}

// commitWatchCheck records the plan's reads with their evidence, reassesses the watch, schedules the next check and
// releases the claim and any retry hold, under fresh locks, only while the claim is live. A stop during the reads
// cleared the claim, so they are discarded. A timing correction committed during them discards them too: their
// queries stay charged, the claim is released and the error returned, so the job's retry plans again.
func (s *WatchService) commitWatchCheck(ctx context.Context, plan *watchCheckPlan) error {
	stale := false
	held, commitErr := s.withReadClaim(ctx, plan.claim, func(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) error {
		if !s.samePlannedInputs(plan.watch, watch) {
			stale = true
			_, releaseErr := s.releaseReadClaim(ctx, tx, watch, definition, now)
			return releaseErr
		}
		var firstReadAt *time.Time
		var reads []*ent.WatchCheckResult
		for _, read := range plan.reads {
			if read.result != nil {
				readID, recordErr := s.recordProviderRead(ctx, tx, read.run, read.integrationID, read.result, read.readErr, read.finishedAt)
				if recordErr != nil {
					return recordErr
				}
				for _, result := range read.results {
					result.ProviderReadID = &readID
				}
			}
			if read.succeeded() && firstReadAt == nil && watch.FirstReadAt == nil {
				firstReadAt = &read.finishedAt
			}
			reads = append(reads, read.results...)
		}
		if saveErr := s.saveResults(ctx, tx, reads); saveErr != nil {
			return saveErr
		}
		results, resultsErr := s.recordedResults(ctx, tx, watch.ID)
		if resultsErr != nil {
			return resultsErr
		}
		// The assessment is made as of the end of the reads, which may have crossed the watch's end. Without a
		// read it settles what a passed deadline or end decides.
		assessed, assessErr := s.assess(ctx, tx, watch, definition, results, firstReadAt, now)
		if assessErr != nil {
			return assessErr
		}
		if assessed.RetryUntil != nil {
			cleared, clearErr := s.releaseRetryHold(ctx, tx, assessed)
			if clearErr != nil {
				return clearErr
			}
			assessed = cleared
		}
		released, releaseErr := s.releaseReadClaim(ctx, tx, assessed, definition, now)
		if releaseErr != nil {
			return releaseErr
		}
		return s.scheduleNext(ctx, released, results)
	})
	switch {
	case commitErr != nil:
		return commitErr
	case !held:
		slog.InfoContext(ctx, "watch read claim lost, results discarded", "watch_id", plan.watch.ID)
		return nil
	case stale:
		return fmt.Errorf("watch %s changed during its check; its reads were discarded", plan.watch.ID)
	}
	return nil
}

// samePlannedInputs is whether the locked watch still has the end, windows and assessment its check planned from.
func (s *WatchService) samePlannedInputs(planned, current *ent.Watch) bool {
	sameEnd := (planned.EndsAt == nil) == (current.EndsAt == nil) &&
		(planned.EndsAt == nil || planned.EndsAt.Equal(*current.EndsAt))
	return sameEnd &&
		planned.EvalEnd.Equal(current.EvalEnd) &&
		planned.EvalEndProvisional == current.EvalEndProvisional &&
		planned.AssessmentRevision == current.AssessmentRevision
}

// bucketRun is one phase's due buckets, read together.
type bucketRun struct {
	watch  *ent.Watch
	phase  wcr.Phase
	starts []time.Time
}

func (r bucketRun) end() time.Time {
	return r.starts[len(r.starts)-1].Add(watches.BucketSize)
}

// runRead is what reading a run returned, buffered until it is committed: the provider's result and error, when the
// read was sent, and the run's results.
type runRead struct {
	run           bucketRun
	integrationID uuid.UUID
	result        *integrations.WatchBucketReadResult
	readErr       error
	// finishedAt is when the provider read returned, recorded with it.
	finishedAt time.Time
	results    []*ent.WatchCheckResult
}

func (r *runRead) succeeded() bool {
	return r.result != nil && r.readErr == nil
}

// readRun runs the watch's check over the run's buckets under the claim, reporting what its reservation decided. A
// run the watch was never eligible to read needs no reservation, and reports it granted. The only kind of check is
// a provider read of the error ratio.
func (s *WatchService) readRun(ctx context.Context, claim *watchReadClaim, run bucketRun) (*runRead, watchReservation, error) {
	check := run.watch.Check
	switch check.Kind {
	case schematypes.WatchCheckProviderRead:
		switch check.ProviderRead.Read {
		case schematypes.WatchReadErrorRatio:
			return s.readErrorRatio(ctx, claim, run, *check.ProviderRead)
		}
	}
	return nil, reservationLost, fmt.Errorf("watch %s has a check this version cannot run", run.watch.ID)
}

// readErrorRatio reads the run's buckets in one range read, unless the watch could not read when it was created, the
// read would pass its read limit or its installation is gone, none of which is charged. The read reserves its
// queries first and is charged those it sent once it returns. A failed read, other than for a changed datasource,
// is returned as an error before the owner's final attempt, holding the watch for the job's retry, which reads the
// same buckets.
func (s *WatchService) readErrorRatio(ctx context.Context, claim *watchReadClaim, run bucketRun, check schematypes.WatchProviderReadCheck) (*runRead, watchReservation, error) {
	if eligibility := rez.WatchReadEligibility(check.ReadEligibility); eligibility != rez.WatchReadEligible {
		return run.failed(schematypes.WatchCheckReason(eligibility)), reservationGranted, nil
	}
	reservation, reserveErr := s.reserveRead(ctx, claim, check.Thresholds.MaxReads)
	switch {
	case reserveErr != nil:
		return nil, reservationLost, reserveErr
	case reservation == reservationRefused:
		return run.failed(schematypes.WatchReasonReadLimit), reservation, nil
	case reservation != reservationGranted:
		return nil, reservation, nil
	}
	reader, lookupErr := integrations.LookupInstallationAs[integrations.WatchMetricReader](ctx, s.integrations, check.IntegrationID)
	if lookupErr != nil {
		held, releaseErr := s.reconcileRead(ctx, claim, 0, nil)
		if releaseErr != nil || !held {
			return nil, reservationLost, releaseErr
		}
		reason := schematypes.WatchCheckReason(rez.WatchReadInstallationUnavailable)
		if errors.Is(lookupErr, errs.ErrNotFound) {
			reason = schematypes.WatchCheckReason(rez.WatchReadIntegrationRemoved)
		}
		return run.failed(reason), reservation, nil
	}

	params := integrations.WatchBucketReadParams{
		Definition: *check.ErrorRatio,
		Datasource: check.Datasource,
		Start:      run.starts[0],
		End:        run.end(),
	}
	readCtx, cancelRead := context.WithTimeout(ctx, watchReadTimeout)
	result, readErr := reader.ReadWatchBuckets(readCtx, params)
	cancelRead()
	finishedAt := s.clock.Now()
	sent := 0
	if result != nil {
		sent = watchReadRecord{Requests: result.RequestRead, Errors: result.ErrorRead}.queries()
	}
	transient := readErr != nil && !errors.Is(readErr, integrations.ErrWatchDatasourceChanged)
	if transient && !claim.owner.FinalAttempt() {
		_, reconcileErr := s.reconcileRead(ctx, claim, sent, &finishedAt)
		if reconcileErr != nil {
			return nil, reservationLost, errors.Join(fmt.Errorf("read watch buckets: %w", readErr), reconcileErr)
		}
		return nil, reservationLost, fmt.Errorf("read watch buckets: %w", readErr)
	}
	held, reconcileErr := s.reconcileRead(ctx, claim, sent, nil)
	if reconcileErr != nil || !held {
		return nil, reservationLost, reconcileErr
	}
	if readErr != nil {
		slog.WarnContext(ctx, "watch read failed",
			"watch_id", run.watch.ID, "phase", run.phase, "error", readErr)
	}
	if result == nil {
		reason := schematypes.WatchCheckReason(integrations.WatchReadUnavailable)
		if errors.Is(readErr, integrations.ErrWatchDatasourceChanged) {
			reason = schematypes.WatchReasonDatasourceChanged
		}
		return run.failed(reason), reservation, nil
	}

	read := &runRead{run: run, integrationID: check.IntegrationID, result: result, readErr: readErr, finishedAt: finishedAt}
	if readErr != nil {
		reason := schematypes.WatchCheckReason(result.FailureReason)
		if reason == "" {
			reason = schematypes.WatchCheckReason(integrations.WatchReadUnavailable)
		}
		read.results = run.results(nil, reason)
		return read, reservation, nil
	}
	counts := make(map[int64]integrations.WatchBucketCounts, len(result.Buckets))
	for _, bucket := range result.Buckets {
		counts[bucket.Start.Unix()] = bucket
	}
	read.results = run.results(counts, schematypes.WatchCheckReason(integrations.WatchReadUnavailable))
	return read, reservation, nil
}

// failed is the run with every bucket failed for the reason, without a provider read.
func (r bucketRun) failed(reason schematypes.WatchCheckReason) *runRead {
	return &runRead{run: r, results: r.results(nil, reason)}
}

// results are the run's results, not yet recorded: the counts read for each bucket, no signal for a bucket the
// request query returned no series for, or failed for the reason when a bucket has no counts.
func (r bucketRun) results(counts map[int64]integrations.WatchBucketCounts, reason schematypes.WatchCheckReason) []*ent.WatchCheckResult {
	results := make([]*ent.WatchCheckResult, 0, len(r.starts))
	for _, start := range r.starts {
		result := &ent.WatchCheckResult{
			WatchID:     r.watch.ID,
			Phase:       r.phase,
			BucketStart: start,
			BucketEnd:   start.Add(watches.BucketSize),
		}
		bucket, counted := counts[start.Unix()]
		switch {
		case !counted:
			result.Status = wcr.StatusFailed
			result.Reason = &reason
		case bucket.Missing:
			noSeries := schematypes.WatchReasonNoRequestSeries
			result.Status = wcr.StatusNoSignal
			result.Reason = &noSeries
		case bucket.Invalid:
			invalid := schematypes.WatchReasonInvalidSamples
			result.Status = wcr.StatusFailed
			result.Reason = &invalid
		default:
			values := &schematypes.WatchErrorRatioValues{Requests: bucket.Requests, Errors: bucket.Errors}
			if bucket.Requests > 0 {
				rate := bucket.Errors / bucket.Requests
				values.ErrorRate = &rate
			}
			result.Status = wcr.StatusSucceeded
			result.Values = schematypes.WatchCheckValues{ErrorRatio: values}
		}
		results = append(results, result)
	}
	return results
}

// saveResults records results read by a check, linked to their provider reads.
func (s *WatchService) saveResults(ctx context.Context, tx *ent.Client, results []*ent.WatchCheckResult) error {
	if len(results) == 0 {
		return nil
	}
	creates := make([]*ent.WatchCheckResultCreate, 0, len(results))
	for _, result := range results {
		create := tx.WatchCheckResult.Create().
			SetWatchID(result.WatchID).
			SetPhase(result.Phase).
			SetBucketStart(result.BucketStart).
			SetBucketEnd(result.BucketEnd).
			SetStatus(result.Status).
			SetNillableReason(result.Reason).
			SetNillableProviderReadID(result.ProviderReadID)
		if result.Status == wcr.StatusSucceeded {
			create.SetValues(result.Values)
		}
		creates = append(creates, create)
	}
	if saveErr := tx.WatchCheckResult.CreateBulk(creates...).Exec(ctx); saveErr != nil {
		return fmt.Errorf("create watch check results: %w", saveErr)
	}
	return nil
}
