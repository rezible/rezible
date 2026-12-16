package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	eha "github.com/rezible/rezible/ent/entityhealthassessment"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/entityhealth"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
)

// healthAt is the entity health fixtures' clock start plus the minutes.
func healthAt(minutes int) time.Time {
	return healthStart.Add(time.Duration(minutes) * time.Minute)
}

// wakeUp is the profile's wake-up of the check at the time, at the profile's version.
func (f *entityHealthFixture) wakeUp(profile *ent.EntityHealthProfile, checkID uuid.UUID, at time.Time) jobs.RunEntityHealthCheck {
	return jobs.RunEntityHealthCheck{ProfileID: profile.ID, Version: profile.Version, CheckID: checkID, WakeAt: at}
}

// pollAt runs the wake-up with the clock at the time.
func (f *entityHealthFixture) pollAt(ctx context.Context, wakeUp jobs.RunEntityHealthCheck, at time.Time) {
	f.clock.Set(at)
	f.s.Require().NoError(f.service.pollCheck(ctx, wakeUp, false))
}

// lastWakeUp is the latest wake-up inserted.
func (f *entityHealthFixture) lastWakeUp() jobs.RunEntityHealthCheck {
	inserted := f.wakeUps.all()
	f.s.Require().NotEmpty(inserted)
	return inserted[len(inserted)-1]
}

// assessments are the check's assessments, oldest evidence first.
func (f *entityHealthFixture) assessments(ctx context.Context, checkID uuid.UUID) []*ent.EntityHealthAssessment {
	query := f.tdb.Client(ctx).EntityHealthAssessment.Query().
		Where(eha.CheckID(checkID)).
		Order(eha.ByEvidenceAt())
	return query.AllX(ctx)
}

func (f *entityHealthFixture) healthReads(ctx context.Context) int {
	return f.tdb.Client(ctx).ProviderRead.Query().Where(providerread.ToolName(entityHealthReadTool)).CountX(ctx)
}

// perThousand answers reads with each bucket's errors per thousand requests, by the bucket's start in minutes from
// healthStart. A bucket without a rate has no request series.
func (s *EntityHealthServiceSuite) perThousand(rates map[int]float64) func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	return s.scriptedBuckets(func(start time.Time) bucketCounts {
		rate, measured := rates[int(start.Sub(healthStart)/time.Minute)]
		if !measured {
			return bucketCounts{missing: true}
		}
		return bucketCounts{requests: 1000, errors: rate}
	})
}

// steady answers every bucket with the errors per thousand requests.
func (s *EntityHealthServiceSuite) steady(errors float64) func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	return s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: errors}
	})
}

func (s *EntityHealthServiceSuite) TestEnablingSchedulesTheFirstPollInTheSave() {
	ctx, tdb := s.SetupTestDatabase()
	f, _ := s.newEntityHealthFixture(ctx, tdb)
	checks := []rez.SaveEntityHealthCheckParams{f.check("Checkout", "checkout"), f.check("Payments", "payments")}

	f.wakeUps.failNextInsert()
	_, failedErr := f.save(f.adminCtx, 0, true, checks...)
	s.Require().Error(failedErr)
	s.False(tdb.Client(ctx).EntityHealthProfile.Query().ExistX(ctx), "a failed insert rolls the save back")

	disabled := f.mustSave(0, false, checks...)
	s.Empty(f.wakeUps.all(), "a disabled profile schedules nothing")

	f.clock.Set(healthAt(3))
	enabled := f.mustSave(1, true, f.kept(disabled.Edges.Checks[0]), f.kept(disabled.Edges.Checks[1]))
	s.ElementsMatch([]jobs.RunEntityHealthCheck{
		f.wakeUp(enabled, enabled.Edges.Checks[0].ID, healthAt(15)),
		f.wakeUp(enabled, enabled.Edges.Checks[1].ID, healthAt(15)),
	}, f.wakeUps.all(), "each check's first poll is due a window and the ingestion delay after enablement")
}

// The spec's worked example: checkout in production, at most 1% errors in each bucket with at least 100 requests.
func (s *EntityHealthServiceSuite) TestPollsFollowTheWorkedExample() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	reader.readBuckets = s.perThousand(map[int]float64{
		0: 5, 5: 10, // 10:12, both pass, including equality
		10: 30, 15: 20, // 10:22, both breach
		20: 4,        // 10:32, the newer bucket has no request series
		30: 5, 35: 5, // 10:42
		40: 50, 45: 50, // missed while River is stopped
		50: 8, 55: 8, // 11:02
		65: 8, 70: 8, // 11:17, version 2
	})
	v1 := f.mustSave(0, true, f.check("Checkout errors", "checkout"))
	check := v1.Edges.Checks[0]

	type poll struct {
		at         int
		verdict    schematypes.EntityHealthVerdict
		reasons    []schematypes.EntityHealthReason
		sufficient bool
		evidenceAt int
		nextDue    int
	}
	polls := []poll{
		{12, schematypes.EntityHealthHealthy, []schematypes.EntityHealthReason{}, true, 10, 22},
		{22, schematypes.EntityHealthUnhealthy, []schematypes.EntityHealthReason{}, true, 20, 32},
		{32, schematypes.EntityHealthUnknown, []schematypes.EntityHealthReason{schematypes.EntityHealthReasonNoSignal}, false, 30, 42},
		{42, schematypes.EntityHealthHealthy, []schematypes.EntityHealthReason{}, true, 40, 52},
		// River stops after 10:42; the 10:52 wake-up runs when it resumes at 11:02 and reads only the latest pair.
		{62, schematypes.EntityHealthHealthy, []schematypes.EntityHealthReason{}, true, 60, 72},
	}
	wakeUp := f.wakeUp(v1, check.ID, healthAt(12))
	for _, p := range polls {
		f.pollAt(ctx, wakeUp, healthAt(p.at))
		recorded := f.assessments(ctx, check.ID)
		latest := recorded[len(recorded)-1]
		s.Equal(p.verdict, latest.Verdict, "the poll at minute %d", p.at)
		s.Equal(p.reasons, latest.Reasons)
		s.Equal(p.sufficient, latest.Sufficient)
		s.True(healthAt(p.evidenceAt).Equal(latest.EvidenceAt), "the evidence time is the end of the newer bucket")
		s.True(healthAt(p.evidenceAt + 20).Equal(latest.ValidUntil))
		s.True(healthAt(p.at).Equal(latest.RecordedAt))
		s.Equal(1, latest.ProfileVersion)
		s.Equal(f.entityID, latest.SubjectEntityID)
		s.Require().NotNil(latest.ProviderReadID)
		read := tdb.Client(ctx).ProviderRead.GetX(ctx, *latest.ProviderReadID)
		s.Equal(entityHealthReadTool, read.ToolName)
		s.Nil(read.AgentSessionID, "a poll's read is charged to no agent")
		s.Equal(providerread.StatusSucceeded, read.Status)

		stored := f.getCheck(ctx, check.ID)
		s.Nil(stored.ClaimToken, "the commit releases the claim")
		s.True(healthAt(p.nextDue).Equal(*stored.NextDueAt))
		wakeUp = f.lastWakeUp()
		s.Equal(f.wakeUp(v1, check.ID, healthAt(p.nextDue)), wakeUp, "and schedules the next poll")
	}
	s.Len(f.assessments(ctx, check.ID), len(polls), "missed pairs are not backfilled")
	var ranges [][2]time.Time
	for _, read := range reader.bucketReads {
		s.Equal(f.datasource, read.Datasource)
		ranges = append(ranges, [2]time.Time{read.Start.UTC(), read.End.UTC()})
	}
	s.Equal([][2]time.Time{
		{healthAt(0), healthAt(10)}, {healthAt(10), healthAt(20)}, {healthAt(20), healthAt(30)},
		{healthAt(30), healthAt(40)}, {healthAt(50), healthAt(60)},
	}, ranges, "each poll reads its window in one range read")
	v1Next := wakeUp

	f.clock.Set(healthAt(65))
	stricter := f.kept(check)
	stricter.Config.RequestErrorRatio.MaxErrorRatio = 0.005
	v2 := f.mustSave(1, true, stricter)
	s.Equal(2, v2.Version)
	s.Equal(f.wakeUp(v2, check.ID, healthAt(77)), f.lastWakeUp(), "the edit anchors a fresh schedule")

	f.pollAt(ctx, v1Next, healthAt(72))
	s.Len(reader.bucketReads, 5, "the outstanding version 1 wake-up does nothing")
	f.pollAt(ctx, f.lastWakeUp(), healthAt(77))
	recorded := f.assessments(ctx, check.ID)
	s.Require().Len(recorded, len(polls)+1)
	latest := recorded[len(recorded)-1]
	s.Equal(2, latest.ProfileVersion)
	s.Equal(schematypes.EntityHealthUnhealthy, latest.Verdict, "8 errors per thousand breach the stricter rule")
	s.True(healthAt(75).Equal(latest.EvidenceAt))
	s.Equal(0.01, recorded[len(polls)-1].Config.RequestErrorRatio.MaxErrorRatio, "earlier evidence keeps its rule")
}

func (s *EntityHealthServiceSuite) TestAFailedReadRecordsAnUnknownAssessment() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	reader.readBuckets = s.steady(5)
	f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))

	reader.readBuckets = func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		partial := &integrations.WatchBucketReadResult{
			RequestRead:   &integrations.ReadRecord{Query: "requests"},
			FailureReason: integrations.WatchReadTimeout,
		}
		return partial, errors.New("read timed out")
	}
	f.pollAt(ctx, f.lastWakeUp(), healthAt(22))
	failed := f.assessments(ctx, check.ID)[1]
	s.Equal(schematypes.EntityHealthUnknown, failed.Verdict, "a failed poll supersedes the earlier pass")
	s.Equal([]schematypes.EntityHealthReason{schematypes.EntityHealthReason(integrations.WatchReadTimeout)}, failed.Reasons)
	s.False(failed.Sufficient)
	s.True(healthAt(20).Equal(failed.EvidenceAt), "a failed read's evidence time is its window's end")
	s.Require().NotNil(failed.ProviderReadID, "the queries it sent are recorded")
	failedRead := tdb.Client(ctx).ProviderRead.GetX(ctx, *failed.ProviderReadID)
	s.Equal(providerread.StatusFailed, failedRead.Status)
	s.Equal(f.wakeUp(profile, check.ID, healthAt(32)), f.lastWakeUp(), "the next poll is on schedule")

	reader.readBuckets = nil
	f.pollAt(ctx, f.lastWakeUp(), healthAt(32))
	unsent := f.assessments(ctx, check.ID)[2]
	s.Equal([]schematypes.EntityHealthReason{schematypes.EntityHealthReason(integrations.WatchReadUnavailable)}, unsent.Reasons)
	s.Nil(unsent.ProviderReadID, "a read that sent nothing records no provider read")
	s.Equal(2, f.healthReads(ctx))
}

func (s *EntityHealthServiceSuite) TestPollsOfOneCheckDoNotOverlap() {
	s.Run("a wake-up during a live claim does nothing, and a repeated wake-up finds the window recorded", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		steady := s.steady(5)
		var competing []error
		reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			competing = append(competing,
				f.service.pollCheck(ctx, f.wakeUp(profile, check.ID, healthAt(13)), false),
				f.service.pollCheck(ctx, f.wakeUp(profile, check.ID, healthAt(12)), false),
			)
			return steady(params)
		}

		f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))
		s.Equal([]error{nil, nil}, competing)
		s.Len(reader.bucketReads, 1, "only the claim's owner reads")
		f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(14))
		s.Len(reader.bucketReads, 1)
		s.Len(f.assessments(ctx, check.ID), 1, "one assessment per window")
	})

	s.Run("an abandoned claim is picked up at its expiry, and its late worker changes nothing", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		f.clock.Set(healthAt(12))
		claimed, claimErr := f.service.claimPoll(ctx, f.wakeUp(profile, check.ID, healthAt(12)))
		s.Require().NoError(claimErr)
		s.Require().NotNil(claimed.poll)
		abandoned := claimed.poll
		expiry := f.lastWakeUp()
		s.Equal(f.wakeUp(profile, check.ID, healthAt(12).Add(entityHealthClaimTTL)), expiry, "a claim schedules its expiry")

		steady := s.steady(5)
		var lateErrs []error
		reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			// The abandoned worker returns while its replacement reads.
			result, _ := steady(params)
			late := entityHealthRead{result: result, finishedAt: f.clock.Now()}
			lateErrs = append(lateErrs, f.service.commitPoll(ctx, abandoned, late))
			replacement := f.getCheck(ctx, check.ID)
			s.Require().NotNil(replacement.ClaimToken, "the late worker leaves the replacement's claim")
			s.NotEqual(abandoned.token, *replacement.ClaimToken)
			return steady(params)
		}
		f.pollAt(ctx, expiry, expiry.WakeAt)

		s.Equal([]error{nil}, lateErrs)
		recorded := f.assessments(ctx, check.ID)
		s.Require().Len(recorded, 1, "only the replacement records the window")
		s.True(healthAt(10).Equal(recorded[0].EvidenceAt))
		s.True(expiry.WakeAt.Equal(recorded[0].RecordedAt))
		s.Equal(2, f.healthReads(ctx), "the discarded read keeps its audit record")
	})

	s.Run("a stopped worker gives up its claim and records nothing", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		steady := s.steady(5)
		workerCtx, stopWorker := context.WithCancel(ctx)
		defer stopWorker()
		reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			stopWorker()
			return steady(params)
		}

		wakeUp := f.wakeUp(profile, check.ID, healthAt(12))
		f.clock.Set(healthAt(12))
		s.Require().Error(f.service.pollCheck(workerCtx, wakeUp, false))
		s.Empty(f.assessments(ctx, check.ID), "an interrupted read observes nothing")
		s.Nil(f.getCheck(ctx, check.ID).ClaimToken)
		s.Equal([]jobs.RunEntityHealthCheck{wakeUp}, f.wakeUps.pending(), "the claim's expiry wake-up is cancelled")

		reader.readBuckets = steady
		f.pollAt(ctx, wakeUp, healthAt(12))
		s.Len(f.assessments(ctx, check.ID), 1, "the job's retry polls at once")
	})
}

func (s *EntityHealthServiceSuite) TestABusyInstallationDelaysAPollWithoutAGap() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	profile := f.mustSave(0, true, f.check("A", "a"), f.check("B", "b"), f.check("C", "c"))
	checks := profile.Edges.Checks
	steady := s.steady(5)
	var nested []error
	reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		// While A reads, B claims and reads, and while both read, C finds the installation busy.
		if next := len(reader.bucketReads); next < len(checks) {
			nested = append(nested, f.service.pollCheck(ctx, f.wakeUp(profile, checks[next].ID, healthAt(12)), false))
		}
		return steady(params)
	}

	f.pollAt(ctx, f.wakeUp(profile, checks[0].ID, healthAt(12)), healthAt(12))
	s.Equal([]error{nil, nil}, nested)
	s.Len(reader.bucketReads, 2, "at most two polls read one installation at once")
	s.Len(f.assessments(ctx, checks[0].ID), 1)
	s.Len(f.assessments(ctx, checks[1].ID), 1)
	s.Empty(f.assessments(ctx, checks[2].ID), "a busy poll records no gap")
	busy := f.getCheck(ctx, checks[2].ID)
	s.Nil(busy.ClaimToken)
	s.True(healthAt(12).Equal(*busy.NextDueAt), "and keeps its due time")
	retry := f.wakeUp(profile, checks[2].ID, healthAt(13))
	s.Contains(f.wakeUps.all(), retry, "it wakes again in a minute")

	f.pollAt(ctx, retry, healthAt(13))
	retried := f.assessments(ctx, checks[2].ID)
	s.Require().Len(retried, 1)
	s.True(healthAt(10).Equal(retried[0].EvidenceAt), "the retry reads the same window")
}

func (s *EntityHealthServiceSuite) TestAFailedScheduleRollsThePollBack() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	wakeUp := f.wakeUp(profile, check.ID, healthAt(12))
	f.clock.Set(healthAt(12))

	f.wakeUps.failNextInsert()
	s.Require().Error(f.service.pollCheck(ctx, wakeUp, false))
	s.Nil(f.getCheck(ctx, check.ID).ClaimToken, "a claim whose expiry could not be scheduled is not granted")
	s.Empty(reader.bucketReads)

	steady := s.steady(5)
	reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		// Every commit fails as it schedules the next poll.
		f.wakeUps.failNextInsert()
		return steady(params)
	}
	maxAttempts := jobs.RunEntityHealthCheck{}.InsertOpts().MaxAttempts
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		s.Require().Error(f.service.pollCheck(ctx, wakeUp, attempt == maxAttempts), "a failed commit is retried by River")
		s.Len(reader.bucketReads, attempt, "each attempt reads once")
		s.Nil(f.getCheck(ctx, check.ID).ClaimToken, "and gives up its claim")
		if attempt < maxAttempts {
			s.Equal([]jobs.RunEntityHealthCheck{wakeUp}, f.wakeUps.pending(), "leaving no wake-up besides its own job")
		}
	}
	s.Empty(f.assessments(ctx, check.ID), "no failed commit records anything")
	s.Zero(f.healthReads(ctx))
	next := f.wakeUp(profile, check.ID, healthAt(22))
	s.Equal([]jobs.RunEntityHealthCheck{wakeUp, next}, f.wakeUps.pending(),
		"the last attempt skips the failed window, leaving one wake-up at the next regular poll")
	s.True(healthAt(22).Equal(*f.getCheck(ctx, check.ID).NextDueAt))

	reader.readBuckets = steady
	f.pollAt(ctx, next, healthAt(22))
	recorded := f.assessments(ctx, check.ID)
	s.Require().Len(recorded, 1)
	s.True(healthAt(20).Equal(recorded[0].EvidenceAt), "the failed window is not backfilled")
}

func (s *EntityHealthServiceSuite) TestAWakeUpThatNeverClaimsLeavesTheNextPoll() {
	s.Run("the last attempt skips to the next regular poll, which polls", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		wakeUp := f.wakeUp(profile, check.ID, healthAt(12))

		// River's retries of the 10:12 wake-up, about 38 minutes of backoff, each failing to claim.
		maxAttempts := jobs.RunEntityHealthCheck{}.InsertOpts().MaxAttempts
		attemptAt := []time.Duration{0, time.Second, 17 * time.Second, 98 * time.Second, 354 * time.Second, 979 * time.Second, 2275 * time.Second}
		s.Require().Len(attemptAt, maxAttempts)
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			f.clock.Set(healthAt(12).Add(attemptAt[attempt-1]))
			f.wakeUps.failNextInsert()
			s.Require().Error(f.service.pollCheck(ctx, wakeUp, attempt == maxAttempts), "a failed claim is retried by River")
			s.Nil(f.getCheck(ctx, check.ID).ClaimToken)
			if attempt < maxAttempts {
				s.Equal([]jobs.RunEntityHealthCheck{wakeUp}, f.wakeUps.pending(), "leaving no wake-up besides its own job")
			}
		}
		next := f.wakeUp(profile, check.ID, healthAt(52))
		s.Equal([]jobs.RunEntityHealthCheck{wakeUp, next}, f.wakeUps.pending(),
			"the last attempt leaves one wake-up at the next regular poll, skipping the windows missed")
		s.True(healthAt(52).Equal(*f.getCheck(ctx, check.ID).NextDueAt))
		s.Empty(reader.bucketReads)
		s.Empty(f.assessments(ctx, check.ID), "a failed claim records nothing")

		reader.readBuckets = s.steady(5)
		f.pollAt(ctx, next, healthAt(52))
		recorded := f.assessments(ctx, check.ID)
		s.Require().Len(recorded, 1)
		s.True(healthAt(50).Equal(recorded[0].EvidenceAt), "the missed windows are not backfilled")
		s.Equal(f.wakeUp(profile, check.ID, healthAt(62)), f.lastWakeUp())
	})

	s.Run("a check not yet due keeps its scheduled poll", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		reader.readBuckets = s.steady(5)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))
		scheduled := f.lastWakeUp()
		s.Equal(f.wakeUp(profile, check.ID, healthAt(22)), scheduled)

		before := f.wakeUps.all()

		f.clock.Set(healthAt(14))
		s.Require().Error(f.service.rescheduleFailedClaim(ctx, f.wakeUp(profile, check.ID, healthAt(13)), errors.New("claim failed")))
		s.Equal(append(before, scheduled), f.wakeUps.all(),
			"one wake-up is inserted, with the scheduled poll's arguments, which River's uniqueness makes one job")
		s.True(healthAt(22).Equal(*f.getCheck(ctx, check.ID).NextDueAt))
	})

	s.Run("an expired claim is cleared with the window it skips, so its late worker changes nothing", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		f.clock.Set(healthAt(12))
		claimed, claimErr := f.service.claimPoll(ctx, f.wakeUp(profile, check.ID, healthAt(12)))
		s.Require().NoError(claimErr)
		s.Require().NotNil(claimed.poll)

		f.clock.Set(healthAt(40))
		s.Require().Error(f.service.rescheduleFailedClaim(ctx, f.wakeUp(profile, check.ID, healthAt(12)), errors.New("claim failed")))
		skipped := f.getCheck(ctx, check.ID)
		s.Nil(skipped.ClaimToken, "the expired claim is cleared")
		s.Nil(skipped.ClaimExpiresAt)
		s.True(healthAt(42).Equal(*skipped.NextDueAt))
		scheduled := f.wakeUps.all()

		s.Require().NoError(f.service.abandonPoll(ctx, claimed.poll, true))
		s.True(healthAt(42).Equal(*f.getCheck(ctx, check.ID).NextDueAt), "the late worker cannot move the schedule back")
		s.Equal(scheduled, f.wakeUps.all(), "and schedules nothing")
		s.Require().NoError(f.service.commitPoll(ctx, claimed.poll, entityHealthRead{finishedAt: healthAt(40)}))
		s.Empty(f.assessments(ctx, check.ID), "nor records its window")
		s.Empty(reader.bucketReads)
	})

	s.Run("a live claim keeps its expiry wake-up", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, _ := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		f.clock.Set(healthAt(12))
		claimed, claimErr := f.service.claimPoll(ctx, f.wakeUp(profile, check.ID, healthAt(12)))
		s.Require().NoError(claimErr)
		s.Require().NotNil(claimed.poll)
		scheduled := f.wakeUps.all()

		f.clock.Set(healthAt(13))
		s.Require().Error(f.service.rescheduleFailedClaim(ctx, f.wakeUp(profile, check.ID, healthAt(13)), errors.New("claim failed")))
		s.Equal(scheduled, f.wakeUps.all(), "nothing is scheduled")
		s.True(healthAt(12).Equal(*f.getCheck(ctx, check.ID).NextDueAt))
	})

	cases := []struct {
		name   string
		change func(f *entityHealthFixture, check *ent.EntityHealthCheck)
	}{
		{"a disabled profile is not restarted", func(f *entityHealthFixture, check *ent.EntityHealthCheck) {
			f.mustSave(1, false, f.kept(check))
		}},
		{"an edited profile's earlier version is not restarted", func(f *entityHealthFixture, check *ent.EntityHealthCheck) {
			stricter := f.kept(check)
			stricter.Config.RequestErrorRatio.MaxErrorRatio = 0.005
			f.mustSave(1, true, stricter)
		}},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f, _ := s.newEntityHealthFixture(ctx, tdb)
			profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
			check := profile.Edges.Checks[0]
			f.clock.Set(healthAt(30))
			tc.change(f, check)
			scheduled := f.wakeUps.all()
			due := f.getCheck(ctx, check.ID).NextDueAt

			f.clock.Set(healthAt(50))
			s.Require().Error(f.service.rescheduleFailedClaim(ctx, f.wakeUp(profile, check.ID, healthAt(12)), errors.New("claim failed")))
			s.Equal(scheduled, f.wakeUps.all(), "the stale wake-up schedules nothing")
			s.Equal(due, f.getCheck(ctx, check.ID).NextDueAt)
		})
	}
}

func (s *EntityHealthServiceSuite) TestAWakeUpThatCannotRescheduleSnoozesOnItsLastAttempt() {
	setup := func() (context.Context, *entityHealthFixture, *watchReader, *ent.EntityHealthProfile, jobs.RunEntityHealthCheck) {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		wakeUp := f.wakeUp(profile, profile.Edges.Checks[0].ID, healthAt(12))
		// The last attempt fails to claim, and then to schedule the next poll.
		f.clock.Set(healthAt(50))
		f.wakeUps.failNextInserts(2)
		var snooze *river.JobSnoozeError
		s.Require().ErrorAs(f.service.pollCheck(ctx, wakeUp, true), &snooze)
		s.Equal(entityhealth.PollInterval, snooze.Duration, "it snoozes for a poll interval")
		return ctx, f, reader, profile, wakeUp
	}

	s.Run("the snoozed run polls once the database recovers", func() {
		ctx, f, reader, profile, wakeUp := setup()
		checkID := wakeUp.CheckID
		s.Equal([]jobs.RunEntityHealthCheck{wakeUp}, f.wakeUps.pending(), "nothing was scheduled")
		stored := f.getCheck(ctx, checkID)
		s.Nil(stored.ClaimToken)
		s.True(healthAt(12).Equal(*stored.NextDueAt))

		// A snooze uses no attempt, so the job runs again on its last attempt.
		reader.readBuckets = s.steady(5)
		f.clock.Set(healthAt(60))
		s.Require().NoError(f.service.pollCheck(ctx, wakeUp, true))
		recorded := f.assessments(ctx, checkID)
		s.Require().Len(recorded, 1)
		s.True(healthAt(50).Equal(recorded[0].EvidenceAt), "it reads the latest due window, without backfill")
		s.Equal(f.wakeUp(profile, checkID, healthAt(62)), f.lastWakeUp(), "and the next poll is on schedule")
	})

	s.Run("the snoozed run of a disabled profile ends without reading", func() {
		ctx, f, reader, profile, wakeUp := setup()
		f.clock.Set(healthAt(55))
		f.mustSave(1, false, f.kept(profile.Edges.Checks[0]))
		scheduled := f.wakeUps.all()

		f.clock.Set(healthAt(60))
		s.Require().NoError(f.service.pollCheck(ctx, wakeUp, true))
		s.Empty(reader.bucketReads)
		s.Empty(f.assessments(ctx, wakeUp.CheckID))
		s.Equal(scheduled, f.wakeUps.all())
	})
}

func (s *EntityHealthServiceSuite) TestAWakeUpRunEarlyWaitsForItsDeadline() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	reader.readBuckets = s.steady(5)
	skew := 5 * time.Millisecond
	requireSnooze := func(pollErr error) {
		var snooze *river.JobSnoozeError
		s.Require().ErrorAs(pollErr, &snooze)
		s.Equal(skew, snooze.Duration)
	}

	f.clock.Set(healthAt(12).Add(-skew))
	requireSnooze(f.service.pollCheck(ctx, f.wakeUp(profile, check.ID, healthAt(12)), false))
	s.Nil(f.getCheck(ctx, check.ID).ClaimToken, "the due wake-up run early waits for the due time")
	s.NoError(f.service.pollCheck(ctx, f.wakeUp(profile, check.ID, healthAt(11)), false), "an earlier wake-up leaves it to the due one")

	f.clock.Set(healthAt(12))
	claimed, claimErr := f.service.claimPoll(ctx, f.wakeUp(profile, check.ID, healthAt(12)))
	s.Require().NoError(claimErr)
	s.Require().NotNil(claimed.poll)
	expiry := f.lastWakeUp()
	f.clock.Set(expiry.WakeAt.Add(-skew))
	requireSnooze(f.service.pollCheck(ctx, expiry, false))
	s.Empty(reader.bucketReads, "the expiry wake-up run early waits for the claim to expire")
	s.NoError(f.service.pollCheck(ctx, f.wakeUp(profile, check.ID, healthAt(12)), false))
	s.Empty(reader.bucketReads)
}

func (s *EntityHealthServiceSuite) TestTheNextPollIsNeverTheRunningWakeUp() {
	ctx, tdb := s.SetupTestDatabase()
	f, reader := s.newEntityHealthFixture(ctx, tdb)
	profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
	check := profile.Edges.Checks[0]
	reader.readBuckets = s.steady(5)

	// A wake-up at the next poll's time, as a busy retry can be, runs late enough to poll the first window.
	running := f.wakeUp(profile, check.ID, healthAt(22))
	f.pollAt(ctx, running, healthAt(12))
	s.Len(f.assessments(ctx, check.ID), 1)
	next := f.lastWakeUp()
	s.NotEqual(running, next, "River would drop a wake-up identical to the running job")
	s.True(next.WakeAt.After(healthAt(22)))

	f.pollAt(ctx, next, next.WakeAt)
	s.Len(f.assessments(ctx, check.ID), 2, "the next poll still runs")
}

func (s *EntityHealthServiceSuite) TestChangesDuringAReadDiscardItsResult() {
	cases := []struct {
		name   string
		change func(ctx context.Context, f *entityHealthFixture, check *ent.EntityHealthCheck)
	}{
		{"disabling", func(_ context.Context, f *entityHealthFixture, check *ent.EntityHealthCheck) {
			f.mustSave(1, false, f.kept(check))
		}},
		{"an edit", func(_ context.Context, f *entityHealthFixture, check *ent.EntityHealthCheck) {
			stricter := f.kept(check)
			stricter.Config.RequestErrorRatio.MaxErrorRatio = 0.005
			f.mustSave(1, true, stricter)
		}},
		{"the environment becoming passive", func(ctx context.Context, f *entityHealthFixture, _ *ent.EntityHealthCheck) {
			passive := environment.WatchModePassive
			environments := NewEnvironmentService(f.tdb, f.clock, f.s.installedIntegrations(new([]rez.InstalledIntegration)))
			_, updateErr := environments.UpdateEnvironment(ctx, f.production, rez.UpdateEnvironmentParams{WatchMode: &passive})
			f.s.Require().NoError(updateErr)
		}},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f, reader := s.newEntityHealthFixture(ctx, tdb)
			profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
			check := profile.Edges.Checks[0]
			steady := s.steady(5)
			reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
				tc.change(ctx, f, check)
				return steady(params)
			}

			f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))
			s.Empty(f.assessments(ctx, check.ID), "the late result is discarded")
			s.Nil(f.getCheck(ctx, check.ID).ClaimToken)
			for _, wakeUp := range f.wakeUps.all() {
				s.False(wakeUp.Version == 1 && wakeUp.WakeAt.Equal(healthAt(22)), "the discarded poll schedules nothing")
			}
		})
	}
}

func (s *EntityHealthServiceSuite) TestAPollPersistsTheInvalidBindingItFinds() {
	s.Run("a datasource changed before the read", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		scheduled := len(f.wakeUps.all())
		reader.datasource = "prometheus:other"

		f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))
		s.Empty(reader.bucketReads, "no read is sent")
		invalid := f.getCheck(ctx, check.ID)
		s.Require().NotNil(invalid.Invalidation)
		s.Equal(schematypes.EntityHealthBindingDatasourceChanged, *invalid.Invalidation)
		s.Nil(invalid.NextDueAt)
		s.Len(f.wakeUps.all(), scheduled, "the check is not scheduled again")

		reader.datasource = f.datasource
		f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(13))
		s.Empty(reader.bucketReads, "reconnecting does not revive the binding")
	})

	s.Run("a datasource changed during the read", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"))
		check := profile.Edges.Checks[0]
		steady := s.steady(5)
		reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			reader.datasource = "prometheus:other"
			return steady(params)
		}

		f.pollAt(ctx, f.wakeUp(profile, check.ID, healthAt(12)), healthAt(12))
		s.Empty(f.assessments(ctx, check.ID))
		invalid := f.getCheck(ctx, check.ID)
		s.Require().NotNil(invalid.Invalidation)
		s.Equal(schematypes.EntityHealthBindingDatasourceChanged, *invalid.Invalidation)
		s.Nil(invalid.ClaimToken)
		s.Equal(1, f.profile().Version, "invalidating a check is not an edit")
	})

	s.Run("a segment no longer active, beside a check that continues", func() {
		ctx, tdb := s.SetupTestDatabase()
		f, reader := s.newEntityHealthFixture(ctx, tdb)
		segmentID := s.CreateEnvironmentSegment(ctx, tdb, f.production, nil, "eu")
		segmented := f.check("Checkout in eu", "checkout")
		segmented.SegmentID = &segmentID
		profile := f.mustSave(0, true, f.check("Checkout", "checkout"), segmented)
		whole, inSegment := profile.Edges.Checks[0], profile.Edges.Checks[1]
		steady := s.steady(5)
		reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			tdb.Client(ctx).EnvironmentSegment.UpdateOneID(segmentID).SetArchivedAt(healthAt(12)).ExecX(ctx)
			return steady(params)
		}

		f.pollAt(ctx, f.wakeUp(profile, inSegment.ID, healthAt(12)), healthAt(12))
		s.Empty(f.assessments(ctx, inSegment.ID))
		invalid := f.getCheck(ctx, inSegment.ID)
		s.Require().NotNil(invalid.Invalidation)
		s.Equal(schematypes.EntityHealthBindingSegmentArchived, *invalid.Invalidation)

		reader.readBuckets = steady
		f.pollAt(ctx, f.wakeUp(profile, whole.ID, healthAt(12)), healthAt(12))
		s.Len(f.assessments(ctx, whole.ID), 1, "unrelated checks continue")
	})
}
