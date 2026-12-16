package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	wch "github.com/rezible/rezible/ent/watch"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/watches"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type WatchServiceSuite struct {
	dbTestSuite
}

func TestWatchServiceSuite(t *testing.T) {
	suite.Run(t, &WatchServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// watchServiceFixture records deployments of checkout, with the watch fixture's definitions, and the watches
// created on them.
type watchServiceFixture struct {
	*autoWatchDefinitionServiceFixture
	clock        *test.Clock
	watchService *WatchService
	// scheduled are the bucket read jobs inserted, in order.
	scheduled []jobs.RunWatchChecks
	// expiryChecks and holdWakeUps are the read claim expiry checks and retry hold wake-ups inserted, in order.
	expiryChecks []jobs.ExpireWatchReadClaim
	holdWakeUps  []jobs.SettleWatchRetryHold
	// notified are the observations situations were told of, in order.
	notified []rez.SituationObservationRef
	// failSchedule fails the next check job's insertion.
	failSchedule bool
	// cancelled are the jobs cancelled, in order.
	cancelled []int64
	// verifications are the outcome verifications enqueued, in order.
	verifications []jobs.VerifyWatchOutcome
}

// newWatchServiceFixture is the watch service fixture, for the suites that test watches.
func (s *dbTestSuite) newWatchServiceFixture(ctx context.Context, tdb rez.Database) *watchServiceFixture {
	f := &watchServiceFixture{autoWatchDefinitionServiceFixture: s.newAutoWatchDefinitionServiceFixture(ctx, tdb), clock: test.NewClock(changesTestStart)}
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			switch args := args.(type) {
			case jobs.RunWatchChecks:
				if f.failSchedule {
					f.failSchedule = false
					return nil, errors.New("insert failed")
				}
				f.scheduled = append(f.scheduled, args)
			case jobs.ExpireWatchReadClaim:
				f.expiryChecks = append(f.expiryChecks, args)
			case jobs.SettleWatchRetryHold:
				f.holdWakeUps = append(f.holdWakeUps, args)
			case jobs.ProcessSituationObservation:
				f.notified = append(f.notified, args.Ref)
			case jobs.VerifyWatchOutcome:
				f.verifications = append(f.verifications, args)
			}
			return &rivertype.JobInsertResult{Job: &rivertype.JobRow{}}, nil
		}).
		Maybe()
	jobService.EXPECT().
		Cancel(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, jobID int64) error {
			f.cancelled = append(f.cancelled, jobID)
			return nil
		}).
		Maybe()
	f.watchService = NewWatchService(f.tdb, f.clock, jobService, f.service, f.installations)
	return f
}

// phase records one phase of checkout's deployment id to production, and its watches.
func (f *watchServiceFixture) phase(ctx context.Context, id, status string, at time.Time) *ent.ChangePoint {
	deployment := testDeployment{id: id, service: "checkout", environment: "production", status: status, at: at}
	point := f.changes.deploy(ctx, deployment)
	f.s.Require().NoError(f.watchService.CreateWatches(ctx, point.ID))
	return point
}

// enableNotices enables the watch's notices as an admin.
func (f *watchServiceFixture) enableNotices(ctx context.Context, config *ent.AutoWatchDefinition) {
	_, setErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(ctx), config.ID, awd.ModeNoticesEnabled)
	f.s.Require().NoError(setErr)
}

// regressionRates reads a 2% baseline before changesAt(10), where the tests' deployments finish, and 8% after it,
// except the recovery rates by minute from changesAt(0) once the evaluation ends at changesAt(70).
func (f *watchServiceFixture) regressionRates(recovery func(minute int) float64) {
	f.reader.readBuckets = f.s.scriptedBuckets(func(start time.Time) bucketCounts {
		minute := int(start.Sub(f.s.changesAt(0)) / time.Minute)
		switch {
		case minute < 10:
			return bucketCounts{requests: 1000, errors: 20}
		case minute >= 70 && recovery != nil:
			return bucketCounts{requests: 1000, errors: 1000 * recovery(minute)}
		}
		return bucketCounts{requests: 1000, errors: 80}
	})
}

func (f *watchServiceFixture) finding(ctx context.Context, watch *ent.Watch) *ent.WatchFinding {
	finding, queryErr := f.watchService.watchFinding(ctx, f.tdb.Client(ctx), watch.ID)
	f.s.Require().NoError(queryErr)
	return finding
}

func (f *watchServiceFixture) watchesOf(ctx context.Context, point *ent.ChangePoint) []*ent.Watch {
	query := f.tdb.Client(ctx).Watch.Query().
		Where(wch.ChangePointID(point.ID))
	found, queryErr := query.All(ctx)
	f.s.Require().NoError(queryErr)
	return found
}

func (f *watchServiceFixture) onlyWatch(ctx context.Context, point *ent.ChangePoint) *ent.Watch {
	found := f.watchesOf(ctx, point)
	f.s.Require().Len(found, 1)
	return found[0]
}

// readAt reads the watch's due buckets at the time as a direct owner, which records a failed read, and returns the
// watch as stored.
func (f *watchServiceFixture) readAt(ctx context.Context, watch *ent.Watch, at time.Time) *ent.Watch {
	f.clock.Set(at)
	f.s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, rez.WatchCheckOwner{}))
	return f.tdb.Client(ctx).Watch.GetX(ctx, watch.ID)
}

// jobAttempt is the attempt of a check job with the ID, of the three a check job has.
func (f *watchServiceFixture) jobAttempt(jobID int64, attempt int) rez.WatchCheckOwner {
	return rez.WatchCheckOwner{JobID: &jobID, Attempt: attempt, MaxAttempts: 3}
}

func (f *watchServiceFixture) buckets(ctx context.Context, watch *ent.Watch, phase wcr.Phase) []*ent.WatchCheckResult {
	query := f.tdb.Client(ctx).WatchCheckResult.Query().
		Where(wcr.WatchID(watch.ID), wcr.PhaseEQ(phase)).
		Order(wcr.ByBucketStart(), wcr.ByID())
	buckets, queryErr := query.All(ctx)
	f.s.Require().NoError(queryErr)
	return buckets
}

// judged are what the watch's results of the phase showed when it assessed them, in order.
func (f *watchServiceFixture) judged(ctx context.Context, watch *ent.Watch, phase wcr.Phase) []watches.CheckStatus {
	query := f.tdb.Client(ctx).WatchCheckResult.Query().
		Where(wcr.WatchID(watch.ID)).
		Order(wcr.ByBucketStart(), wcr.ByID())
	results, queryErr := query.All(ctx)
	f.s.Require().NoError(queryErr)
	stored := f.tdb.Client(ctx).Watch.GetX(ctx, watch.ID)
	judged := watches.JudgeErrorRatio(stored.Check.Thresholds(), stored.EvalEnd, results)
	var statuses []watches.CheckStatus
	for i, result := range judged.Results {
		if result.Phase == phase {
			statuses = append(statuses, judged.Judgments[i].Status)
		}
	}
	return statuses
}

// bucketCounts is a bucket's requests and errors, or a bucket with no request series.
type bucketCounts struct {
	requests, errors float64
	missing          bool
}

// scriptedBuckets answers bucket reads with the counts of each bucket by its start.
func (s *dbTestSuite) scriptedBuckets(counts func(start time.Time) bucketCounts) func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
	return func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		result := &integrations.WatchBucketReadResult{
			RequestRead: &integrations.ReadRecord{Query: "requests", ExploreURL: "https://metrics.example/explore"},
			ErrorRead:   &integrations.ReadRecord{Query: "errors"},
		}
		for start := params.Start; start.Before(params.End); start = start.Add(5 * time.Minute) {
			c := counts(start)
			result.Buckets = append(result.Buckets, integrations.WatchBucketCounts{
				Start: start, End: start.Add(5 * time.Minute), Requests: c.requests, Errors: c.errors, Missing: c.missing,
			})
		}
		return result, nil
	}
}

func (s *WatchServiceSuite) TestWatchComparesEvaluationBucketsWithTheBaseline() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	// A 1% baseline; after the deployment a clear bucket, a qualifying one, one with no request series, then
	// two qualifying buckets in a row.
	evaluation := map[int64]bucketCounts{
		s.changesAt(0).Unix():  {requests: 1000, errors: 10},
		s.changesAt(5).Unix():  {requests: 1000, errors: 40},
		s.changesAt(10).Unix(): {missing: true},
		s.changesAt(15).Unix(): {requests: 1000, errors: 40},
		s.changesAt(20).Unix(): {requests: 800, errors: 30},
	}
	f.reader.readBuckets = s.scriptedBuckets(func(start time.Time) bucketCounts {
		if counts, scripted := evaluation[start.Unix()]; scripted {
			return counts
		}
		return bucketCounts{requests: 1000, errors: 10}
	})

	f.clock.Set(s.changesAt(11))
	// Both phases are recorded before the watches are.
	started := testDeployment{id: "d-1", service: "checkout", environment: "production", status: projections.DeploymentStatusStarted, at: s.changesAt(0)}
	f.changes.deploy(ctx, started)
	deployment := f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))
	watch := f.onlyWatch(ctx, deployment)
	s.Equal(wch.WindowKindStartAndFinish, *watch.WindowKind)
	s.True(s.changesAt(-60).Equal(watch.BaselineStart))
	s.True(s.changesAt(70).Equal(watch.EvalEnd), "the evaluation runs an hour past the finish")
	s.Equal(wch.ModeShadow, watch.Mode)

	watch = f.readAt(ctx, watch, s.changesAt(2))
	watch = f.readAt(ctx, watch, s.changesAt(7))
	watch = f.readAt(ctx, watch, s.changesAt(80))

	s.Require().Len(f.reader.bucketReads, 4, "the baseline hour is one read, then each due run of evaluation buckets, then the recovery the confirmation made due")
	baselineRead := f.reader.bucketReads[0]
	s.True(s.changesAt(-60).Equal(baselineRead.Start))
	s.True(s.changesAt(0).Equal(baselineRead.End))
	s.Equal("prometheus:metrics", baselineRead.Datasource, "reads are bound to the verified datasource")
	s.True(s.changesAt(5).Equal(f.reader.bucketReads[1].End))
	s.True(s.changesAt(70).Equal(f.reader.bucketReads[2].End))
	s.True(s.changesAt(75).Equal(f.reader.bucketReads[3].End))

	baseline := f.buckets(ctx, watch, wcr.PhaseBaseline)
	s.Len(baseline, 12)
	evaluated := f.judged(ctx, watch, wcr.PhaseEvaluation)
	s.Require().Len(evaluated, 14)
	s.Equal([]watches.CheckStatus{
		watches.CheckClear,
		watches.CheckQualifying,
		watches.CheckMissing,
		watches.CheckQualifying,
		watches.CheckQualifying,
		watches.CheckClear,
	}, evaluated[:6], "a bucket with no request series is never counted as traffic, and breaks the streak")

	s.Equal(schematypes.WatchStatusRegression, watch.Status)
	s.Require().NotNil(watch.ConfirmedAt)
	s.True(s.changesAt(25).Equal(*watch.ConfirmedAt), "the second consecutive qualifying bucket confirms")
	s.Equal(8, watch.ReadsConsumed)
	s.Require().NotNil(watch.FirstReadAt)
	s.True(s.changesAt(2).Equal(*watch.FirstReadAt))

	reads := f.tdb.Client(ctx).ProviderRead.Query().Where(providerread.ToolName(watchReadTool)).AllX(ctx)
	s.Require().Len(reads, 4)
	for _, read := range reads {
		s.Nil(read.AgentSessionID, "a watch read belongs to no agent session")
		s.Equal(providerread.StatusSucceeded, read.Status)
	}
	s.Equal(baseline[0].ProviderReadID, baseline[11].ProviderReadID, "buckets filled from one read share it")
	detail, detailErr := f.watchService.GetWatch(ctx, watch.ID)
	s.Require().NoError(detailErr)
	evidence := detail.Evidence[*baseline[0].ProviderReadID]
	s.Require().NotNil(evidence.Requests, "the read's queries are its results' evidence")
	s.Equal("https://metrics.example/explore", evidence.Requests.ExploreURL)

	dueTimes := make([]time.Time, len(f.scheduled))
	for i, scheduled := range f.scheduled {
		dueTimes[i] = scheduled.DueAt.UTC()
	}
	s.Equal([]time.Time{s.changesAt(11), s.changesAt(7), s.changesAt(12), s.changesAt(82)}, dueTimes,
		"the watch recorded after its baseline was due is checked at once, then each read schedules the next due bucket, after the ingestion delay, then the regression's next recovery bucket")
}

func (s *WatchServiceSuite) TestLateStartAndDuplicateEventsKeepTheWatch() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))

	deployment := f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))
	created := f.onlyWatch(ctx, deployment)
	s.Equal(wch.WindowKindFinishOnly, *created.WindowKind)
	s.True(s.changesAt(-50).Equal(created.BaselineStart), "a finish alone places the baseline before the finish")
	s.True(s.changesAt(10).Equal(created.EvalStart))

	f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))
	f.phase(ctx, "d-1", projections.DeploymentStatusStarted, s.changesAt(0))

	watch := f.onlyWatch(ctx, deployment)
	s.Equal(created.ID, watch.ID, "duplicate and late events reuse the watch")
	s.Equal(wch.WindowKindFinishOnly, *watch.WindowKind)
	s.True(created.BaselineStart.Equal(watch.BaselineStart), "a late start changes no window")
	s.True(created.EvalEnd.Equal(watch.EvalEnd))
	detail, getErr := f.watchService.GetWatch(ctx, watch.ID)
	s.Require().NoError(getErr)
	details := detail.Watch.Edges.ChangePoint.Edges.DeploymentDetails
	s.Require().NotNil(details.StartedAt)
	s.True(s.changesAt(0).Equal(*details.StartedAt), "the watch shows the late start from the deployment")
}

func (s *WatchServiceSuite) TestEditingADefinitionLeavesEarlierWatchesOnTheirScopeAndCheck() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	checkoutID := f.serviceID(ctx, "checkout")
	config := f.scoped(ctx, rez.WatchScopeParams{EntityID: &checkoutID})
	earlier := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
	s.Equal(&checkoutID, earlier.KnowledgeEntityID, "a watch has its definition's scope when it is created")
	s.Equal(&f.production, earlier.EnvironmentID, "with the deployment's environment, which the definition omits")

	params := rez.UpdateAutoWatchDefinitionParams{
		Title: config.Title,
		Scope: rez.WatchScopeParams{EnvironmentID: &f.production},
		Check: s.watchCheck(f.reader.intg.ID, "http_server_requests_total"),
	}
	moved, moveErr := f.service.UpdateAutoWatchDefinition(ctx, config.ID, params)
	s.Require().NoError(moveErr)
	s.Nil(moved.KnowledgeEntityID)

	detail, getErr := f.watchService.GetWatch(ctx, earlier.ID)
	s.Require().NoError(getErr)
	s.Equal(&checkoutID, detail.Watch.KnowledgeEntityID, "the earlier watch keeps its original scope")
	s.Equal("http_requests_total", detail.Watch.Check.ProviderRead.ErrorRatio.RequestMetric, "and its check")
	later := f.onlyWatch(ctx, f.phase(ctx, "d-2", projections.DeploymentStatusSucceeded, s.changesAt(20)))
	s.Nil(later.KnowledgeEntityID)
	s.Equal(&f.production, later.EnvironmentID)
	s.Equal("http_server_requests_total", later.Check.ProviderRead.ErrorRatio.RequestMetric)
}

// standalone creates a standalone watch of checkout from start to end, read with steady healthy traffic.
func (f *watchServiceFixture) standalone(ctx context.Context, start, end time.Time) *ent.Watch {
	f.reader.readBuckets = f.s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: 10}
	})
	checkoutID := f.serviceID(ctx, "checkout")
	params := rez.CreateWatchParams{
		StartsAt: start,
		EndsAt:   end,
		Scope:    rez.WatchScopeParams{EntityID: &checkoutID},
		Check:    f.s.watchCheck(f.reader.intg.ID, "http_requests_total"),
	}
	created, createErr := f.watchService.CreateWatch(ctx, params)
	f.s.Require().NoError(createErr)
	return created
}

func (s *WatchServiceSuite) TestAStandaloneWatchRunsWithoutADefinitionOrChange() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	checkoutID := f.serviceID(ctx, "checkout")

	created := f.standalone(ctx, s.changesAt(0), s.changesAt(30))
	s.Nil(created.AutoWatchDefinitionID)
	s.Nil(created.ChangePointID)
	s.Nil(created.WindowKind)
	s.Equal(wch.ModeShadow, created.Mode, "a standalone watch runs with notices off")
	s.Equal(&checkoutID, created.KnowledgeEntityID)
	s.Nil(created.EnvironmentID)
	s.True(s.changesAt(-60).Equal(created.BaselineStart), "its baseline is the hour before its start")
	s.True(s.changesAt(30).Equal(created.EvalEnd))
	read := created.Check.ProviderRead
	s.Equal("prometheus:metrics", read.Datasource, "its check is frozen as a definition's watch freezes it")
	s.Equal(string(rez.WatchReadEligible), read.ReadEligibility)
	s.Require().Len(f.scheduled, 1)
	s.True(s.changesAt(2).Equal(f.scheduled[0].DueAt))

	watch := f.readAt(ctx, created, s.changesAt(28))
	s.Len(f.reader.bucketReads, 2, "the baseline, then the evaluation buckets due")
	s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), 5)
	s.Equal(schematypes.WatchStatusWatching, watch.Status)
	last := f.scheduled[len(f.scheduled)-1]
	s.True(s.changesAt(30).Equal(last.DueAt), "a last bucket due after the end is settled at the end")

	watch = f.readAt(ctx, watch, s.changesAt(32))
	s.Len(f.reader.bucketReads, 2, "no read starts after the end")
	s.Equal(schematypes.WatchStatusClear, watch.Status)

	detail, getErr := f.watchService.GetWatch(ctx, watch.ID)
	s.Require().NoError(getErr)
	s.Nil(detail.Watch.Edges.ChangePoint)
	s.Len(detail.Watch.Edges.CheckResults, 17)
	listed, listErr := f.watchService.ListWatches(ctx, rez.ListWatchesParams{EntityID: &checkoutID})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Equal(watch.ID, listed.Data[0].ID)

	scope := rez.WatchScopeParams{EntityID: &checkoutID}
	check := s.watchCheck(f.reader.intg.ID, "http_requests_total")
	invalid := []rez.CreateWatchParams{
		{EndsAt: s.changesAt(100), Scope: scope, Check: check},
		{StartsAt: s.changesAt(40), EndsAt: s.changesAt(40), Scope: scope, Check: check},
		{StartsAt: s.changesAt(40), EndsAt: s.changesAt(47), Scope: scope, Check: check},
		{StartsAt: s.changesAt(40), EndsAt: s.changesAt(100), Check: check},
		{StartsAt: s.changesAt(40), EndsAt: s.changesAt(100), Scope: scope, Check: s.watchCheck(f.reader.intg.ID, failingWatchMetric)},
	}
	for _, params := range invalid {
		_, createErr := f.watchService.CreateWatch(ctx, params)
		s.Equal(errs.CodeInvalidInput, errs.CodeOf(createErr),
			"a watch needs a start, an end after its first bucket is due, a scope and a check that reads")
	}
	_, shortErr := f.watchService.CreateWatch(ctx, rez.CreateWatchParams{StartsAt: s.changesAt(40), EndsAt: s.changesAt(48), Scope: scope, Check: check})
	s.NoError(shortErr, "an end after the first bucket is due leaves time to read it")
}

func (s *WatchServiceSuite) TestALongerStandaloneWatchReadsPastTheDeploymentReadCap() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)

	watch := f.standalone(ctx, s.changesAt(0), s.changesAt(600))
	s.Equal(242, watch.Check.ProviderRead.Thresholds.MaxReads, "the budget covers the baseline and every bucket")
	s.Greater(watch.Check.ProviderRead.Thresholds.MaxReads, watches.MaxReads)
	for minute := 7; minute < 600; minute += 5 {
		watch = f.readAt(ctx, watch, s.changesAt(minute))
	}

	s.Equal(240, watch.ReadsConsumed, "a read for the baseline and one for each bucket due before the end")
	evaluated := f.judged(ctx, watch, wcr.PhaseEvaluation)
	s.Require().Len(evaluated, 119)
	for _, status := range evaluated {
		s.Equal(watches.CheckClear, status)
	}
}

func (s *WatchServiceSuite) TestEndingOrStoppingStartsNoFinalRead() {
	s.Run("a stop ends the watch at once and repeating it changes nothing", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		watch := f.readAt(ctx, f.standalone(ctx, s.changesAt(0), s.changesAt(60)), s.changesAt(12))
		reads := len(f.reader.bucketReads)

		f.clock.Set(s.changesAt(14))
		stopped, stopErr := f.watchService.StopWatch(ctx, watch.ID, "the rollout was reverted")
		s.Require().NoError(stopErr)
		s.Require().NotNil(stopped.EndsAt)
		s.True(s.changesAt(14).Equal(*stopped.EndsAt))
		s.Equal("the rollout was reverted", *stopped.StopReason)
		s.Equal(schematypes.WatchStatusClear, stopped.Status, "the stop settles its assessment from the recorded buckets")
		scheduled := len(f.scheduled)

		watch = f.readAt(ctx, stopped, s.changesAt(30))
		s.Len(f.reader.bucketReads, reads, "no read starts after the stop")
		s.Len(f.scheduled, scheduled, "a settled watch schedules no other check")
		s.Equal(schematypes.WatchStatusClear, watch.Status)

		f.clock.Set(s.changesAt(40))
		again, againErr := f.watchService.StopWatch(ctx, watch.ID, "again")
		s.Require().NoError(againErr)
		s.True(s.changesAt(14).Equal(*again.EndsAt))
		s.Equal("the rollout was reverted", *again.StopReason)
	})

	s.Run("a read that crosses the end starts no other read", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		watch := f.standalone(ctx, s.changesAt(0), s.changesAt(60))
		healthy := f.reader.readBuckets
		// The read starts shortly before the end and returns after it, within its claim.
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			f.clock.Set(s.changesAt(60).Add(10 * time.Second))
			return healthy(params)
		}

		watch = f.readAt(ctx, watch, s.changesAt(60).Add(-10*time.Second))
		s.Len(f.reader.bucketReads, 1, "the baseline read finished past the end, and the evaluation read did not start")
		s.Len(f.buckets(ctx, watch, wcr.PhaseBaseline), 12, "the read that started records its buckets")
		s.Empty(f.buckets(ctx, watch, wcr.PhaseEvaluation))
		s.Equal(schematypes.WatchStatusUnassessable, watch.Status, "the recorded results settle it at once")
		scheduled := len(f.scheduled)

		f.readAt(ctx, watch, s.changesAt(70))
		s.Len(f.reader.bucketReads, 1)
		s.Len(f.scheduled, scheduled, "nothing remains to schedule")
	})

	s.Run("a finish after a stop leaves the watch ended", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		watch := f.provisionalWatch(ctx, func(int) float64 { return 0.02 })
		watch = f.readAt(ctx, watch, s.changesAt(12))
		reads := len(f.reader.bucketReads)
		f.clock.Set(s.changesAt(14))
		_, stopErr := f.watchService.StopWatch(ctx, watch.ID, "the rollout was reverted")
		s.Require().NoError(stopErr)

		watch = f.finish(ctx, watch, s.changesAt(32), s.changesAt(40))
		s.False(watch.EvalEndProvisional, "the finish still corrects the windows")
		s.True(s.changesAt(14).Equal(*watch.EndsAt), "but the watch stays ended")
		s.NotEqual(schematypes.WatchStatusWatching, watch.Status)

		f.readAt(ctx, watch, s.changesAt(100))
		s.Len(f.reader.bucketReads, reads, "no read starts after the stop")
	})

	s.Run("a deployment first recorded at its watch's end creates no watch", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		f.define(ctx, f.serviceID(ctx, "checkout"))
		scheduled := len(f.scheduled)

		f.clock.Set(watches.DeploymentEnd(watches.DefaultThresholds(), s.changesAt(70)))
		deployment := f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))
		f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))
		s.Empty(f.watchesOf(ctx, deployment), "the deployment is recorded without a watch, also when its event is replayed")
		s.Len(f.scheduled, scheduled, "and no check is scheduled")
		s.Empty(f.reader.bucketReads)
	})
}

// matchThen is the definition service, running then once, after the first match.
type matchThen struct {
	*AutoWatchDefinitionService
	then func()
}

func (m *matchThen) MatchAutoWatchDefinitions(ctx context.Context, changePointID uuid.UUID) ([]rez.AutoWatchMatch, error) {
	matches, matchErr := m.AutoWatchDefinitionService.MatchAutoWatchDefinitions(ctx, changePointID)
	if then := m.then; then != nil {
		m.then = nil
		then()
	}
	return matches, matchErr
}

func (s *WatchServiceSuite) TestADefinitionChangedAfterAMatchCreatesNoWatchFromIt() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	config := f.define(ctx, f.serviceID(ctx, "checkout"))
	earlier := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusStarted, s.changesAt(0)))
	s.True(earlier.EvalEndProvisional)

	staging := f.changes.stagingEnvironment(ctx)
	moveToStaging := func() {
		params := rez.UpdateAutoWatchDefinitionParams{
			Title: config.Title,
			Scope: rez.WatchScopeParams{EnvironmentID: &staging},
			Check: s.watchCheck(f.reader.intg.ID, "http_requests_total"),
		}
		_, moveErr := f.service.UpdateAutoWatchDefinition(ctx, config.ID, params)
		s.Require().NoError(moveErr)
	}
	racing := NewWatchService(f.tdb, f.clock, f.watchService.jobs, &matchThen{AutoWatchDefinitionService: f.service, then: moveToStaging}, f.installations)
	deployment := testDeployment{id: "d-2", service: "checkout", environment: "production", status: projections.DeploymentStatusStarted, at: s.changesAt(5)}
	point := f.changes.deploy(ctx, deployment)

	s.Require().Error(racing.CreateWatches(ctx, point.ID), "a match made before the scope changed fails the event")
	s.Empty(f.watchesOf(ctx, point))
	s.Require().NoError(racing.CreateWatches(ctx, point.ID))
	s.Empty(f.watchesOf(ctx, point), "the retried event matches the definition as it is now")

	f.clock.Set(s.changesAt(40))
	finished := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(30)))
	s.Equal(earlier.ID, finished.ID)
	s.False(finished.EvalEndProvisional, "the finish resolves a watch its definition no longer matches")
	s.Equal(earlier.EnvironmentID, finished.EnvironmentID, "and keeps its frozen scope")
	s.Equal(earlier.KnowledgeEntityID, finished.KnowledgeEntityID)
	s.Equal(earlier.Check, finished.Check, "and check")
	s.Require().NotNil(finished.EndsAt)
	s.True(watches.DeploymentEnd(finished.Check.Thresholds(), s.changesAt(90)).Equal(*finished.EndsAt),
		"the running watch ends after its corrected evaluation")
}

func (s *WatchServiceSuite) TestDelayedFinishExtendsAStartOnlyWatch() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	f.reader.readBuckets = s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: 10}
	})

	deployment := f.phase(ctx, "d-1", projections.DeploymentStatusStarted, s.changesAt(0))
	watch := f.onlyWatch(ctx, deployment)
	s.Equal(wch.WindowKindStartOnly, *watch.WindowKind)
	s.True(watch.EvalEndProvisional)
	s.True(s.changesAt(70).Equal(watch.EvalEnd), "ten minutes of rollout and an hour of watch")
	watch = f.readAt(ctx, watch, s.changesAt(75))
	s.Equal(schematypes.WatchStatusClear, watch.Status, "the provisional window is read out")
	scheduled := len(f.scheduled)

	f.clock.Set(s.changesAt(76))
	f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(32))
	extended := f.onlyWatch(ctx, deployment)
	s.False(extended.EvalEndProvisional)
	s.True(s.changesAt(92).Equal(extended.EvalEnd), "an hour past the finish, exactly")
	s.True(watch.BaselineStart.Equal(extended.BaselineStart))
	s.Equal(schematypes.WatchStatusWatching, extended.Status)
	s.Require().Len(f.scheduled, scheduled+1, "the finish schedules the buckets it adds")
	s.True(s.changesAt(77).Equal(f.scheduled[scheduled].DueAt))

	extended = f.readAt(ctx, extended, s.changesAt(100))
	last := f.reader.bucketReads[len(f.reader.bucketReads)-1]
	s.True(s.changesAt(70).Equal(last.Start))
	s.True(s.changesAt(90).Equal(last.End), "the partial bucket before the exact end is not read")
	s.Len(f.buckets(ctx, extended, wcr.PhaseEvaluation), 18)
	s.Equal(schematypes.WatchStatusClear, extended.Status)
}

func (s *WatchServiceSuite) TestEarlyFinishLeavesProvisionalBucketsOutsideTheEvaluation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	// The two buckets after an hour past the start would confirm a regression.
	f.reader.readBuckets = s.scriptedBuckets(func(start time.Time) bucketCounts {
		if !start.Before(s.changesAt(60)) && start.Before(s.changesAt(70)) {
			return bucketCounts{requests: 1000, errors: 100}
		}
		return bucketCounts{requests: 1000, errors: 10}
	})

	first := f.phase(ctx, "a", projections.DeploymentStatusStarted, s.changesAt(0))
	watch := f.readAt(ctx, f.onlyWatch(ctx, first), s.changesAt(75))
	s.Equal(schematypes.WatchStatusRegression, watch.Status)
	// Its baseline starts at 65, inside the provisional evaluation and after the exact one.
	second := f.phase(ctx, "b", projections.DeploymentStatusStarted, s.changesAt(125))
	s.Equal([]uuid.UUID{second.ID}, f.onlyWatch(ctx, first).OverlappingChangePointIds)
	reads, scheduled := len(f.reader.bucketReads), len(f.scheduled)

	f.phase(ctx, "a", projections.DeploymentStatusSucceeded, s.changesAt(3))

	resolved := f.onlyWatch(ctx, first)
	s.True(s.changesAt(63).Equal(resolved.EvalEnd))
	s.Equal(schematypes.WatchStatusClear, resolved.Status, "buckets past the exact end count toward nothing")
	s.Nil(resolved.ConfirmedAt)
	s.Len(f.buckets(ctx, resolved, wcr.PhaseEvaluation), 14, "they stay recorded")
	s.Len(f.reader.bucketReads, reads, "nothing is read again")
	s.Len(f.scheduled, scheduled)
	s.Empty(resolved.OverlappingChangePointIds, "the shorter window no longer overlaps the later baseline")
	s.Empty(f.onlyWatch(ctx, second).OverlappingChangePointIds)
}

func (s *WatchServiceSuite) TestOverlappingDeploymentsAreFlaggedInBothWatches() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))

	first := f.phase(ctx, "a", projections.DeploymentStatusStarted, s.changesAt(0))
	f.phase(ctx, "a", projections.DeploymentStatusSucceeded, s.changesAt(5))
	second := f.phase(ctx, "b", projections.DeploymentStatusStarted, s.changesAt(20))
	f.phase(ctx, "b", projections.DeploymentStatusSucceeded, s.changesAt(25))

	firstWatch := f.onlyWatch(ctx, first)
	secondWatch := f.onlyWatch(ctx, second)
	s.True(s.changesAt(-40).Equal(secondWatch.BaselineStart), "the second baseline is the hour before its start")
	s.Equal([]uuid.UUID{second.ID}, firstWatch.OverlappingChangePointIds)
	s.Equal([]uuid.UUID{first.ID}, secondWatch.OverlappingChangePointIds)

	detail, getErr := f.watchService.GetWatch(ctx, secondWatch.ID)
	s.Require().NoError(getErr)
	s.Require().Len(detail.Overlapping, 1)
	s.Equal(firstWatch.ID, detail.Overlapping[0].ID)
}

// slowReads answers bucket reads as the read does, each taking readTime on the fixture's clock.
func (f *watchServiceFixture) slowReads(ctx context.Context, readTime time.Duration, read func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error)) {
	f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		f.clock.Advance(readTime)
		return read(params)
	}
}

// providerReadOf is the provider read the phase's first bucket was filled from.
func (f *watchServiceFixture) providerReadOf(ctx context.Context, watch *ent.Watch, phase wcr.Phase) *ent.ProviderRead {
	buckets := f.buckets(ctx, watch, phase)
	f.s.Require().NotEmpty(buckets)
	f.s.Require().NotNil(buckets[0].ProviderReadID)
	read := f.tdb.Client(ctx).ProviderRead.GetX(ctx, *buckets[0].ProviderReadID)
	f.s.Require().NotNil(read.FinishedAt)
	return read
}

func (s *WatchServiceSuite) TestTheFirstReadIsWhenTheFirstSuccessfulReadReturned() {
	healthy := s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: 10}
	})

	s.Run("a delayed check's baseline read is its first", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		f.define(ctx, f.serviceID(ctx, "checkout"))
		f.slowReads(ctx, 3*time.Second, healthy)
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))

		watch = f.readAt(ctx, watch, s.changesAt(17))
		baseline := f.providerReadOf(ctx, watch, wcr.PhaseBaseline)
		evaluation := f.providerReadOf(ctx, watch, wcr.PhaseEvaluation)
		s.True(s.changesAt(17).Add(3*time.Second).Equal(*baseline.FinishedAt), "the baseline read finished when it returned")
		s.True(s.changesAt(17).Add(6*time.Second).Equal(*evaluation.FinishedAt), "the evaluation read finished after it")
		s.Require().NotNil(watch.FirstReadAt)
		s.True(baseline.FinishedAt.Equal(*watch.FirstReadAt))

		watch = f.readAt(ctx, watch, s.changesAt(22))
		s.Require().NotNil(watch.FirstReadAt)
		s.True(baseline.FinishedAt.Equal(*watch.FirstReadAt), "a later read keeps the first")
	})

	s.Run("a failed baseline read on the last attempt leaves the first read to the evaluation", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		f.define(ctx, f.serviceID(ctx, "checkout"))
		calls := 0
		f.slowReads(ctx, 3*time.Second, func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			calls++
			if calls == 1 {
				partial := &integrations.WatchBucketReadResult{
					RequestRead:   &integrations.ReadRecord{Query: "requests"},
					FailureReason: integrations.WatchReadTimeout,
				}
				return partial, errors.New("read timed out")
			}
			return healthy(params)
		})
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))

		watch = f.readAt(ctx, watch, s.changesAt(17))
		baseline := f.providerReadOf(ctx, watch, wcr.PhaseBaseline)
		evaluation := f.providerReadOf(ctx, watch, wcr.PhaseEvaluation)
		s.Equal(providerread.StatusFailed, baseline.Status)
		s.True(s.changesAt(17).Add(3*time.Second).Equal(*baseline.FinishedAt), "the failed read finished when it returned")
		s.True(s.changesAt(17).Add(6 * time.Second).Equal(*evaluation.FinishedAt))
		s.Require().NotNil(watch.FirstReadAt)
		s.True(evaluation.FinishedAt.Equal(*watch.FirstReadAt), "only a successful read is the first")
		s.Equal(3, watch.ReadsConsumed, "the failed read's request query and both of the evaluation's are charged")
	})
}

func (s *WatchServiceSuite) TestWatchIsKeptWhenEveryReadFails() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	f.reader.readBuckets = func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		result := &integrations.WatchBucketReadResult{
			RequestRead:   &integrations.ReadRecord{Query: "requests"},
			FailureReason: integrations.WatchReadTimeout,
		}
		return result, errors.New("read timed out")
	}

	deployment := f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))
	watch := f.readAt(ctx, f.onlyWatch(ctx, deployment), s.changesAt(90))

	s.Equal(schematypes.WatchStatusUnassessable, watch.Status)
	s.Equal(2, watch.ReadsConsumed, "only the request queries were sent")
	s.Nil(watch.FirstReadAt)
	for _, phase := range []wcr.Phase{wcr.PhaseBaseline, wcr.PhaseEvaluation} {
		for _, bucket := range f.buckets(ctx, watch, phase) {
			s.Equal(wcr.StatusFailed, bucket.Status)
			s.Equal(schematypes.WatchCheckReason(integrations.WatchReadTimeout), *bucket.Reason)
			s.NotNil(bucket.ProviderReadID)
		}
	}
	reads := f.tdb.Client(ctx).ProviderRead.Query().Where(providerread.ToolName(watchReadTool)).AllX(ctx)
	s.Require().Len(reads, 2)
	for _, read := range reads {
		s.Equal(providerread.StatusFailed, read.Status)
		s.Equal("timeout", *read.Error)
	}
}

func (s *WatchServiceSuite) TestTransientReadFailureIsRetried() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	healthy := s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: 10}
	})
	failed := false
	f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
		if !failed {
			failed = true
			return nil, errors.New("read timed out")
		}
		return healthy(params)
	}
	watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
	f.clock.Set(s.changesAt(90))

	s.Require().Error(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)), "a failed baseline read fails the attempt")
	s.Empty(f.buckets(ctx, watch, wcr.PhaseBaseline), "and records nothing")

	s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)))
	watch = f.tdb.Client(ctx).Watch.GetX(ctx, watch.ID)
	s.Equal(schematypes.WatchStatusClear, watch.Status, "the retry reads the same buckets and assesses the watch")
	for _, bucket := range f.buckets(ctx, watch, wcr.PhaseBaseline) {
		s.Equal(wcr.StatusSucceeded, bucket.Status)
	}
}

func (s *WatchServiceSuite) TestFailedReadsBeforeTheLastAttempt() {
	healthy := s.scriptedBuckets(func(time.Time) bucketCounts {
		return bucketCounts{requests: 1000, errors: 10}
	})
	readOn := func(read func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error)) (context.Context, *watchServiceFixture, *ent.Watch) {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		f.define(ctx, f.serviceID(ctx, "checkout"))
		f.reader.readBuckets = read
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
		f.clock.Set(s.changesAt(90))
		return ctx, f, watch
	}

	s.Run("a failed evaluation read keeps the baseline read before it", func() {
		calls := 0
		ctx, f, watch := readOn(func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			calls++
			if calls != 2 {
				return healthy(params)
			}
			partial := &integrations.WatchBucketReadResult{
				RequestRead:   &integrations.ReadRecord{Query: "requests"},
				FailureReason: integrations.WatchReadTimeout,
			}
			return partial, errors.New("read timed out")
		})
		scheduled := len(f.scheduled)

		s.Require().Error(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		s.Equal(2, calls, "the baseline was read before the evaluation failed")
		baselineRead := f.providerReadOf(ctx, watch, wcr.PhaseBaseline)
		s.Equal(providerread.StatusSucceeded, baselineRead.Status)
		for _, bucket := range f.buckets(ctx, watch, wcr.PhaseBaseline) {
			s.Equal(wcr.StatusSucceeded, bucket.Status)
			s.Equal(baselineRead.ID, *bucket.ProviderReadID, "the baseline is linked to its evidence")
		}
		s.Empty(f.buckets(ctx, watch, wcr.PhaseEvaluation), "the failed evaluation buckets stay missing")
		failedRead := f.tdb.Client(ctx).ProviderRead.Query().
			Where(providerread.ToolName(watchReadTool), providerread.StatusEQ(providerread.StatusFailed)).
			OnlyX(ctx)
		s.Equal("timeout", *failedRead.Error, "the failed read's query is recorded")
		stored := f.stored(ctx, watch)
		s.Equal(3, stored.ReadsConsumed, "the baseline's two queries and the failed read's request query are charged")
		s.Zero(stored.ReadsReserved)
		s.Nil(stored.ReadClaimID)
		s.Require().NotNil(stored.FirstReadAt)
		s.True(baselineRead.FinishedAt.Equal(*stored.FirstReadAt))
		s.Equal(int64(1), *stored.ReadJobID, "the watch is held for the job's retry")
		s.Equal(wch.RetryPhaseEvaluation, *stored.RetryPhase)
		s.True(s.changesAt(10).Equal(*stored.RetryRangeStart))
		s.True(s.changesAt(70).Equal(*stored.RetryRangeEnd))
		s.Len(f.scheduled, scheduled, "no check competes with the retry")

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)))
		s.Require().Len(f.reader.bucketReads, 3)
		s.True(s.changesAt(10).Equal(f.reader.bucketReads[2].Start), "the retry reads only the evaluation")
		s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), 12)
		retried := f.stored(ctx, watch)
		s.Equal(5, retried.ReadsConsumed)
		s.Nil(retried.RetryUntil, "the retry's success clears the hold")
		s.Equal(schematypes.WatchStatusClear, retried.Status)
	})

	s.Run("a changed datasource is recorded at once", func() {
		ctx, f, watch := readOn(func(integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			return nil, fmt.Errorf("read: %w", integrations.ErrWatchDatasourceChanged)
		})

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		baseline := f.buckets(ctx, watch, wcr.PhaseBaseline)
		s.Require().NotEmpty(baseline)
		for _, bucket := range baseline {
			s.Equal(wcr.StatusFailed, bucket.Status)
			s.Equal(schematypes.WatchReasonDatasourceChanged, *bucket.Reason)
		}
	})
}

func (s *WatchServiceSuite) TestWatchShowsAlertFiringsDuringItsWindows() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	// The episode opens before the baseline; another of its instances fires inside the windows, and a third after.
	f.fireAlert(ctx, "before", s.changesAt(-90))
	f.fireAlert(ctx, "inside", s.changesAt(20))
	f.fireAlert(ctx, "after", s.changesAt(75))
	deployment := f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10))

	detail, getErr := f.watchService.GetWatch(ctx, f.onlyWatch(ctx, deployment).ID)
	s.Require().NoError(getErr)
	s.Require().Len(detail.Alerts, 1)
	firing := detail.Alerts[0]
	s.True(s.changesAt(20).Equal(firing.FiredAt))
	s.True(firing.Edges.Episode.StartedAt.Before(detail.Watch.BaselineStart), "the episode began before the windows")
	s.Equal("HighErrorRate", firing.Edges.Episode.Edges.AlertDefinition.Title)
}

// fireAlert projects a firing instance of the HighErrorRate alert, which observes checkout in production.
func (f *watchServiceFixture) fireAlert(ctx context.Context, instanceID string, at time.Time) {
	checkout := projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "webhook",
			ProviderNamespace: "webhook-installation",
			ResourceRef:       "service:checkout",
		},
		Category:    kne.CategoryContainer,
		Kind:        "service",
		DisplayName: "checkout",
		LinkingAttributes: projections.LinkingAttributes{
			projections.LinkingAttributeServiceName: "checkout",
		},
	}
	alert := projections.AlertInstanceEventAttributes{
		Title:            "HighErrorRate",
		State:            projections.AlertStateFiring,
		InstanceID:       instanceID,
		Severity:         "critical",
		StartedAt:        at,
		ObservedEntities: []projections.EntityObservation{checkout},
		EnvironmentScope: f.changes.envScope(ctx, testDeployment{}),
	}
	event := &ent.NormalizedEvent{
		Provider:            "alertmanager",
		ProviderNamespace:   "alertmanager-installation",
		ProviderResourceRef: "HighErrorRate",
		ProviderEventSource: "alerts",
		Kind:                projections.KindAlertInstance,
		OccurredAt:          at,
	}
	event.Attributes = f.deploys.encode(alert)
	f.changes.project(ctx, event)
}

func (s *WatchServiceSuite) TestFirstConfirmationRecordsTheNoticeDecision() {
	s.Run("a notices-enabled watch's regression records one allowed finding", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		config := f.define(ctx, f.serviceID(ctx, "checkout"))
		f.enableNotices(ctx, config)
		f.regressionRates(nil)

		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
		s.Equal(wch.ModeNoticesEnabled, watch.Mode)
		watch = f.readAt(ctx, watch, s.changesAt(17))
		s.Nil(f.finding(ctx, watch), "a confirmation needs two qualifying buckets")
		watch = f.readAt(ctx, watch, s.changesAt(22))

		finding := f.finding(ctx, watch)
		s.Require().NotNil(finding)
		s.Equal(wfd.NoticeAllowed, finding.Notice)
		s.True(s.changesAt(20).Equal(finding.ConfirmedAt))
		s.Equal(schematypes.WatchStatusRegression, watch.Status)
		s.True(s.changesAt(20).Equal(*watch.ConfirmedAt))
		s.Equal(config.KnowledgeEntityID, watch.KnowledgeEntityID, "the watch has its definition's scope")
		s.Equal([]rez.SituationObservationRef{{WatchFindingID: finding.ID}}, f.notified)

		f.readAt(ctx, watch, s.changesAt(30))
		f.readAt(ctx, watch, s.changesAt(30))
		s.Equal(finding.ID, f.finding(ctx, watch).ID, "later and repeated checks decide nothing again")
		s.Len(f.notified, 1, "an unchanged assessment tells situations nothing")
		s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), 3, "a repeated check records no result twice")
	})

	s.Run("a definition in shadow at confirmation suppresses that regression's notice for good", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		config := f.define(ctx, f.serviceID(ctx, "checkout"))
		f.enableNotices(ctx, config)
		f.regressionRates(nil)
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))

		_, setErr := f.service.SetAutoWatchDefinitionMode(f.adminContext(ctx), config.ID, awd.ModeShadow)
		s.Require().NoError(setErr)
		watch = f.readAt(ctx, watch, s.changesAt(22))
		finding := f.finding(ctx, watch)
		s.Require().NotNil(finding)
		s.Equal(wfd.SuppressionReasonDefinitionShadow, *finding.SuppressionReason)

		f.enableNotices(ctx, config)
		watch = f.readAt(ctx, watch, s.changesAt(100))
		s.Equal(finding.ID, f.finding(ctx, watch).ID)
		s.Equal(wfd.NoticeSuppressed, f.finding(ctx, watch).Notice, "re-enabling notices leaves the decision as recorded")
		s.Empty(f.notified)
	})

	s.Run("a definition disabled by archiving its environment suppresses the notice", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		config := f.define(ctx, f.serviceID(ctx, "checkout"))
		f.enableNotices(ctx, config)
		f.regressionRates(nil)
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))

		environments := NewEnvironmentService(f.tdb, f.clock, f.installations)
		s.Require().NoError(environments.ArchiveEnvironment(ctx, f.production))
		watch = f.readAt(ctx, watch, s.changesAt(100))

		s.True(watch.Status.Confirmed())
		s.Equal(wfd.SuppressionReasonDefinitionDisabled, *f.finding(ctx, watch).SuppressionReason)
	})
}

func (s *WatchServiceSuite) TestADelayedRunReadsTheRecoveryItsConfirmationMakesDue() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	f.deploy(ctx, "setup", "checkout", nil)
	f.define(ctx, f.serviceID(ctx, "checkout"))
	f.regressionRates(func(int) float64 { return 0.022 })
	watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
	deadline := watches.RecoveryDeadline(watches.RecoveryEndsAt(watch.Check.Thresholds(), s.changesAt(20)))
	s.Require().True(deadline.Before(*watch.EndsAt))

	// The first run starts only at the deadline of the regression its evaluation results confirm.
	watch = f.readAt(ctx, watch, deadline)

	s.True(s.changesAt(20).Equal(*watch.ConfirmedAt))
	s.NotEmpty(f.buckets(ctx, watch, wcr.PhaseRecovery), "the due recovery is read before the deadline settles it")
	s.Equal(schematypes.WatchStatusRecovered, watch.Status)
	s.True(s.changesAt(80).Equal(*watch.RegressionFinishedAt))
}

func (s *WatchServiceSuite) TestARecoveryReadFailingAtTheDeadlineDefersSettlement() {
	// failedAtTheDeadline is a notices-enabled watch whose regression confirms at changesAt(20) and recovers from
	// the evaluation end at changesAt(70), first checked at its recovery deadline by job 1, whose recovery read
	// fails while failing is set.
	failedAtTheDeadline := func() (context.Context, *watchServiceFixture, *ent.Watch, *bool) {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		f.enableNotices(ctx, f.define(ctx, f.serviceID(ctx, "checkout")))
		f.regressionRates(func(int) float64 { return 0.022 })
		scripted := f.reader.readBuckets
		failing := true
		f.reader.readBuckets = func(params integrations.WatchBucketReadParams) (*integrations.WatchBucketReadResult, error) {
			if failing && !params.Start.Before(s.changesAt(70)) {
				partial := &integrations.WatchBucketReadResult{
					RequestRead:   &integrations.ReadRecord{Query: "requests"},
					FailureReason: integrations.WatchReadTimeout,
				}
				return partial, errors.New("read timed out")
			}
			return scripted(params)
		}
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
		f.clock.Set(watches.RecoveryDeadline(watches.RecoveryEndsAt(watch.Check.Thresholds(), s.changesAt(20))))

		s.Require().Error(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 1)))
		watch = f.stored(ctx, watch)
		s.Require().Equal(schematypes.WatchStatusRegression, watch.Status, "the confirmation stays active past its deadline")
		s.Require().Nil(watch.RegressionFinishedAt)
		s.Require().True(s.changesAt(20).Equal(*watch.ConfirmedAt))
		s.Require().NotNil(f.finding(ctx, watch))
		s.Require().Len(f.notified, 1, "the confirmation is published")
		s.Require().Empty(f.verifications, "an unsettled assessment is not verified")
		s.Require().Empty(f.buckets(ctx, watch, wcr.PhaseRecovery))
		return ctx, f, watch, &failing
	}
	// unverified asserts the regression went unverified at its cap and its outcome is verified.
	unverified := func(ctx context.Context, f *watchServiceFixture, watch *ent.Watch) {
		stored := f.stored(ctx, watch)
		s.Equal(schematypes.WatchStatusRecoveryUnverified, stored.Status)
		s.True(s.changesAt(260).Equal(*stored.RegressionFinishedAt))
		s.Nil(stored.RetryUntil)
		s.Len(f.verifications, 1)
	}

	s.Run("the retry records the recovery", func() {
		ctx, f, watch, failing := failedAtTheDeadline()
		*failing = false

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)))
		watch = f.stored(ctx, watch)
		s.Equal(schematypes.WatchStatusRecovered, watch.Status)
		s.True(s.changesAt(80).Equal(*watch.RegressionFinishedAt))
		s.True(s.changesAt(20).Equal(*watch.ConfirmedAt), "the original confirmation is kept")
		s.Len(f.verifications, 1)
	})

	s.Run("a final failure settles it", func() {
		ctx, f, watch, _ := failedAtTheDeadline()

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 3)))
		unverified(ctx, f, watch)
	})

	s.Run("the cutoff settles it without another read", func() {
		ctx, f, watch, _ := failedAtTheDeadline()
		reads := len(f.reader.bucketReads)

		f.clock.Set(*watch.RetryUntil)
		s.Require().NoError(f.watchService.settleRetryHoldAtCutoff(ctx, f.holdWakeUps[0]))
		s.Len(f.reader.bucketReads, reads)
		unverified(ctx, f, watch)
		for _, bucket := range f.buckets(ctx, watch, wcr.PhaseRecovery) {
			s.Equal(schematypes.WatchCheckReason(integrations.WatchReadTimeout), *bucket.Reason)
		}
	})

	s.Run("an exhausted budget settles it", func() {
		ctx, f, watch, failing := failedAtTheDeadline()
		*failing = false
		reads := len(f.reader.bucketReads)
		f.tdb.Client(ctx).Watch.UpdateOneID(watch.ID).
			SetReadsConsumed(watch.Check.Thresholds().MaxReads - 1).
			ExecX(ctx)

		s.Require().NoError(f.watchService.RunWatchChecks(ctx, watch.ID, f.jobAttempt(1, 2)))
		s.Len(f.reader.bucketReads, reads, "the retry's read would pass the limit")
		unverified(ctx, f, watch)
	})

	s.Run("a stop settles it", func() {
		ctx, f, watch, _ := failedAtTheDeadline()

		_, stopErr := f.watchService.StopWatch(ctx, watch.ID, "the rollout was reverted")
		s.Require().NoError(stopErr)
		unverified(ctx, f, watch)
	})
}

func (s *WatchServiceSuite) TestRecoveryFollowsTheWatchsResults() {
	newRegression := func(recovery func(minute int) float64) (context.Context, *watchServiceFixture, *ent.Watch) {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		f.deploy(ctx, "setup", "checkout", nil)
		f.enableNotices(ctx, f.define(ctx, f.serviceID(ctx, "checkout")))
		f.regressionRates(recovery)
		watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, s.changesAt(10)))
		// The evaluation ends at changesAt(70); reading past it confirms the regression.
		watch = f.readAt(ctx, watch, s.changesAt(72))
		s.Require().Equal(schematypes.WatchStatusRegression, watch.Status)
		return ctx, f, watch
	}

	s.Run("two buckets within tolerance recover it", func() {
		// 2% baseline: tolerance is 2.5%. 3.5% is below twice the baseline but not recovered.
		rates := map[int]float64{70: 0.08, 75: 0.035, 80: 0.022}
		ctx, f, watch := newRegression(func(minute int) float64 {
			if rate, scripted := rates[minute]; scripted {
				return rate
			}
			return 0.022
		})
		revision := watch.AssessmentRevision

		watch = f.readAt(ctx, watch, s.changesAt(84))
		s.Equal([]watches.CheckStatus{watches.CheckElevated, watches.CheckElevated},
			f.judged(ctx, watch, wcr.PhaseRecovery), "recovery buckets continue the same series")
		s.Equal(schematypes.WatchStatusRegression, watch.Status)
		s.Equal(revision, watch.AssessmentRevision, "an unchanged assessment keeps its revision")

		watch = f.readAt(ctx, watch, s.changesAt(94))
		s.Equal(schematypes.WatchStatusRecovered, watch.Status)
		s.Require().NotNil(watch.RegressionFinishedAt)
		s.True(s.changesAt(90).Equal(*watch.RegressionFinishedAt), "it finished at the end of the second recovered bucket")
		s.Equal(revision+1, watch.AssessmentRevision)
		s.Len(f.notified, 2, "situations are told it was confirmed and that it recovered")

		scheduled := len(f.scheduled)
		f.readAt(ctx, watch, s.changesAt(200))
		s.Len(f.buckets(ctx, watch, wcr.PhaseRecovery), 4, "a recovered regression reads no more recovery buckets")
		s.Len(f.scheduled, scheduled)
	})

	s.Run("staying elevated to the cap leaves it unverified", func() {
		ctx, f, watch := newRegression(func(int) float64 { return 0.04 })

		watch = f.readAt(ctx, watch, s.changesAt(270))
		s.Equal(schematypes.WatchStatusRecoveryUnverified, watch.Status)
		s.Require().NotNil(watch.RegressionFinishedAt)
		s.True(s.changesAt(260).Equal(*watch.RegressionFinishedAt), "it finished at its recovery cap")
		recovery := f.buckets(ctx, watch, wcr.PhaseRecovery)
		s.Len(recovery, 38, "recovery buckets run from the evaluation end to four hours after confirmation")
		s.True(s.changesAt(255).Equal(recovery[len(recovery)-1].BucketStart))
	})
}

// provisionalWatch is the watch of a notices-enabled watch for a deployment of checkout started at changesAt(0)
// with no finish yet, so its evaluation provisionally ends at changesAt(70). rate is the error rate by minute from
// changesAt(0); the baseline before it is 2%.
func (f *watchServiceFixture) provisionalWatch(ctx context.Context, rate func(minute int) float64) *ent.Watch {
	f.deploy(ctx, "setup", "checkout", nil)
	f.enableNotices(ctx, f.define(ctx, f.serviceID(ctx, "checkout")))
	f.reader.readBuckets = f.s.scriptedBuckets(func(start time.Time) bucketCounts {
		minute := int(start.Sub(f.s.changesAt(0)) / time.Minute)
		if minute < 0 {
			return bucketCounts{requests: 1000, errors: 20}
		}
		return bucketCounts{requests: 1000, errors: 1000 * rate(minute)}
	})
	watch := f.onlyWatch(ctx, f.phase(ctx, "d-1", projections.DeploymentStatusStarted, f.s.changesAt(0)))
	f.s.Require().True(watch.EvalEndProvisional)
	return watch
}

// finish records checkout's finish at the time, read at now.
func (f *watchServiceFixture) finish(ctx context.Context, watch *ent.Watch, finishedAt, now time.Time) *ent.Watch {
	f.clock.Set(now)
	f.phase(ctx, "d-1", projections.DeploymentStatusSucceeded, finishedAt)
	return f.tdb.Client(ctx).Watch.GetX(ctx, watch.ID)
}

func (s *WatchServiceSuite) TestRecoveryFollowsTheFinalEvaluation() {
	// The regression confirms at changesAt(10), within the hour every finish keeps; the rate recovers from
	// changesAt(90).
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	watch := f.provisionalWatch(ctx, func(minute int) float64 {
		if minute < 90 {
			return 0.08
		}
		return 0.022
	})
	watch = f.readAt(ctx, watch, s.changesAt(72))
	s.Require().NotNil(f.finding(ctx, watch), "the first confirmation decides the finding")
	watch = f.readAt(ctx, watch, s.changesAt(84))
	s.Empty(f.buckets(ctx, watch, wcr.PhaseRecovery), "no recovery is read while the finish may move the evaluation")

	watch = f.finish(ctx, watch, s.changesAt(30), s.changesAt(85))
	s.True(s.changesAt(90).Equal(watch.EvalEnd))
	watch = f.readAt(ctx, watch, s.changesAt(99))
	watch = f.readAt(ctx, watch, s.changesAt(104))
	recovery := f.buckets(ctx, watch, wcr.PhaseRecovery)
	s.Require().NotEmpty(recovery)
	s.True(s.changesAt(90).Equal(recovery[0].BucketStart), "recovery starts at the final evaluation end")
	s.Equal(schematypes.WatchStatusRecovered, watch.Status)
	s.True(s.changesAt(100).Equal(*watch.RegressionFinishedAt))
}

func (s *WatchServiceSuite) TestALateFinishCorrectsTheAssessmentAndKeepsTheDecision() {
	// The rate rises at changesAt(60), so the streak confirms at changesAt(70) under the provisional end.
	lateRegression := func(minute int) float64 {
		if minute < 60 {
			return 0.02
		}
		return 0.08
	}

	s.Run("a finish that excludes the confirming buckets clears the assessment", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		watch := f.provisionalWatch(ctx, lateRegression)
		watch = f.readAt(ctx, watch, s.changesAt(72))
		s.Equal(schematypes.WatchStatusRegression, watch.Status)
		finding := f.finding(ctx, watch)
		s.Require().NotNil(finding, "the first confirmation decides at once")
		s.Equal(wfd.NoticeAllowed, finding.Notice)
		s.Len(f.notified, 1)
		recorded := len(f.buckets(ctx, watch, wcr.PhaseEvaluation))
		reads := len(f.reader.bucketReads)

		watch = f.finish(ctx, watch, s.changesAt(1), s.changesAt(73))
		s.Equal(schematypes.WatchStatusClear, watch.Status, "the evaluation ends before the confirming streak")
		s.Nil(watch.ConfirmedAt)
		s.Len(f.buckets(ctx, watch, wcr.PhaseEvaluation), recorded, "the correction keeps every result")
		s.Len(f.reader.bucketReads, reads, "the correction reassesses without a read")
		kept := f.finding(ctx, watch)
		s.Equal(finding.ID, kept.ID)
		s.True(s.changesAt(70).Equal(kept.ConfirmedAt), "the finding keeps its first confirmation")
		s.Equal(wfd.NoticeAllowed, kept.Notice)
		s.Len(f.notified, 2, "situations are told the assessment changed")
	})

	s.Run("a finish that keeps the streak keeps the regression", func() {
		ctx, tdb := s.SetupTestDatabase()
		f := s.newWatchServiceFixture(ctx, tdb)
		watch := f.provisionalWatch(ctx, lateRegression)
		watch = f.readAt(ctx, watch, s.changesAt(72))
		finding := f.finding(ctx, watch)
		s.Require().NotNil(finding)

		watch = f.finish(ctx, watch, s.changesAt(30), s.changesAt(73))
		s.Equal(schematypes.WatchStatusRegression, watch.Status)
		s.True(s.changesAt(70).Equal(*watch.ConfirmedAt))
		s.Equal(finding.ID, f.finding(ctx, watch).ID)
		s.Len(f.notified, 1, "an unchanged assessment tells situations nothing")
	})
}

func (s *WatchServiceSuite) TestRecoveryCapIsKeptWithoutAFinish() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	watch := f.provisionalWatch(ctx, func(int) float64 { return 0.08 })
	watch = f.readAt(ctx, watch, s.changesAt(75))
	s.Require().NotNil(f.finding(ctx, watch))
	s.Require().NotEmpty(f.scheduled)
	s.True(s.changesAt(252).Equal(f.scheduled[len(f.scheduled)-1].DueAt), "with no bucket due, the job runs at the cap's deadline")
	reads := len(f.reader.bucketReads)

	watch = f.readAt(ctx, watch, s.changesAt(252))
	s.Equal(schematypes.WatchStatusRecoveryUnverified, watch.Status, "the deadline settles it")
	s.True(s.changesAt(250).Equal(*watch.RegressionFinishedAt))
	s.Len(f.reader.bucketReads, reads, "the deadline needs no read")
}

func (s *WatchServiceSuite) TestRecoveryCapIsKeptWhileALateFinishExtendsTheEvaluation() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	watch := f.provisionalWatch(ctx, func(int) float64 { return 0.08 })
	watch = f.readAt(ctx, watch, s.changesAt(75))
	s.Require().NotNil(f.finding(ctx, watch))

	// The finish arrives after the cap's deadline and places the evaluation end past it.
	watch = f.finish(ctx, watch, s.changesAt(240), s.changesAt(255))
	s.True(s.changesAt(300).Equal(watch.EvalEnd))
	s.Equal(schematypes.WatchStatusRecoveryUnverified, watch.Status, "the cap does not wait for the evaluation")
	s.True(s.changesAt(250).Equal(*watch.RegressionFinishedAt))

	evaluated := len(f.buckets(ctx, watch, wcr.PhaseEvaluation))
	watch = f.readAt(ctx, watch, s.changesAt(302))
	s.Greater(len(f.buckets(ctx, watch, wcr.PhaseEvaluation)), evaluated, "the evaluation is still read to its end")
	s.Empty(f.buckets(ctx, watch, wcr.PhaseRecovery))
}

func (s *WatchServiceSuite) TestFinishPredatingFrozenStartKeepsConfirmingEvidenceAndFinding() {
	// The confirming streak lands at the end of the first hour ([50, 60)), so any finish predating the frozen
	// start would trim or invert the window without the one-hour floor.
	ctx, tdb := s.SetupTestDatabase()
	f := s.newWatchServiceFixture(ctx, tdb)
	watch := f.provisionalWatch(ctx, func(minute int) float64 {
		if minute >= 50 {
			return 0.08
		}
		return 0.02
	})
	watch = f.readAt(ctx, watch, s.changesAt(72))
	finding := f.finding(ctx, watch)
	s.Require().NotNil(finding, "a streak ending within the first hour is decided before the finish arrives")
	s.True(s.changesAt(60).Equal(finding.ConfirmedAt))
	s.Len(f.notified, 1)

	// A skewed finish reports a timestamp 90 minutes before the frozen evaluation start.
	skewedFinish := s.changesAt(-90)
	watch = f.finish(ctx, watch, skewedFinish, s.changesAt(73))
	s.False(watch.EvalEndProvisional)
	s.True(s.changesAt(0).Equal(watch.EvalStart))
	s.True(s.changesAt(60).Equal(watch.EvalEnd), "the final evaluation keeps at least one hour from the frozen start")
	s.Equal(schematypes.WatchStatusRegression, watch.Status)
	s.Require().NotNil(watch.ConfirmedAt)
	s.True(s.changesAt(60).Equal(*watch.ConfirmedAt))

	detail, getErr := f.watchService.GetWatch(ctx, watch.ID)
	s.Require().NoError(getErr)
	details := detail.Watch.Edges.ChangePoint.Edges.DeploymentDetails
	s.Require().NotNil(details.FinishedAt)
	s.True(skewedFinish.Equal(*details.FinishedAt), "the recorded provider finish timestamp is preserved")
	s.Require().NotNil(detail.Watch.Edges.Finding)
	s.Equal(finding.ID, detail.Watch.Edges.Finding.ID)
	s.Len(f.notified, 1)

	// Replaying the finish event and a bucket read keeps the single finding without notifying again.
	watch = f.finish(ctx, watch, skewedFinish, s.changesAt(74))
	watch = f.readAt(ctx, watch, s.changesAt(75))
	s.True(s.changesAt(60).Equal(watch.EvalEnd))
	s.Equal(finding.ID, f.finding(ctx, watch).ID)
	s.Len(f.notified, 1)
}
