package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	"github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	wch "github.com/rezible/rezible/ent/watch"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
)

// claimedWatch is a deployment's watch of checkout finished at changesAt(10), whose baseline alone is due from
// changesAt(12), with the clock there.
func (s *WatchServiceSuite) claimedWatch() (context.Context, *watchServiceFixture, *ent.Watch) {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
	f.clock.Set(s.changesAt(12))
	return ctx, f, watch
}

func (f *watchServiceFixture) stored(ctx context.Context, watch *ent.Watch) *ent.Watch {
	return f.tdb.Client(ctx).Watch.GetX(ctx, watch.ID)
}

func (f *watchServiceFixture) watchReads(ctx context.Context) int {
	return f.tdb.Client(ctx).ProviderRead.Query().Where(providerread.ToolName(watchReadTool)).CountX(ctx)
}

// lastExpiryCheck is the expiry check scheduled for the latest claim acquired or renewed.
func (f *watchServiceFixture) lastExpiryCheck() jobs.ExpireWatchReadClaim {
	f.s.Require().NotEmpty(f.expiryChecks)
	return f.expiryChecks[len(f.expiryChecks)-1]
}

// holdFor records that the job's baseline read timed out, holding the watch until the cutoff.
func (f *watchServiceFixture) holdFor(ctx context.Context, watch *ent.Watch, jobID int64, cutoff time.Time) {
	f.tdb.Client(ctx).Watch.UpdateOneID(watch.ID).
		SetReadJobID(jobID).
		SetRetryUntil(cutoff).
		SetRetryPhase(wch.RetryPhaseBaseline).
		SetRetryRangeStart(watch.BaselineStart).
		SetRetryRangeEnd(watch.BaselineEnd).
		SetRetryReason(schematypes.WatchCheckReason(integrations.WatchReadTimeout)).
		ExecX(ctx)
}

func (s *WatchServiceSuite) healthyBuckets() func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	return s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: 10}
	})
}

func (s *WatchServiceSuite) TestALiveClaimLeavesTheReadToItsOwner() {
	ctx, f, watch := s.claimedWatch()
	healthy := s.healthyBuckets()
	var competing []error
	f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		// While job 1's read is outstanding, a job for a later due time and job 1's own next attempt run.
		competing = append(competing,
			f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(2, 1)),
			f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)),
		)
		return healthy(params)
	}

	s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
	s.Equal([]error{nil, nil}, competing, "a competing owner leaves the work to the claim's owner")
	s.Len(f.reader.bucketReads, 1, "only the claim's owner sends queries")
	s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
	stored := f.stored(ctx, watch)
	s.Equal(2, stored.ReadsConsumed)
	s.Zero(stored.ReadsReserved)
	s.Nil(stored.ReadClaimID, "the commit releases the claim")
	s.Nil(stored.ReadClaimExpiresAt)
	s.Nil(stored.ReadJobID)
}

func (s *WatchServiceSuite) TestAReservationPastTheReadLimitSendsNoQuery() {
	ctx, f, watch := s.claimedWatch()
	f.reader.readBuckets = s.healthyBuckets()
	maxReads := watch.Check.Thresholds().MaxReads
	f.tdb.Client(ctx).Watch.UpdateOneID(watch.ID).
		SetReadsConsumed(maxReads - 1).
		ExecX(ctx)

	watch = f.readAt(ctx, watch, s.changesAt(12))
	s.Empty(f.reader.bucketReads, "a read whose two queries would pass the limit is not sent")
	s.Equal(maxReads-1, watch.ReadsConsumed, "and charges nothing")
	s.Zero(watch.ReadsReserved)
	s.Nil(watch.ReadClaimID)
	baseline := f.buckets(ctx, watch, wcr.PhaseBaseline)
	s.Require().Len(baseline, 12, "a direct owner records the refused read as a final attempt")
	for _, bucket := range baseline {
		s.Equal(wcr.StatusFailed, bucket.Status)
		s.Equal(schematypes.WatchReasonReadLimit, *bucket.Reason)
		s.Nil(bucket.ProviderReadID)
	}
	s.Zero(f.watchReads(ctx))
}

func (s *WatchServiceSuite) TestADirectOwnerIsChargedTheQueriesItSent() {
	ctx, f, watch := s.claimedWatch()
	f.reader.readBuckets = func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		partial := &integrations.WatchBucketReadResult{
			RequestRead:   &integrations.ReadRecord{Query: "requests"},
			FailureReason: integrations.WatchReadTimeout,
		}
		return partial, errors.New("read timed out")
	}

	watch = f.readAt(ctx, watch, s.changesAt(12))
	s.Require().NotEmpty(f.expiryChecks, "the direct owner reads under a claim")
	s.Equal(1, watch.ReadsConsumed, "the read sent one query before it failed")
	s.Zero(watch.ReadsReserved, "and released the other")
	s.Nil(watch.ReadClaimID)
	for _, bucket := range f.buckets(ctx, watch, wcr.PhaseBaseline) {
		s.Equal(wcr.StatusFailed, bucket.Status, "a direct owner records the failure at once")
		s.NotNil(bucket.ProviderReadID)
	}
}

func (s *WatchServiceSuite) TestAnExpiredClaimIsChargedItsWholeReservationOnce() {
	healthy := s.healthyBuckets()

	s.Run("expiry after dispatch charges the reservation and the late completion commits nothing", func() {
		ctx, f, watch := s.claimedWatch()
		calls := 0
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			calls++
			if calls == 1 {
				// Job 1's claim lapses with its read outstanding, and its expiry check runs.
				f.clock.Advance(watchReadClaimTTL)
				scheduled := len(f.scheduled)
				s.Require().NoError(f.watchService.expireReadClaim(ctx, f.lastExpiryCheck()))
				expired := f.stored(ctx, watch)
				s.Equal(2, expired.ReadsConsumed, "both reserved queries are charged, though no evidence says they left")
				s.Zero(expired.ReadsReserved)
				s.Nil(expired.ReadClaimID)
				s.Nil(expired.ReadJobID)
				s.Len(f.scheduled, scheduled, "expiry starts no check")

				// Job 2 reads the missing range again within the budget that remains.
				s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(2, 1)))
			}
			return healthy(params)
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Equal(2, calls)
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12, "only the replacement's results are recorded")
		s.Equal(1, f.watchReads(ctx))
		stored := f.stored(ctx, watch)
		s.Equal(4, stored.ReadsConsumed, "the abandoned reservation and the replacement's read are each charged once")
		s.Zero(stored.ReadsReserved)
		s.Nil(stored.ReadClaimID)
	})

	s.Run("a takeover before the expiry check charges it once", func() {
		ctx, f, watch := s.claimedWatch()
		calls := 0
		var abandoned jobs.ExpireWatchReadClaim
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			calls++
			if calls == 1 {
				abandoned = f.lastExpiryCheck()
				f.clock.Advance(watchReadClaimTTL)
				s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(2, 1)))
			}
			return healthy(params)
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Equal(4, f.stored(ctx, watch).ReadsConsumed)
		scheduled := len(f.scheduled)
		s.Require().NoError(f.watchService.expireReadClaim(ctx, abandoned))
		s.Equal(4, f.stored(ctx, watch).ReadsConsumed, "the abandoned claim's later check charges nothing again")
		s.Len(f.scheduled, scheduled)
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
	})

	s.Run("a check scheduled before a renewal does nothing", func() {
		ctx, f, watch := s.claimedWatch()
		// The evaluation's first bucket is due too, so the claim is renewed for its read.
		f.clock.Set(s.changesAt(17))
		calls := 0
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			calls++
			switch calls {
			case 1:
				f.clock.Advance(3 * time.Second)
			case 2:
				acquired := f.expiryChecks[0]
				f.clock.Set(acquired.ExpiresAt)
				s.Require().NoError(f.watchService.expireReadClaim(ctx, acquired))
				renewed := f.stored(ctx, watch)
				s.NotNil(renewed.ReadClaimID, "the renewed claim stays live")
				s.Equal(2, renewed.ReadsConsumed)
				s.Equal(2, renewed.ReadsReserved)
			}
			return healthy(params)
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), 1, "the renewed claim commits")
		s.Equal(4, f.stored(ctx, watch).ReadsConsumed)
	})
}

func (s *WatchServiceSuite) TestARetryHoldKeepsTheWatchForItsJob() {
	healthy := s.healthyBuckets()

	s.Run("a retryable failure holds the watch for its job", func() {
		ctx, f, watch := s.claimedWatch()
		failed := false
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			if !failed {
				failed = true
				partial := &integrations.WatchBucketReadResult{
					RequestRead:   &integrations.ReadRecord{Query: "requests"},
					FailureReason: integrations.WatchReadTimeout,
				}
				return partial, errors.New("read timed out")
			}
			return healthy(params)
		}

		s.Require().Error(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		held := f.stored(ctx, watch)
		cutoff := s.changesAt(17)
		s.Require().NotNil(held.RetryUntil)
		s.True(cutoff.Equal(*held.RetryUntil), "the hold lasts the retry allowance from the failure")
		s.Equal(int64(1), *held.ReadJobID)
		s.Nil(held.ReadClaimID, "the failed attempt releases its claim")
		s.Equal(1, held.ReadsConsumed, "the failed read is charged its request query")
		s.Zero(held.ReadsReserved)
		s.Equal([]jobs.SettleWatchRetryHold{{WatchID: watch.ID, JobID: 1, RetryUntil: cutoff}}, f.holdWakeUps)

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(2, 1)))
		s.Len(f.reader.bucketReads, 1, "another job sends nothing while the hold lasts")
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)))
		s.Len(f.reader.bucketReads, 2, "the held job retries")
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
		s.Nil(f.stored(ctx, watch).RetryUntil, "the retry's success clears the hold")
	})

	s.Run("no phase starts after the cutoff, and what was read commits", func() {
		ctx, f, watch := s.claimedWatch()
		f.clock.Set(s.changesAt(17))
		cutoff := s.changesAt(17).Add(2 * time.Second)
		f.holdFor(ctx, watch, 7, cutoff)
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			// The baseline read returns after the cutoff, before the evaluation's due bucket is read.
			f.clock.Advance(3 * time.Second)
			return healthy(params)
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(7, 2)))
		s.Len(f.reader.bucketReads, 1, "the evaluation read does not start past the cutoff")
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12, "the read authorized before it commits")
		s.Empty(f.buckets(ctx, watch, wcr.PhaseEvaluation))
		stored := f.stored(ctx, watch)
		s.Nil(stored.RetryUntil, "the commit settles the hold")
		s.Nil(stored.ReadJobID)
		s.True(f.clock.Now().Equal(f.scheduled[len(f.scheduled)-1].DueAt), "the evaluation, already due, is scheduled from the committed state at once")
	})

	s.Run("only its job reacquires before the cutoff", func() {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = healthy
		f.holdFor(ctx, watch, 7, s.changesAt(30))

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(8, 1)))
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, rez.WatchCheckOwner{}))
		s.Empty(f.reader.bucketReads, "another job and a direct owner leave the work to the held job")

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(7, 2)))
		s.Len(f.reader.bucketReads, 1)
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
		stored := f.stored(ctx, watch)
		s.Nil(stored.RetryUntil, "the retry's success clears the hold")
		s.Nil(stored.ReadJobID)
	})

	s.Run("a crash during the retry keeps its cutoff", func() {
		ctx, f, watch := s.claimedWatch()
		cutoff := s.changesAt(30)
		f.holdFor(ctx, watch, 7, cutoff)
		calls := 0
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			calls++
			if calls == 1 {
				// Job 7's second attempt crashes with its read outstanding; its claim's expiry check runs.
				f.clock.Advance(watchReadClaimTTL)
				scheduled := len(f.scheduled)
				s.Require().NoError(f.watchService.expireReadClaim(ctx, f.lastExpiryCheck()))
				crashed := f.stored(ctx, watch)
				s.Require().NotNil(crashed.RetryUntil)
				s.True(cutoff.Equal(*crashed.RetryUntil), "the hold keeps its original cutoff")
				s.Equal(int64(7), *crashed.ReadJobID)
				s.Equal(2, crashed.ReadsConsumed)
				s.Len(f.scheduled, scheduled, "expiry starts no replacement attempt")

				s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(8, 1)))
				s.Equal(1, calls, "the hold still refuses another job")
				return nil, errors.New("the worker crashed")
			}
			return healthy(params)
		}

		s.Require().Error(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(7, 2)), "the failed attempt, whose claim was lost, commits nothing")
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(7, 3)))
		s.Equal(2, calls)
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
		stored := f.stored(ctx, watch)
		s.Equal(4, stored.ReadsConsumed)
		s.Nil(stored.RetryUntil)
	})

	// failedAtCutoff asserts the watch's baseline buckets were recorded failed for the held read's reason.
	failedAtCutoff := func(ctx context.Context, f *watchServiceFixture, watch *ent.Watch) {
		baseline := f.buckets(ctx, watch, wcr.PhaseBaseline)
		s.Require().Len(baseline, 12, "the held read's missing buckets are recorded")
		for _, bucket := range baseline {
			s.Equal(wcr.StatusFailed, bucket.Status)
			s.Equal(schematypes.WatchCheckReason(integrations.WatchReadTimeout), *bucket.Reason)
			s.Nil(bucket.ProviderReadID)
		}
	}

	s.Run("the wake-up records the held read's missing buckets as failed and schedules from them", func() {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = healthy
		f.clock.Set(s.changesAt(17))
		cutoff := s.changesAt(16)
		f.holdFor(ctx, watch, 7, cutoff)
		scheduled := len(f.scheduled)

		wakeUp := jobs.SettleWatchRetryHold{WatchID: watch.ID, JobID: 7, RetryUntil: cutoff}
		s.Require().NoError(f.watchService.settleRetryHoldAtCutoff(ctx, wakeUp))
		s.Empty(f.reader.bucketReads, "settlement sends no query")
		failedAtCutoff(ctx, f, watch)
		settled := f.stored(ctx, watch)
		s.Nil(settled.RetryUntil)
		s.Nil(settled.RetryPhase)
		s.Nil(settled.ReadJobID)
		s.Equal([]int64{7}, f.cancelled, "the held job is cancelled, so none of its retries starts")
		s.Require().Len(f.scheduled, scheduled+1)
		s.True(s.changesAt(17).Equal(f.scheduled[scheduled].DueAt), "the evaluation now due is scheduled at once")

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(8, 1)))
		s.Len(f.reader.bucketReads, 1, "another job reads the evaluation")
		s.True(s.changesAt(10).Equal(f.reader.bucketReads[0].Start))
		s.Require().NoError(f.watchService.settleRetryHoldAtCutoff(ctx, wakeUp))
		s.Equal([]int64{7}, f.cancelled, "a late wake-up settles nothing again")
	})

	s.Run("acquisition past the cutoff settles the hold before reading", func() {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = healthy
		f.clock.Set(s.changesAt(17))
		f.holdFor(ctx, watch, 7, s.changesAt(16))

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(8, 1)))
		failedAtCutoff(ctx, f, watch)
		s.Require().Len(f.reader.bucketReads, 1, "the baseline is not read again")
		s.True(s.changesAt(10).Equal(f.reader.bucketReads[0].Start))
		s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), 1)
		s.Equal([]int64{7}, f.cancelled)
	})

	s.Run("the cutoff records only the held buckets still in the windows", func() {
		ctx, f, watch := s.claimedWatch()
		f.clock.Set(s.changesAt(90))
		f.tdb.Client(ctx).Watch.UpdateOneID(watch.ID).
			SetReadJobID(7).
			SetRetryUntil(s.changesAt(85)).
			SetRetryPhase(wch.RetryPhaseEvaluation).
			SetRetryRangeStart(s.changesAt(60)).
			SetRetryRangeEnd(s.changesAt(80)).
			SetRetryReason(schematypes.WatchCheckReason(integrations.WatchReadTimeout)).
			ExecX(ctx)

		wakeUp := jobs.SettleWatchRetryHold{WatchID: watch.ID, JobID: 7, RetryUntil: s.changesAt(85)}
		s.Require().NoError(f.watchService.settleRetryHoldAtCutoff(ctx, wakeUp))
		evaluation := f.buckets(ctx, watch, wcr.PhaseEvaluation)
		s.Require().Len(evaluation, 2, "the evaluation ends at changesAt(70)")
		s.True(s.changesAt(60).Equal(evaluation[0].BucketStart))
		s.True(s.changesAt(65).Equal(evaluation[1].BucketStart))
		s.Empty(f.buckets(ctx, watch, wcr.PhaseBaseline), "buckets outside the held read stay missing")
	})

	s.Run("the held job's attempt at the cutoff settles the hold without retrying", func() {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = healthy
		// The clock is exactly at the cutoff.
		f.holdFor(ctx, watch, 7, s.changesAt(12))
		scheduled := len(f.scheduled)

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(7, 3)))
		s.Empty(f.reader.bucketReads, "no retry starts at the cutoff")
		settled := f.stored(ctx, watch)
		s.Nil(settled.RetryUntil, "the attempt settled the hold")
		s.Nil(settled.ReadClaimID)
		failedAtCutoff(ctx, f, watch)
		s.Len(f.scheduled, scheduled+1, "and scheduled the watch from its committed state")
	})

	s.Run("a hold set once is never moved", func() {
		ctx, f, watch := s.claimedWatch()
		claimID := uuid.New()
		f.tdb.Client(ctx).Watch.UpdateOneID(watch.ID).
			SetReadClaimID(claimID).
			SetReadClaimExpiresAt(s.changesAt(13)).
			SetReadJobID(7).
			ExecX(ctx)
		hold := func(phase wcr.Phase, starts []time.Time, failedAt time.Time) {
			failed := &runRead{run: bucketRun{watch: watch, phase: phase, starts: starts}, finishedAt: failedAt}
			s.Require().NoError(f.tdb.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
				locked, _, lockErr := f.watchService.lockWatch(ctx, tx, watch.ID)
				if lockErr != nil {
					return lockErr
				}
				_, holdErr := f.watchService.holdRetry(ctx, tx, locked, failed)
				return holdErr
			}))
		}

		hold(wcr.PhaseBaseline, []time.Time{watch.BaselineStart}, s.changesAt(12))
		hold(wcr.PhaseEvaluation, []time.Time{s.changesAt(10), s.changesAt(15)}, s.changesAt(14))
		stored := f.stored(ctx, watch)
		cutoff := s.changesAt(17)
		s.True(cutoff.Equal(*stored.RetryUntil), "a later failure keeps the first cutoff")
		s.Equal([]jobs.SettleWatchRetryHold{{WatchID: watch.ID, JobID: 7, RetryUntil: cutoff}}, f.holdWakeUps)
		s.Equal(wch.RetryPhaseEvaluation, *stored.RetryPhase, "and protects the latest failed read")
		s.True(s.changesAt(10).Equal(*stored.RetryRangeStart))
		s.True(s.changesAt(20).Equal(*stored.RetryRangeEnd))
	})
}

func (s *WatchServiceSuite) TestASettledRetryHoldRefusesItsJobsLaterAttempts() {
	// settledHold is a watch whose baseline read by job 7 failed, its hold settled by the wake-up at the cutoff
	// before the job's next attempt, already running, reached the watch's lock.
	settledHold := func() (context.Context, *watchServiceFixture, *ent.Watch) {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = s.healthyBuckets()
		f.clock.Set(s.changesAt(17))
		f.holdFor(ctx, watch, 7, s.changesAt(16))
		wakeUp := jobs.SettleWatchRetryHold{WatchID: watch.ID, JobID: 7, RetryUntil: s.changesAt(16)}
		s.Require().NoError(f.watchService.settleRetryHoldAtCutoff(ctx, wakeUp))
		s.Require().Equal([]int64{7}, f.cancelled)
		return ctx, f, watch
	}

	s.Run("the delayed attempt reads nothing", func() {
		ctx, f, watch := settledHold()
		scheduled := len(f.scheduled)

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(7, 2)))
		s.Empty(f.reader.bucketReads, "the evaluation due is left to the check the settlement scheduled")
		s.Empty(f.expiryChecks, "no claim is acquired")
		s.Len(f.scheduled, scheduled)
	})

	s.Run("the delayed attempt reads nothing after other owners claimed the watch", func() {
		ctx, f, watch := settledHold()
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(8, 1)))
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, rez.WatchCheckOwner{}))
		reads := len(f.reader.bucketReads)
		s.Require().Equal(1, reads)

		f.clock.Set(s.changesAt(22))
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(7, 3)))
		s.Len(f.reader.bucketReads, reads, "the settled job reads nothing newly due")
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(9, 1)))
		s.Len(f.reader.bucketReads, reads+1, "another job does")
	})
}

func (s *WatchServiceSuite) TestARetryableFailureLeavingNoReadForItsRetryFailsForGood() {
	ctx, f, watch := s.claimedWatch()
	maxReads := watch.Check.Thresholds().MaxReads
	// The read reserves the last two queries and sends one before failing, leaving one.
	f.tdb.Client(ctx).Watch.UpdateOneID(watch.ID).
		SetReadsConsumed(maxReads - 2).
		ExecX(ctx)
	f.reader.readBuckets = func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		partial := &integrations.WatchBucketReadResult{
			RequestRead:   &integrations.ReadRecord{Query: "requests"},
			FailureReason: integrations.WatchReadTimeout,
		}
		return partial, errors.New("read timed out")
	}
	scheduled := len(f.scheduled)

	s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)), "no retry is left to return the failure to")
	stored := f.stored(ctx, watch)
	s.Equal(maxReads-1, stored.ReadsConsumed)
	s.Nil(stored.RetryUntil, "no hold is set")
	s.Nil(stored.ReadJobID)
	s.Empty(f.holdWakeUps)
	read := f.providerReadOf(ctx, watch, wcr.PhaseBaseline)
	baseline := f.buckets(ctx, watch, wcr.PhaseBaseline)
	s.Require().Len(baseline, 12, "the failed buckets are recorded at once")
	for _, bucket := range baseline {
		s.Equal(wcr.StatusFailed, bucket.Status)
		s.Equal(schematypes.WatchCheckReason(integrations.WatchReadTimeout), *bucket.Reason)
		s.Equal(read.ID, *bucket.ProviderReadID)
	}
	s.Require().Len(f.scheduled, scheduled+1, "the watch is scheduled from the committed state")
	s.True(s.changesAt(17).Equal(f.scheduled[scheduled].DueAt))
}

func (s *WatchServiceSuite) TestAStopEndsTheChecksReads() {
	healthy := s.healthyBuckets()

	s.Run("a stop during a read discards it and starts no later phase", func() {
		ctx, f, watch := s.claimedWatch()
		f.clock.Set(s.changesAt(17))
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			stopped, stopErr := f.watchService.StopWatch(ctx, watch.ID, "the rollout was reverted")
			s.Require().NoError(stopErr)
			s.Nil(stopped.ReadClaimID, "the stop clears the claim")
			s.Zero(stopped.ReadsReserved)
			s.Equal(2, stopped.ReadsConsumed, "and charges the outstanding reservation")
			return healthy(params)
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Len(f.reader.bucketReads, 1, "no read starts after the stop")
		s.Empty(f.buckets(ctx, watch, wcr.PhaseBaseline), "the late results are discarded")
		s.Zero(f.watchReads(ctx))
		stored := f.stored(ctx, watch)
		s.Equal(2, stored.ReadsConsumed, "the late worker charges nothing again")
		s.Equal(schematypes.WatchStatusUnassessable, stored.Status, "the stop settled from the recorded results")
	})

	s.Run("a read failing after a stop ends the check quietly", func() {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			_, stopErr := f.watchService.StopWatch(ctx, watch.ID, "the rollout was reverted")
			s.Require().NoError(stopErr)
			partial := &integrations.WatchBucketReadResult{
				RequestRead:   &integrations.ReadRecord{Query: "requests"},
				FailureReason: integrations.WatchReadTimeout,
			}
			return partial, errors.New("read timed out")
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)), "the stop leaves nothing to retry")
		stored := f.stored(ctx, watch)
		s.Equal(2, stored.ReadsConsumed, "the stop charged the reservation once")
		s.Nil(stored.RetryUntil)
		s.Nil(stored.ReadJobID)
		s.Empty(f.holdWakeUps)
		s.Empty(f.buckets(ctx, watch, wcr.PhaseBaseline))
		s.Zero(f.watchReads(ctx))
	})

	s.Run("a stop clears a retry hold", func() {
		ctx, f, watch := s.claimedWatch()
		f.holdFor(ctx, watch, 7, s.changesAt(30))

		stopped, stopErr := f.watchService.StopWatch(ctx, watch.ID, "the rollout was reverted")
		s.Require().NoError(stopErr)
		s.Nil(stopped.RetryUntil)
		s.Nil(stopped.ReadJobID)
	})
}

func (s *WatchServiceSuite) TestACheckWhoseContextEndsReleasesItsClaim() {
	ctx, f, watch := s.claimedWatch()
	healthy := s.healthyBuckets()
	checkCtx, cancelCheck := context.WithCancel(ctx)
	defer cancelCheck()
	f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		// The worker's context is cancelled while its read is outstanding.
		cancelCheck()
		return healthy(params)
	}

	s.Require().Error(f.watchService.RunWatchChecks(checkCtx, watch.ID, f.jobAttempt(1, 1)))
	released := f.stored(ctx, watch)
	s.Nil(released.ReadClaimID, "the claim is released despite the cancelled context")
	s.Zero(released.ReadsReserved)
	s.Equal(2, released.ReadsConsumed, "the unreconciled reservation is charged in full")
	s.Empty(f.buckets(ctx, watch, wcr.PhaseBaseline))

	s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)))
	s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12, "the retry acquires at once")
}

func (s *WatchServiceSuite) TestAFailedCommitReleasesTheClaimForTheRetry() {
	ctx, f, watch := s.claimedWatch()
	healthy := s.healthyBuckets()
	calls := 0
	f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		calls++
		// The commit's transaction fails as it schedules the next check.
		f.failSchedule = calls == 1
		return healthy(params)
	}

	s.Require().Error(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
	failed := f.stored(ctx, watch)
	s.Nil(failed.ReadClaimID, "the failed commit releases its claim")
	s.Nil(failed.ReadJobID)
	s.Zero(failed.ReadsReserved)
	s.Equal(2, failed.ReadsConsumed, "the read's queries stay charged")
	s.Zero(f.watchReads(ctx))
	s.Empty(f.buckets(ctx, watch, wcr.PhaseBaseline), "and its results are not recorded")

	s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)))
	s.Equal(2, calls, "the immediate retry reads again")
	s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
	s.Equal(4, f.stored(ctx, watch).ReadsConsumed)
}

func (s *WatchServiceSuite) TestAWatchChangedDuringItsReadsIsPlannedAgain() {
	healthy := s.healthyBuckets()

	s.Run("a result recorded meanwhile is kept, and the rest commit without another read", func() {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			reason := schematypes.WatchReasonReadLimit
			f.tdb.Client(ctx).WatchCheckResult.Create().
				SetWatchID(watch.ID).
				SetPhase(wcr.PhaseBaseline).
				SetBucketStart(watch.BaselineStart).
				SetBucketEnd(watch.BaselineStart.Add(5 * time.Minute)).
				SetStatus(wcr.StatusFailed).
				SetReason(reason).
				ExecX(ctx)
			return healthy(params)
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Len(f.reader.bucketReads, 1)
		baseline := f.buckets(ctx, watch, wcr.PhaseBaseline)
		s.Require().Len(baseline, 12)
		s.Equal(wcr.StatusFailed, baseline[0].Status, "the result recorded meanwhile stays")
		for _, bucket := range baseline[1:] {
			s.Equal(wcr.StatusSucceeded, bucket.Status)
		}
		stored := f.stored(ctx, watch)
		s.Equal(2, stored.ReadsConsumed)
		s.Nil(stored.ReadClaimID)
	})

	s.Run("a shorter evaluation discards the buffered buckets it no longer has", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		watch := f.provisionalWatch(ctx, func(int) float64 { return 0.02 })
		read := f.reader.readBuckets
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			if len(f.reader.bucketReads) == 2 {
				// The finish arrives while the evaluation is read, ending it at changesAt(61).
				f.finish(ctx, watch, s.changesAt(1), s.changesAt(72))
			}
			return read(params)
		}

		watch = f.readAt(ctx, watch, s.changesAt(72))
		s.Len(f.reader.bucketReads, 2, "nothing more is due under the corrected windows")
		s.True(s.changesAt(61).Equal(watch.EvalEnd))
		evaluation := f.buckets(ctx, watch, wcr.PhaseEvaluation)
		s.Require().Len(evaluation, 12, "only the buckets of the corrected evaluation are recorded")
		s.True(s.changesAt(55).Equal(evaluation[11].BucketStart))
		s.Equal(schematypes.WatchStatusClear, watch.Status)
		s.Equal(4, watch.ReadsConsumed)
	})

	s.Run("a longer evaluation reads its buckets due when the check planned again", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		watch := f.provisionalWatch(ctx, func(int) float64 { return 0.02 })
		read := f.reader.readBuckets
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			if len(f.reader.bucketReads) == 2 {
				// The finish arrives while the evaluation is read, ending it at changesAt(80).
				f.finish(ctx, watch, s.changesAt(20), s.changesAt(80))
			}
			return read(params)
		}

		watch = f.readAt(ctx, watch, s.changesAt(80))
		s.Require().Len(f.reader.bucketReads, 3)
		third := f.reader.bucketReads[2]
		s.True(s.changesAt(70).Equal(third.Start), "only the bucket newly in the evaluation and due is read")
		s.True(s.changesAt(75).Equal(third.End))
		s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), 15)
		s.Equal(6, watch.ReadsConsumed)
		s.Nil(watch.ReadClaimID)
	})

	s.Run("the definition as it is at the commit decides the notice", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		config := f.define(ctx, f.serviceID(ctx, "checkout"))
		f.enableNotices(ctx, config)
		f.regressionRates(nil)
		read := f.reader.readBuckets
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			if len(f.reader.bucketReads) == 1 {
				// No check's lock is held during the read, so the definition changes at once.
				_, setErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(ctx), config.ID, awd.ModeShadow)
				s.Require().NoError(setErr)
			}
			return read(params)
		}
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))

		watch = f.readAt(ctx, watch, s.changesAt(22))
		s.Equal(schematypes.WatchStatusRegression, watch.Status)
		finding := f.finding(ctx, watch)
		s.Require().NotNil(finding)
		s.Equal(wfd.NoticeSuppressed, finding.Notice)
		s.Equal(wfd.SuppressionReasonDefinitionShadow, *finding.SuppressionReason)
		s.Empty(f.notified)
	})

	s.Run("a bucket due during the read is left to the next check", func() {
		ctx, f, watch := s.claimedWatch()
		f.clock.Set(s.changesAt(17).Add(-10 * time.Second))
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			// The first evaluation bucket becomes due while the baseline is read.
			f.clock.Set(s.changesAt(17).Add(5 * time.Second))
			return healthy(params)
		}

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Len(f.reader.bucketReads, 1, "the check reads only what was due when it planned")
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
		s.Empty(f.buckets(ctx, watch, wcr.PhaseEvaluation))
		s.True(s.changesAt(17).Add(5*time.Second).Equal(f.scheduled[len(f.scheduled)-1].DueAt),
			"the next check reads it at once, due after the running check, so River does not take it for that check")
	})

	// extendingReads answers reads healthily, and extends the evaluation by a bucket during each evaluation read,
	// as repeated timing corrections would.
	extendingReads := func(ctx context.Context, f *watchServiceFixture, watch *ent.Watch) {
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			if len(f.reader.bucketReads) > 1 {
				stored := f.stored(ctx, watch)
				f.tdb.Client(ctx).Watch.UpdateOneID(watch.ID).
					SetEvalEnd(stored.EvalEnd.Add(5 * time.Minute)).
					ExecX(ctx)
			}
			return healthy(params)
		}
		f.clock.Set(s.changesAt(100))
	}

	s.Run("an attempt with a retry left returns persistent contention to River", func() {
		ctx, f, watch := s.claimedWatch()
		extendingReads(ctx, f, watch)
		scheduled := len(f.scheduled)

		s.Require().Error(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Len(f.reader.bucketReads, 4, "the baseline, then the evaluation once per plan")
		s.Empty(f.buckets(ctx, watch, wcr.PhaseBaseline), "the attempt's reads are discarded")
		stored := f.stored(ctx, watch)
		s.Equal(8, stored.ReadsConsumed, "and stay charged")
		s.Nil(stored.ReadClaimID)
		s.Len(f.scheduled, scheduled)
	})

	s.Run("a final attempt commits what it read and continues its pending reads later", func() {
		ctx, f, watch := s.claimedWatch()
		extendingReads(ctx, f, watch)

		watch = f.readAt(ctx, watch, s.changesAt(100))
		s.Len(f.reader.bucketReads, 4)
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12)
		s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), 14, "the buckets still in the evaluation are recorded")
		s.True(s.changesAt(85).Equal(watch.EvalEnd))
		s.Equal(8, watch.ReadsConsumed)
		s.Nil(watch.ReadClaimID)
		continuation := f.scheduled[len(f.scheduled)-1]
		s.True(s.changesAt(100).Add(watchContinuationDelay).Equal(continuation.DueAt),
			"the continuation is due after the running check, so it is not taken for it")
	})
}

func (s *WatchServiceSuite) TestACheckWithNothingToReadSendsNoQuery() {
	s.Run("a missing watch", func() {
		ctx, f, _ := s.claimedWatch()
		f.reader.readBuckets = s.healthyBuckets()
		s.Require().NoError(f.watchService.RunWatchChecks(ctx, uuid.New(), f.jobAttempt(1, 1)))
		s.Empty(f.reader.bucketReads)
	})

	s.Run("a watch before its start schedules its first bucket", func() {
		ctx, f, watch := s.claimedWatch()
		f.reader.readBuckets = s.healthyBuckets()
		scheduled := len(f.scheduled)

		watch = f.readAt(ctx, watch, s.changesAt(9))
		s.Empty(f.reader.bucketReads)
		s.Empty(f.expiryChecks, "no claim is acquired")
		s.Require().Len(f.scheduled, scheduled+1)
		s.True(s.changesAt(12).Equal(f.scheduled[scheduled].DueAt))
		s.Equal(schematypes.WatchStatusWatching, watch.Status)
	})
}
