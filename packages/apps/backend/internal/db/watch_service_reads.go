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
	"github.com/riverqueue/river/rivertype"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	wch "github.com/rezible/rezible/ent/watch"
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
	// watchCheckPlans bounds how many times one attempt plans its check: once, then again each time the watch
	// changed during its reads.
	watchCheckPlans = 3
	// watchContinuationDelay is how long after a final attempt gave up planning a watch that kept changing the
	// check continuing its pending reads runs.
	watchContinuationDelay = time.Minute
)

// watchReadClaim is a claim issued to one owner of a watch's check, with the queries charged under it. ended is
// set once the claim is found lost on a watch that has ended, whose stop or end revoked it.
type watchReadClaim struct {
	watchID uuid.UUID
	id      uuid.UUID
	owner   rez.WatchCheckOwner
	charged int
	ended   bool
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

// settleRetryHold ends the watch's retry hold, whose cutoff has passed, recording the failed read's buckets still
// missing as failed, and reassesses and schedules the watch from its recorded results. The hold's job is cancelled,
// so none of its retries starts after the cutoff; a running attempt, which may be the one settling, completes when
// it returns no error.
func (s *WatchService) settleRetryHold(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) (*ent.Watch, error) {
	jobID := *watch.ReadJobID
	ended, endErr := s.endRetryHold(ctx, tx, watch, now)
	if endErr != nil {
		return nil, endErr
	}
	// Cancellation reaches a running attempt only later; the settled job's ID refuses it under the watch's lock.
	cleared, settleErr := tx.Watch.UpdateOne(ended).
		SetRetrySettledJobID(jobID).
		Save(ctx)
	if settleErr != nil {
		return nil, fmt.Errorf("record settled watch retry job: %w", settleErr)
	}
	if cancelErr := s.jobs.Cancel(ctx, jobID); cancelErr != nil && !errors.Is(cancelErr, rivertype.ErrNotFound) {
		return nil, fmt.Errorf("cancel held watch check job: %w", cancelErr)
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

// endRetryHold clears the locked watch's retry hold, once its job's check completed or failed for good or its cutoff
// passed. The buckets of the failed read it protects that are still missing, and still in the watch's windows, are
// recorded failed for the read's reason; an ended watch records none, and settles from the results recorded.
func (s *WatchService) endRetryHold(ctx context.Context, tx *ent.Client, watch *ent.Watch, now time.Time) (*ent.Watch, error) {
	if !watches.Ended(watch.EndsAt, now) {
		results, resultsErr := s.recordedResults(ctx, tx, watch.ID)
		if resultsErr != nil {
			return nil, resultsErr
		}
		run := bucketRun{watch: watch, phase: wcr.Phase(*watch.RetryPhase), starts: newWatchProgress(watch, results).retryMissing()}
		if saveErr := s.saveResults(ctx, tx, run.results(nil, *watch.RetryReason)); saveErr != nil {
			return nil, saveErr
		}
	}
	clearHold := tx.Watch.UpdateOne(watch).
		ClearRetryUntil().
		ClearRetryPhase().
		ClearRetryRangeStart().
		ClearRetryRangeEnd().
		ClearRetryReason()
	if watch.ReadClaimID == nil {
		clearHold.ClearReadJobID()
	}
	cleared, clearErr := clearHold.Save(ctx)
	if clearErr != nil {
		return nil, fmt.Errorf("clear watch retry hold: %w", clearErr)
	}
	return cleared, nil
}

// retryMissing are the buckets of the failed read the watch's retry hold protects that are missing, and in the
// windows the watch has now.
func (p *watchProgress) retryMissing() []time.Time {
	watch := p.watch
	phase := wcr.Phase(*watch.RetryPhase)
	held := watches.BucketRange{Start: *watch.RetryRangeStart, End: *watch.RetryRangeEnd}
	return slices.DeleteFunc(p.unrecorded(phase, p.starts(phase)), func(start time.Time) bool {
		return !held.Contains(start)
	})
}

// readBlocked is whether the watch, reconciled, refuses owner its reads: while another owner holds a live claim,
// including another attempt of the same job, or another job holds a retry hold, and to the job whose retry hold the
// latest cutoff settled.
func (s *WatchService) readBlocked(watch *ent.Watch, owner rez.WatchCheckOwner) bool {
	switch {
	case watch.ReadClaimID != nil:
		return true
	case watch.RetryUntil != nil:
		return owner.JobID == nil || *owner.JobID != *watch.ReadJobID
	}
	settled := watch.RetrySettledJobID
	return settled != nil && owner.JobID != nil && *owner.JobID == *settled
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
		now := s.clock.Now()
		if watch.ReadClaimID == nil || *watch.ReadClaimID != claim.id {
			claim.ended = watches.Ended(watch.EndsAt, now)
			return false, nil
		}
		if !now.Before(*watch.ReadClaimExpiresAt) {
			claim.ended = watches.Ended(watch.EndsAt, now)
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
	// reservationClosed is a watch whose end or retry cutoff has passed: no further phase starts, and what was
	// read commits.
	reservationClosed
	// reservationRefused is a read that would pass the read limit, sent without a query.
	reservationRefused
	reservationGranted
)

// reserveRead reserves the queries one range read can send, within the read limit counting the queries charged and
// those reserved, and renews the claim for the read. No read starts once the watch's end, as it is now, or its retry
// cutoff has passed.
func (s *WatchService) reserveRead(ctx context.Context, claim *watchReadClaim, maxReads int) (watchReservation, error) {
	reservation := reservationLost
	_, reserveErr := s.withReadClaim(ctx, claim, func(ctx context.Context, tx *ent.Client, watch *ent.Watch, _ *ent.AutoWatchDefinition, now time.Time) error {
		switch {
		case watches.Ended(watch.EndsAt, now) || (watch.RetryUntil != nil && !now.Before(*watch.RetryUntil)):
			reservation = reservationClosed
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
// instead.
func (s *WatchService) reconcileRead(ctx context.Context, claim *watchReadClaim, sent int) (bool, error) {
	held, reconcileErr := s.withReadClaim(ctx, claim, func(ctx context.Context, tx *ent.Client, watch *ent.Watch, _ *ent.AutoWatchDefinition, _ time.Time) error {
		return tx.Watch.UpdateOne(watch).
			AddReadsConsumed(sent).
			AddReadsReserved(-watches.ReadsPerBucket).
			Exec(ctx)
	})
	if held && reconcileErr == nil {
		claim.charged += sent
	}
	return held, reconcileErr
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
		ClearRetryUntil().
		ClearRetryPhase().
		ClearRetryRangeStart().
		ClearRetryRangeEnd().
		ClearRetryReason()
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

// holdRetry reserves the locked watch, whose live claim belongs to a River job, for that job after the read failed
// retryably, until the cutoff its first retryable failure set, and records the read as the work the hold protects.
// The first failure schedules the hold's settlement at the cutoff; a later one keeps the cutoff, which is never
// recomputed.
func (s *WatchService) holdRetry(ctx context.Context, tx *ent.Client, watch *ent.Watch, failed *runRead) (*ent.Watch, error) {
	if watch.ReadJobID == nil {
		return nil, fmt.Errorf("watch %s has no job to hold its retry for", watch.ID)
	}
	run := failed.run
	hold := tx.Watch.UpdateOne(watch).
		SetRetryPhase(wch.RetryPhase(run.phase)).
		SetRetryRangeStart(run.starts[0]).
		SetRetryRangeEnd(run.end()).
		SetRetryReason(failed.failureReason())
	var retryUntil time.Time
	first := watch.RetryUntil == nil
	if first {
		retryUntil = s.retryCutoff(watch, failed.finishedAt).Truncate(time.Microsecond)
		hold.SetRetryUntil(retryUntil)
	}
	held, holdErr := hold.Save(ctx)
	if holdErr != nil {
		return nil, fmt.Errorf("hold watch retry: %w", holdErr)
	}
	if !first {
		return held, nil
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

// watchCheckPlan is a check's claim on the watch and what the check reads: the watch and its recorded results as
// they were when it planned, at plannedAt, and the reads made since, buffered until they commit. progress tracks
// the recorded and buffered results.
type watchCheckPlan struct {
	claim     *watchReadClaim
	watch     *ent.Watch
	plannedAt time.Time
	recorded  []*ent.WatchCheckResult
	// chargedBefore is what the claim had been charged when the check planned.
	chargedBefore int
	progress      *watchProgress
	reads         []*runRead
}

func (s *WatchService) RunWatchChecks(ctx context.Context, watchID uuid.UUID, owner rez.WatchCheckOwner) error {
	plan, planErr := s.planWatchCheck(ctx, watchID, owner)
	if planErr != nil || plan == nil {
		return planErr
	}
	checkErr := s.runWatchCheck(ctx, plan)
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

// runWatchCheck reads the plan's due buckets and commits them, planning again each time the watch changed during
// the reads, up to watchCheckPlans plans.
func (s *WatchService) runWatchCheck(ctx context.Context, plan *watchCheckPlan) error {
	for plans := 1; ; plans++ {
		held, readErr := s.readPlannedRuns(ctx, plan)
		if readErr != nil {
			return readErr
		}
		commit := commitLost
		if held {
			committed, commitErr := s.commitWatchCheck(ctx, plan, plans == watchCheckPlans)
			if commitErr != nil {
				return commitErr
			}
			commit = committed
		}
		switch commit {
		case commitLost:
			slog.InfoContext(ctx, "watch read claim lost, results discarded", "watch_id", plan.watch.ID)
			return nil
		case commitHeld:
			return fmt.Errorf("read watch buckets: %w", plan.failed().readErr)
		case commitContended:
			return fmt.Errorf("watch %s changed during each of its check's %d plans; its reads were discarded", plan.watch.ID, watchCheckPlans)
		case commitReplanned:
			continue
		}
		return nil
	}
}

// planWatchCheck decides under the watch's lock what the check does, and claims the watch only when it reads. A
// check finds nothing to do for a missing watch, while another owner's live claim or retry hold covers it, or for a
// job whose retry hold a cutoff settled, including this check. Before its start, it schedules the check for its first
// bucket; once it has ended, or when nothing is due to read, it reassesses from the results recorded and schedules
// the next check.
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
				cleared, clearErr := s.endRetryHold(ctx, tx, watch, now)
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
		plan := &watchCheckPlan{claim: claim}
		if planErr := s.planFrom(plan, watch, results, now); planErr != nil {
			return nil, planErr
		}
		return plan, nil
	})
}

// planFrom plans the check from the locked watch and its recorded results at now. A buffered read keeps those of
// its results that are still missing buckets of their phase as the watch is now, and is dropped with none left; the
// queries of what it discards stay charged.
func (s *WatchService) planFrom(plan *watchCheckPlan, watch *ent.Watch, recorded []*ent.WatchCheckResult, now time.Time) error {
	buffered := plan.reads
	plan.watch, plan.recorded, plan.plannedAt, plan.reads = watch, recorded, now, nil
	plan.chargedBefore = plan.claim.charged
	plan.progress = newWatchProgress(watch, recorded)
	// Which recovery buckets the watch reads follows from the evaluation kept.
	for _, read := range buffered {
		if read.run.phase != wcr.PhaseRecovery {
			plan.keep(read)
		}
	}
	if followErr := s.followConfirmation(plan); followErr != nil {
		return followErr
	}
	for _, read := range buffered {
		if read.run.phase == wcr.PhaseRecovery {
			plan.keep(read)
		}
	}
	return nil
}

// keep buffers the read with those of its results that are missing buckets of their phase, as the plan tracks them.
// A retryable failure, which has no results, is kept for its evidence and the retry hold it sets.
func (p *watchCheckPlan) keep(read *runRead) {
	if read.retryable {
		p.add(read)
		return
	}
	phase := read.run.phase
	starts := p.progress.starts(phase)
	kept := slices.DeleteFunc(slices.Clone(read.results), func(result *ent.WatchCheckResult) bool {
		_, recorded := p.progress.recorded[phase][result.BucketStart.Unix()]
		return recorded || !slices.ContainsFunc(starts, result.BucketStart.Equal)
	})
	if len(kept) == 0 {
		return
	}
	read.results = kept
	p.add(read)
}

// add buffers the read, tracking its results as recorded.
func (p *watchCheckPlan) add(read *runRead) {
	p.reads = append(p.reads, read)
	for _, result := range read.results {
		p.progress.recorded[result.Phase][result.BucketStart.Unix()] = result
	}
}

// failed is the plan's retryable read failure, with which its reads stopped; nil without one.
func (p *watchCheckPlan) failed() *runRead {
	if len(p.reads) == 0 || !p.reads[len(p.reads)-1].retryable {
		return nil
	}
	return p.reads[len(p.reads)-1]
}

// failForGood records the plan's retryable failure as a final one: its buckets failed for its reason.
func (p *watchCheckPlan) failForGood(read *runRead) {
	read.retryable = false
	read.results = read.run.results(nil, read.failureReason())
	for _, result := range read.results {
		p.progress.recorded[result.Phase][result.BucketStart.Unix()] = result
	}
}

// results are the plan's recorded and buffered results, ordered by bucket start.
func (p *watchCheckPlan) results() []*ent.WatchCheckResult {
	results := slices.Clone(p.recorded)
	for _, read := range p.reads {
		results = append(results, read.results...)
	}
	slices.SortFunc(results, watches.CompareResults)
	return results
}

// readable is whether a read may start at now: before the watch's end and any retry cutoff, as planned.
func (p *watchCheckPlan) readable(now time.Time) bool {
	cutoff := p.watch.RetryUntil != nil && !now.Before(*p.watch.RetryUntil)
	return !watches.Ended(p.watch.EndsAt, now) && !cutoff
}

// readsPending is whether the plan has buckets due to read, and a read may start at now.
func (p *watchCheckPlan) readsPending(now time.Time) bool {
	return p.readable(now) && p.progress.readsDue(p.plannedAt)
}

// unchanged is whether the locked watch and its recorded results are those the check planned from: the same end,
// stop, windows, assessment and results, and the queries charged then with those the claim was charged since.
func (p *watchCheckPlan) unchanged(watch *ent.Watch, recorded []*ent.WatchCheckResult) bool {
	planned := p.watch
	sameTime := func(a, b *time.Time) bool {
		return (a == nil) == (b == nil) && (a == nil || a.Equal(*b))
	}
	sameStop := (planned.StopReason == nil) == (watch.StopReason == nil) &&
		(planned.StopReason == nil || *planned.StopReason == *watch.StopReason)
	sameWindows := planned.BaselineStart.Equal(watch.BaselineStart) && planned.BaselineEnd.Equal(watch.BaselineEnd) &&
		planned.EvalStart.Equal(watch.EvalStart) && planned.EvalEnd.Equal(watch.EvalEnd) &&
		planned.EvalEndProvisional == watch.EvalEndProvisional
	sameAssessment := planned.Status == watch.Status && sameTime(planned.ConfirmedAt, watch.ConfirmedAt) &&
		sameTime(planned.RegressionFinishedAt, watch.RegressionFinishedAt) &&
		planned.AssessmentRevision == watch.AssessmentRevision
	sameBudget := planned.ReadsConsumed+p.claim.charged-p.chargedBefore == watch.ReadsConsumed && watch.ReadsReserved == 0
	sameResults := slices.EqualFunc(p.recorded, recorded, func(a, b *ent.WatchCheckResult) bool {
		return a.ID == b.ID
	})
	return sameTime(planned.EndsAt, watch.EndsAt) && sameStop && sameWindows && sameAssessment && sameBudget && sameResults
}

// followConfirmation tracks the recovery of the regression the plan's recorded and buffered results confirm as of
// its time, so a run whose evaluation confirms or completes a regression reads the recovery due then before a
// passed deadline settles it. A watch whose assessment had settled reads no more recovery.
func (s *WatchService) followConfirmation(plan *watchCheckPlan) error {
	if status := plan.watch.Status; status != schematypes.WatchStatusWatching && status != schematypes.WatchStatusRegression {
		return nil
	}
	assessment, assessErr := s.assessment(plan.watch, plan.results(), plan.plannedAt)
	if assessErr != nil {
		return assessErr
	}
	plan.progress.recovery, plan.progress.recoveryDeadline = nil, nil
	if assessment.ConfirmedAt != nil && assessment.Status != schematypes.WatchStatusRecovered {
		plan.progress.watchRecovery(*assessment.ConfirmedAt)
	}
	return nil
}

// starts are the starts of the phase's buckets.
func (p *watchProgress) starts(phase wcr.Phase) []time.Time {
	switch phase {
	case wcr.PhaseBaseline:
		return p.baseline
	case wcr.PhaseEvaluation:
		return p.eval
	}
	return p.recovery
}

// due is the phase's buckets due to read at now.
func (p *watchProgress) due(phase wcr.Phase, now time.Time) []time.Time {
	switch phase {
	case wcr.PhaseBaseline:
		return p.baselineDue(now)
	case wcr.PhaseEvaluation:
		return p.evalDue(now)
	}
	return p.recoveryDue(now)
}

// readsDue is whether any bucket is due to read at now.
func (p *watchProgress) readsDue(now time.Time) bool {
	return len(p.baselineDue(now)) > 0 || len(p.evalDue(now)) > 0 || len(p.recoveryDue(now)) > 0
}

// readPlannedRuns reads each phase's buckets due at the plan's time and not yet read, outside any transaction,
// buffering what each read returned. It reports false when the claim was lost, and the results read are discarded.
// The reads stop at a transient failure before the owner's final attempt, which the commit leaves to the job's
// retry.
func (s *WatchService) readPlannedRuns(ctx context.Context, plan *watchCheckPlan) (bool, error) {
	for _, phase := range []wcr.Phase{wcr.PhaseBaseline, wcr.PhaseEvaluation, wcr.PhaseRecovery} {
		// A read already started may finish after the end or the retry cutoff, but none starts at or after them.
		if !plan.readable(s.clock.Now()) {
			break
		}
		if phase == wcr.PhaseRecovery {
			if followErr := s.followConfirmation(plan); followErr != nil {
				return false, followErr
			}
		}
		due := plan.progress.due(phase, plan.plannedAt)
		if len(due) == 0 {
			continue
		}
		run := bucketRun{watch: plan.watch, phase: phase, starts: due}
		read, reservation, readErr := s.readRun(ctx, plan.claim, run)
		switch {
		case readErr != nil:
			return false, readErr
		case reservation == reservationLost:
			return false, nil
		case reservation == reservationClosed:
			return true, nil
		}
		plan.add(read)
		if read.retryable {
			return true, nil
		}
	}
	return true, nil
}

// watchCommit is what committing a check's plan did.
type watchCommit int

const (
	// commitDone recorded the plan's reads, reassessed the watch and released the claim.
	commitDone watchCommit = iota
	// commitHeld recorded the reads before a retryable failure and released the claim, holding the watch for the
	// job's retry of the failed read.
	commitHeld
	// commitLost found the claim lost, to a stop or an expiry: the reads are discarded.
	commitLost
	// commitReplanned found the watch changed during the reads, and planned again with reads still to make.
	commitReplanned
	// commitContended found the watch changed during the reads of the attempt's last plan, with reads still to make
	// and a retry left: the reads are discarded.
	commitContended
)

// commitWatchCheck records the plan's buffered reads with their evidence, reassesses the watch, schedules the next
// check and releases the claim, under fresh locks, only while the claim is live. A stop during the reads cleared the
// claim, so they are discarded. A watch otherwise changed during them, by a timing correction or results recorded
// meanwhile, is planned again as it is now, keeping the buffered results it still misses, and commits them at once
// when nothing else is due. Otherwise the check reads again, unless the plan was its attempt's last: an attempt with
// a retry left discards its reads and leaves the contention to River, and a final attempt commits what it kept and
// schedules a later check continuing the pending reads.
//
// Reads that stopped at a retryable failure commit the phases read before it, with the failed read's evidence and no
// results for its buckets, and hold the watch for the job's retry, scheduling nothing else. Otherwise the commit ends
// the job's retry hold and schedules from the committed state.
func (s *WatchService) commitWatchCheck(ctx context.Context, plan *watchCheckPlan, lastPlan bool) (watchCommit, error) {
	commit := commitDone
	held, commitErr := s.withReadClaim(ctx, plan.claim, func(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, now time.Time) error {
		recorded, recordedErr := s.recordedResults(ctx, tx, watch.ID)
		if recordedErr != nil {
			return recordedErr
		}
		// A retryable failure that left too little of the read limit for its retry's read fails for good.
		if failed := plan.failed(); failed != nil && watch.ReadsConsumed+watch.ReadsReserved+watches.ReadsPerBucket > watch.Check.Thresholds().MaxReads {
			plan.failForGood(failed)
		}
		continuing := false
		if !plan.unchanged(watch, recorded) {
			if planErr := s.planFrom(plan, watch, recorded, now); planErr != nil {
				return planErr
			}
			// Reads that stopped at a failure commit what they kept and read no more.
			if plan.failed() == nil && plan.readsPending(now) {
				switch {
				case !lastPlan:
					commit = commitReplanned
					return nil
				case !plan.claim.owner.FinalAttempt():
					commit = commitContended
					return nil
				}
				continuing = true
			}
		}
		var firstReadAt *time.Time
		var reads []*ent.WatchCheckResult
		for _, read := range plan.reads {
			if read.result != nil {
				readID, recordErr := s.recordProviderRead(ctx, tx, watch, read)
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
		// The job's check is complete, or has failed for good, unless it stopped at a retryable failure, whose hold
		// the assessment respects. A final attempt continuing its pending reads keeps the hold, whose cutoff
		// settles them.
		failed := plan.failed()
		switch {
		case failed != nil:
			held, holdErr := s.holdRetry(ctx, tx, watch, failed)
			if holdErr != nil {
				return holdErr
			}
			watch = held
		case watch.RetryUntil != nil && !continuing:
			ended, endErr := s.endRetryHold(ctx, tx, watch, now)
			if endErr != nil {
				return endErr
			}
			watch = ended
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
		// A hold whose cutoff has passed is settled as the claim is released.
		released, releaseErr := s.releaseReadClaim(ctx, tx, assessed, definition, now)
		switch {
		case releaseErr != nil:
			return releaseErr
		case failed != nil:
			if released.RetryUntil != nil {
				commit = commitHeld
			}
			return nil
		case !continuing:
			return s.scheduleNext(ctx, released, results)
		case released.RetryUntil == nil:
			return s.continueReads(ctx, released, now)
		}
		return nil
	})
	if commitErr != nil || !held {
		return commitLost, commitErr
	}
	return commit, nil
}

// continueReads schedules a check continuing the watch's pending reads after watchContinuationDelay. Its due time
// is after the running job's, so River does not take it for a duplicate of that job.
func (s *WatchService) continueReads(ctx context.Context, watch *ent.Watch, now time.Time) error {
	dueAt := now.Add(watchContinuationDelay)
	args := jobs.RunWatchChecks{WatchID: watch.ID, DueAt: dueAt}
	if _, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: dueAt}); insertErr != nil {
		return fmt.Errorf("insert continuing watch check job: %w", insertErr)
	}
	return nil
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
	// retryable is a transient failure before the owner's final attempt, which records no results.
	retryable bool
}

func (r *runRead) succeeded() bool {
	return r.result != nil && r.readErr == nil
}

// failureReason is why the provider read failed.
func (r *runRead) failureReason() schematypes.WatchCheckReason {
	if r.result != nil && r.result.FailureReason != "" {
		return schematypes.WatchCheckReason(r.result.FailureReason)
	}
	return schematypes.WatchCheckReason(integrations.WatchReadUnavailable)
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
// is retryable before the owner's final attempt: it has no results, and its commit holds the watch for the job's
// retry, which reads the same buckets.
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
		held, releaseErr := s.reconcileRead(ctx, claim, 0)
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
		sent = requestErrorRatioReadRecord{Requests: result.RequestRead, Errors: result.ErrorRead}.queries()
	}
	transient := readErr != nil && !errors.Is(readErr, integrations.ErrWatchDatasourceChanged)
	held, reconcileErr := s.reconcileRead(ctx, claim, sent)
	switch {
	case reconcileErr != nil:
		return nil, reservationLost, reconcileErr
	case !held && transient && !claim.ended:
		// A claim that expired during the read leaves any retry hold to the job, whose retry needs the failure. A
		// stop or end that revoked it leaves nothing to retry.
		return nil, reservationLost, fmt.Errorf("read watch buckets: %w", readErr)
	case !held:
		return nil, reservationLost, nil
	}
	read := &runRead{run: run, integrationID: check.IntegrationID, result: result, readErr: readErr, finishedAt: finishedAt}
	if readErr != nil {
		slog.WarnContext(ctx, "watch read failed",
			"watch_id", run.watch.ID, "phase", run.phase, "error", readErr)
	}
	switch {
	case transient && !claim.owner.FinalAttempt():
		read.retryable = true
	case result == nil:
		reason := schematypes.WatchCheckReason(integrations.WatchReadUnavailable)
		if errors.Is(readErr, integrations.ErrWatchDatasourceChanged) {
			reason = schematypes.WatchReasonDatasourceChanged
		}
		return run.failed(reason), reservation, nil
	case readErr != nil:
		read.results = run.results(nil, read.failureReason())
	default:
		counts := make(map[int64]integrations.WatchBucketCounts, len(result.Buckets))
		for _, bucket := range result.Buckets {
			counts[bucket.Start.Unix()] = bucket
		}
		read.results = run.results(counts, schematypes.WatchCheckReason(integrations.WatchReadUnavailable))
	}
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
