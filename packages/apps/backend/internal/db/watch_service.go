package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/alertdefinition"
	"github.com/rezible/rezible/ent/alertepisode"
	"github.com/rezible/rezible/ent/alertinstance"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	wch "github.com/rezible/rezible/ent/watch"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/messages"
	"github.com/rezible/rezible/pkg/watches"
)

// watchReadTool names a watch's provider reads, which no agent makes.
const watchReadTool = "watch_check"

type WatchService struct {
	db           rez.Database
	clock        rez.Clock
	jobs         rez.JobService
	definitions  rez.AutoWatchDefinitionService
	integrations rez.InstalledIntegrationGetter
}

var _ rez.WatchService = (*WatchService)(nil)

func NewWatchService(db rez.Database, clock rez.Clock, js rez.JobService, definitions rez.AutoWatchDefinitionService, installed rez.InstalledIntegrationGetter) *WatchService {
	return &WatchService{db: db, clock: clock, jobs: js, definitions: definitions, integrations: installed}
}

func (s *WatchService) MessageHandlers() []rez.MessageEventHandler {
	return []rez.MessageEventHandler{
		messages.NewEventHandler("db.WatchService.onDeploymentRecorded", s.onDeploymentRecorded),
	}
}

func (s *WatchService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorker(river.WorkFunc(func(ctx context.Context, job *river.Job[jobs.RunWatchChecks]) error {
			return s.RunWatchChecks(ctx, job.Args.WatchID, job.Attempt >= job.MaxAttempts)
		})),
	}
}

func (s *WatchService) onDeploymentRecorded(ctx context.Context, ev *rez.EventOnDeploymentRecorded) error {
	return s.CreateWatches(ctx, ev.ChangePointID)
}

func (s *WatchService) CreateWatches(ctx context.Context, changePointID uuid.UUID) error {
	queryDetails := s.db.Client(ctx).DeploymentChangeDetails.Query().
		Where(dcd.ChangePointID(changePointID)).
		WithChangePoint()
	details, detailsErr := queryDetails.Only(ctx)
	if detailsErr != nil {
		if ent.IsNotFound(detailsErr) {
			return nil
		}
		return fmt.Errorf("get deployment details: %w", detailsErr)
	}
	matches, matchErr := s.definitions.MatchAutoWatchDefinitions(ctx, changePointID)
	if matchErr != nil {
		return fmt.Errorf("match watches: %w", matchErr)
	}
	matched := make([]uuid.UUID, 0, len(matches))
	for _, match := range matches {
		if recordErr := s.recordDeploymentWatch(ctx, details, match.Definition.ID, &match); recordErr != nil {
			return recordErr
		}
		matched = append(matched, match.Definition.ID)
	}
	// A watch whose enabled definition no longer matches the deployment, its scope having changed since, still
	// follows the deployment's finish.
	queryUnmatched := s.db.Client(ctx).Watch.Query().
		Where(
			wch.ChangePointID(changePointID),
			wch.AutoWatchDefinitionIDNotIn(matched...),
			wch.HasAutoWatchDefinitionWith(awd.DisabledAtIsNil()),
		).
		Select(wch.FieldAutoWatchDefinitionID)
	unmatched, unmatchedErr := queryUnmatched.All(ctx)
	if unmatchedErr != nil {
		return fmt.Errorf("query unmatched watches: %w", unmatchedErr)
	}
	for _, watch := range unmatched {
		if recordErr := s.recordDeploymentWatch(ctx, details, *watch.AutoWatchDefinitionID, nil); recordErr != nil {
			return recordErr
		}
	}
	return nil
}

// recordDeploymentWatch extends the provisional evaluation end of the deployment's watch of the definition once the finish
// is known, or creates the watch from the definition's match, when there is one. details is loaded with its change
// point.
func (s *WatchService) recordDeploymentWatch(ctx context.Context, details *ent.DeploymentChangeDetails, definitionID uuid.UUID, match *rez.AutoWatchMatch) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// A merge locks an entity before re-pointing the definitions and watches scoped to it. Key-share locking the
		// matched scope's entity before the definition keeps that order, so a merge waits for the watch to commit
		// and then re-points it.
		if match != nil && match.Definition.KnowledgeEntityID != nil {
			if _, lockErr := ent.ResolveKnowledgeEntityID(ctx, tx, *match.Definition.KnowledgeEntityID); lockErr != nil {
				return fmt.Errorf("lock watch scope entity: %w", lockErr)
			}
		}
		// Two deployments' watches of one definition created at once would each miss the other's overlap, and a
		// deployment's duplicate events would race to create its watch. Locking the definition's row serializes
		// the watches of one definition. It is taken before the watch's row lock, the order in which a check run
		// takes them.
		lockDefinition := tx.AutoWatchDefinition.Query().
			Where(awd.ID(definitionID)).
			WithObservationSource().
			ForUpdate()
		locked, lockErr := lockDefinition.Only(ctx)
		if lockErr != nil {
			return fmt.Errorf("lock auto watch definition: %w", lockErr)
		}
		// A finish resolving the watch decides from its end whether it still runs. Locking the watch's row orders
		// that with a stop or a check run, which lock it too.
		queryExisting := tx.Watch.Query().
			Where(wch.ChangePointID(details.ChangePointID), wch.AutoWatchDefinitionID(definitionID)).
			ForUpdate()
		existing, existingErr := queryExisting.Only(ctx)
		if existingErr != nil {
			if !ent.IsNotFound(existingErr) {
				return fmt.Errorf("query watch: %w", existingErr)
			}
		}
		if existing != nil {
			// The watch keeps the scope and check it was created with, whatever the definition has now.
			return s.resolveDeploymentWatch(ctx, tx, locked, existing, details)
		}
		// Only an enabled, verified definition creates a watch.
		if match == nil || locked.DisabledAt != nil || locked.VerifiedAt == nil {
			return nil
		}
		if !s.matchIsCurrent(match.Definition, locked) {
			// The definition's scope, check or verification changed after the match. Failing the deployment's
			// event retries it, matching the definition as it is now.
			return fmt.Errorf("auto watch definition %s changed after the deployment matched it", locked.ID)
		}

		windows, placed := watches.PlaceWindows(details.StartedAt, details.FinishedAt)
		if !placed {
			return nil
		}
		check := watches.WatchCheck(locked.Check, match.Datasource, match.Eligibility)
		// A deployment first recorded at or after its watch's end records the deployment and creates no watch.
		endsAt := watches.DeploymentEnd(check.Thresholds(), windows.EvalEnd)
		if watches.Ended(&endsAt, s.clock.Now()) {
			return nil
		}
		// The watch's scope is its definition's, with the deployment's environment, which the definition's names
		// when it names one.
		createWatch := tx.Watch.Create().
			SetChangePointID(details.ChangePointID).
			SetAutoWatchDefinitionID(locked.ID).
			SetEnvironmentID(details.Edges.ChangePoint.EnvironmentID).
			SetNillableKnowledgeEntityID(locked.KnowledgeEntityID).
			SetStartsAt(windows.EvalStart).
			SetEndsAt(endsAt).
			SetMode(wch.Mode(locked.Mode.String())).
			SetWindowKind(windows.Kind).
			SetBaselineStart(windows.BaselineStart).
			SetBaselineEnd(windows.BaselineEnd).
			SetEvalStart(windows.EvalStart).
			SetEvalEnd(windows.EvalEnd).
			SetEvalEndProvisional(windows.Provisional).
			SetCheck(check)
		watch, createErr := createWatch.Save(ctx)
		if createErr != nil {
			return fmt.Errorf("create watch: %w", createErr)
		}
		if overlapErr := s.reconcileOverlaps(ctx, tx, watch, nil); overlapErr != nil {
			return overlapErr
		}
		return s.scheduleNext(ctx, watch, nil)
	})
}

// matchIsCurrent is whether the definition, locked now, still has the scope, check and verification it had when
// the deployment matched it, from which the match placed it and decided whether it may read.
func (s *WatchService) matchIsCurrent(matched, locked *ent.AutoWatchDefinition) bool {
	sameVerification := (matched.VerifiedAt == nil) == (locked.VerifiedAt == nil) &&
		(matched.VerifiedAt == nil || matched.VerifiedAt.Equal(*locked.VerifiedAt)) &&
		matched.Verification.Datasource == locked.Verification.Datasource
	return watches.SameScope(matched.EnvironmentID, matched.KnowledgeEntityID, locked.EnvironmentID, locked.KnowledgeEntityID) &&
		matched.CheckRevision == locked.CheckRevision &&
		sameVerification
}

func (s *WatchService) CreateWatch(ctx context.Context, params rez.CreateWatchParams) (*ent.Watch, error) {
	// No read starts at or after the end, so a watch whose end comes before its first evaluation bucket is due
	// would evaluate nothing.
	switch {
	case params.StartsAt.IsZero():
		return nil, errs.New(errs.CodeInvalidInput, "Give the watch a start.")
	case !params.EndsAt.After(watches.BucketDue(params.StartsAt)):
		return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf("A watch ends more than %s after it starts, when its first bucket can be read.", watches.BucketSize+watches.IngestionDelay))
	case !params.EndsAt.After(s.clock.Now()):
		return nil, errs.New(errs.CodeInvalidInput, "The watch's end has passed.")
	}
	if scopeErr := watches.ValidateScope(params.Scope); scopeErr != nil {
		return nil, scopeErr
	}
	windows := watches.StandaloneWindows(params.StartsAt, params.EndsAt)
	// The check is resolved as a definition's watch resolves it, then given the budget its whole interval needs.
	check, checkErr := s.definitions.ResolveWatchCheck(ctx, params.Check)
	if checkErr != nil {
		return nil, checkErr
	}
	thresholds := check.Thresholds()
	thresholds.MaxReads = windows.ReadBudget()
	check.ProviderRead.Thresholds = &thresholds

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Watch, error) {
		scope, scopeErr := watchScopeLock{tx: tx}.lock(ctx, params.Scope)
		if scopeErr != nil {
			return nil, scopeErr
		}
		createWatch := tx.Watch.Create().
			SetNillableEnvironmentID(scope.EnvironmentID).
			SetNillableKnowledgeEntityID(scope.EntityID).
			SetStartsAt(params.StartsAt).
			SetEndsAt(params.EndsAt).
			SetMode(wch.ModeShadow).
			SetBaselineStart(windows.BaselineStart).
			SetBaselineEnd(windows.BaselineEnd).
			SetEvalStart(windows.EvalStart).
			SetEvalEnd(windows.EvalEnd).
			SetCheck(check)
		created, createErr := createWatch.Save(ctx)
		if createErr != nil {
			return nil, fmt.Errorf("create watch: %w", createErr)
		}
		if scheduleErr := s.scheduleNext(ctx, created, nil); scheduleErr != nil {
			return nil, scheduleErr
		}
		return created, nil
	})
}

func (s *WatchService) StopWatch(ctx context.Context, id uuid.UUID, reason string) (*ent.Watch, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, errs.New(errs.CodeInvalidInput, "Say why the watch is stopped.")
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Watch, error) {
		locked, definition, lockErr := s.lockWatch(ctx, tx, id)
		if lockErr != nil {
			return nil, lockErr
		}
		if locked == nil {
			return nil, errs.New(errs.CodeNotFound, "The watch does not exist.")
		}
		now := s.clock.Now()
		if watches.Ended(locked.EndsAt, now) {
			return locked, nil
		}
		stopWatch := tx.Watch.UpdateOne(locked).
			SetEndsAt(now).
			SetStopReason(reason)
		stopped, stopErr := stopWatch.Save(ctx)
		if stopErr != nil {
			return nil, fmt.Errorf("stop watch: %w", stopErr)
		}
		results, resultsErr := s.recordedResults(ctx, tx, stopped.ID)
		if resultsErr != nil {
			return nil, resultsErr
		}
		// The stop settles what the assessment left pending from the results recorded, without a read.
		assessed, assessErr := s.assess(ctx, tx, stopped, definition, results, watchReads{}, now)
		if assessErr != nil {
			return nil, assessErr
		}
		if scheduleErr := s.scheduleNext(ctx, assessed, results); scheduleErr != nil {
			return nil, scheduleErr
		}
		return assessed, nil
	})
}

// lockWatch locks the watch for update, after taking a shared lock on its definition; nil when the watch does not
// exist. A finding decided while its definition is disabled or switched back to shadow would record a decision the
// definition no longer allows, and one opened while its source's attention changes could be evaluated with the old
// attention and never be told of the change. Those writes lock the definition's row, so a shared lock on it holds
// the definition's state read here until the finding commits; checks of one definition's watches share it. It is
// taken before the watch's row lock, the order in which watch creation takes them. The watch's row lock serializes
// two checks of one watch, which would each read the same buckets and count the reads twice, and a stop or a
// timing correction with a check: a check holds it while it reads, so a stop waits for a read already started,
// which records its results before the end moves. The reads it holds the lock over are bounded by the provider's
// read timeout.
func (s *WatchService) lockWatch(ctx context.Context, tx *ent.Client, id uuid.UUID) (*ent.Watch, *ent.AutoWatchDefinition, error) {
	queryDefinitionID := tx.Watch.Query().
		Where(wch.ID(id)).
		Select(wch.FieldAutoWatchDefinitionID)
	unlocked, unlockedErr := queryDefinitionID.Only(ctx)
	if unlockedErr != nil {
		if ent.IsNotFound(unlockedErr) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("query watch: %w", unlockedErr)
	}
	var definition *ent.AutoWatchDefinition
	if definitionID := unlocked.AutoWatchDefinitionID; definitionID != nil {
		lockDefinition := tx.AutoWatchDefinition.Query().
			Where(awd.ID(*definitionID)).
			ForShare()
		locked, lockErr := lockDefinition.Only(ctx)
		if lockErr != nil {
			return nil, nil, fmt.Errorf("lock auto watch definition: %w", lockErr)
		}
		definition = locked
	}
	lockWatch := tx.Watch.Query().
		Where(wch.ID(id)).
		ForUpdate()
	locked, lockErr := lockWatch.Only(ctx)
	if lockErr != nil {
		return nil, nil, fmt.Errorf("lock watch: %w", lockErr)
	}
	return locked, definition, nil
}

// resolveDeploymentWatch replaces a provisional evaluation end with the exact one once the deployment's finish is known,
// earlier or later, and moves the end of a watch still running to follow it. A watch that has ended stays ended.
// Results already recorded past the exact end stay recorded but outside the evaluation, and are not read again.
// Every other window stays as the watch was created, so a late start changes no bucket. The watch is reassessed
// from its recorded results under the corrected windows, without a read. definition is the watch's, locked for
// update.
func (s *WatchService) resolveDeploymentWatch(ctx context.Context, tx *ent.Client, definition *ent.AutoWatchDefinition, watch *ent.Watch, details *ent.DeploymentChangeDetails) error {
	if !watch.EvalEndProvisional || details.FinishedAt == nil {
		return nil
	}
	now := s.clock.Now()
	evalEnd := watches.EvalEndAfterFinish(watch.EvalStart, *details.FinishedAt)
	resolve := tx.Watch.UpdateOne(watch).
		SetEvalEnd(evalEnd).
		SetEvalEndProvisional(false)
	if !watches.Ended(watch.EndsAt, now) {
		resolve.SetEndsAt(watches.DeploymentEnd(watch.Check.Thresholds(), evalEnd))
	}
	resolved, resolveErr := resolve.Save(ctx)
	if resolveErr != nil {
		return fmt.Errorf("resolve watch: %w", resolveErr)
	}
	if overlapErr := s.reconcileOverlaps(ctx, tx, resolved, watch.OverlappingChangePointIds); overlapErr != nil {
		return overlapErr
	}
	results, resultsErr := s.recordedResults(ctx, tx, resolved.ID)
	if resultsErr != nil {
		return resultsErr
	}
	assessed, assessErr := s.assess(ctx, tx, resolved, definition, results, watchReads{}, now)
	if assessErr != nil {
		return assessErr
	}
	return s.scheduleNext(ctx, assessed, results)
}

// reconcileOverlaps makes the watch's overlapping deployments, and each other watch's mark of this one, match the
// watches of the same definition whose windows overlap it now. previous are the deployments it overlapped before
// its windows changed, whose marks of it may no longer hold. watch is a deployment's watch.
func (s *WatchService) reconcileOverlaps(ctx context.Context, tx *ent.Client, watch *ent.Watch, previous []uuid.UUID) error {
	changePointID := *watch.ChangePointID
	queryOthers := tx.Watch.Query().
		Where(
			wch.AutoWatchDefinitionID(*watch.AutoWatchDefinitionID),
			wch.ChangePointIDNEQ(changePointID),
			wch.Or(
				wch.ChangePointIDIn(previous...),
				wch.And(wch.BaselineStartLT(watch.EvalEnd), wch.EvalEndGT(watch.BaselineStart)),
			),
		).
		Order(wch.ByEvalStart(), wch.ByID())
	others, othersErr := queryOthers.All(ctx)
	if othersErr != nil {
		return fmt.Errorf("query overlapping watches: %w", othersErr)
	}
	overlapping := []uuid.UUID{}
	for _, other := range others {
		overlaps := other.BaselineStart.Before(watch.EvalEnd) && other.EvalEnd.After(watch.BaselineStart)
		if overlaps {
			overlapping = append(overlapping, *other.ChangePointID)
		}
		marked := slices.Contains(other.OverlappingChangePointIds, changePointID)
		if overlaps == marked {
			continue
		}
		marks := slices.DeleteFunc(slices.Clone(other.OverlappingChangePointIds), func(id uuid.UUID) bool {
			return id == changePointID
		})
		if overlaps {
			marks = append(marks, changePointID)
		}
		markOther := tx.Watch.UpdateOne(other).
			SetOverlappingChangePointIds(marks)
		if markErr := markOther.Exec(ctx); markErr != nil {
			return fmt.Errorf("mark overlapping watch: %w", markErr)
		}
	}
	return tx.Watch.UpdateOne(watch).
		SetOverlappingChangePointIds(overlapping).
		Exec(ctx)
}

func (s *WatchService) recordedResults(ctx context.Context, tx *ent.Client, watchID uuid.UUID) ([]*ent.WatchCheckResult, error) {
	queryBuckets := tx.WatchCheckResult.Query().
		Where(wcr.WatchID(watchID)).
		Order(wcr.ByBucketStart(), wcr.ByID())
	buckets, queryErr := queryBuckets.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query watch check results: %w", queryErr)
	}
	return buckets, nil
}

// watchProgress is which of a watch's buckets are recorded. A watch whose assessment is a regression still
// watched for recovery also reads its recovery buckets once its evaluation is recorded and its end is exact:
// recovery follows the final evaluation, so none is read while the deployment's finish may still move it.
type watchProgress struct {
	watch    *ent.Watch
	baseline []time.Time
	eval     []time.Time
	recovery []time.Time
	// recoveryDeadline is when a regression's recovery is decided whatever has been read; nil without one.
	recoveryDeadline *time.Time
	recorded         map[wcr.Phase]map[int64]*ent.WatchCheckResult
}

func newWatchProgress(watch *ent.Watch, buckets []*ent.WatchCheckResult) *watchProgress {
	p := &watchProgress{
		watch:    watch,
		baseline: watches.BucketStarts(watch.BaselineStart, watch.BaselineEnd),
		eval:     watches.BucketStarts(watch.EvalStart, watch.EvalEnd),
		recorded: map[wcr.Phase]map[int64]*ent.WatchCheckResult{
			wcr.PhaseBaseline:   {},
			wcr.PhaseEvaluation: {},
			wcr.PhaseRecovery:   {},
		},
	}
	if watch.Status == schematypes.WatchStatusRegression && watch.ConfirmedAt != nil {
		p.watchRecovery(*watch.ConfirmedAt)
	}
	for _, bucket := range buckets {
		if recorded, tracked := p.recorded[bucket.Phase]; tracked {
			recorded[bucket.BucketStart.Unix()] = bucket
		}
	}
	return p
}

// watchRecovery tracks the recovery of a regression confirmed at the time: its deadline, and its buckets once the
// evaluation end is exact.
func (p *watchProgress) watchRecovery(confirmedAt time.Time) {
	watch := p.watch
	recoveryEndsAt := watches.RecoveryEndsAt(watch.Check.Thresholds(), confirmedAt)
	deadline := watches.RecoveryDeadline(recoveryEndsAt)
	p.recoveryDeadline = &deadline
	if !watch.EvalEndProvisional {
		p.recovery = watches.RecoveryStarts(watch.EvalStart, watch.EvalEnd, recoveryEndsAt)
	}
}

func (p *watchProgress) unrecorded(phase wcr.Phase, starts []time.Time) []time.Time {
	var missing []time.Time
	for _, start := range starts {
		if _, recorded := p.recorded[phase][start.Unix()]; !recorded {
			missing = append(missing, start)
		}
	}
	return missing
}

// baselineDue is the baseline buckets to read at now: all of them in one read, once the last is due.
func (p *watchProgress) baselineDue(now time.Time) []time.Time {
	missing := p.unrecorded(wcr.PhaseBaseline, p.baseline)
	if len(missing) == 0 || now.Before(watches.BucketDue(p.baseline[len(p.baseline)-1])) {
		return nil
	}
	return missing
}

// evalDue is the evaluation buckets due at now, oldest first; none until the baseline is recorded.
func (p *watchProgress) evalDue(now time.Time) []time.Time {
	if len(p.unrecorded(wcr.PhaseBaseline, p.baseline)) > 0 {
		return nil
	}
	var due []time.Time
	for _, start := range p.unrecorded(wcr.PhaseEvaluation, p.eval) {
		if now.Before(watches.BucketDue(start)) {
			break
		}
		due = append(due, start)
	}
	return due
}

// evalRecorded listed whether every baseline and evaluation bucket is recorded.
func (p *watchProgress) evalRecorded() bool {
	return len(p.unrecorded(wcr.PhaseBaseline, p.baseline)) == 0 &&
		len(p.unrecorded(wcr.PhaseEvaluation, p.eval)) == 0
}

// recoveryDue is the recovery buckets due at now, oldest first; none until the evaluation is recorded.
func (p *watchProgress) recoveryDue(now time.Time) []time.Time {
	if !p.evalRecorded() {
		return nil
	}
	var due []time.Time
	for _, start := range p.unrecorded(wcr.PhaseRecovery, p.recovery) {
		if now.Before(watches.BucketDue(start)) {
			break
		}
		due = append(due, start)
	}
	return due
}

// nextDue is when the watch next needs its check job: the earlier of when its next unrecorded bucket is due and a
// regression's recovery deadline, and no later than the watch's end, when what is still pending is settled without
// a read. False when nothing remains.
func (p *watchProgress) nextDue() (time.Time, bool) {
	dueAt, pending := p.nextBucketDue()
	if deadline := p.recoveryDeadline; deadline != nil && (!pending || deadline.Before(dueAt)) {
		dueAt, pending = *deadline, true
	}
	if end := p.watch.EndsAt; pending && end != nil && end.Before(dueAt) {
		dueAt = *end
	}
	return dueAt, pending
}

func (p *watchProgress) nextBucketDue() (time.Time, bool) {
	if len(p.unrecorded(wcr.PhaseBaseline, p.baseline)) > 0 {
		return watches.BucketDue(p.baseline[len(p.baseline)-1]), true
	}
	if missing := p.unrecorded(wcr.PhaseEvaluation, p.eval); len(missing) > 0 {
		return watches.BucketDue(missing[0]), true
	}
	if missing := p.unrecorded(wcr.PhaseRecovery, p.recovery); len(missing) > 0 {
		return watches.BucketDue(missing[0]), true
	}
	return time.Time{}, false
}

// scheduleNext schedules the job that reads the watch's next unrecorded bucket when it is due, or reassesses it at
// a regression's recovery deadline. Once the watch has ended it schedules only the settling of an assessment the
// end left pending, at the end.
func (s *WatchService) scheduleNext(ctx context.Context, watch *ent.Watch, buckets []*ent.WatchCheckResult) error {
	dueAt, pending := newWatchProgress(watch, buckets).nextDue()
	if watches.Ended(watch.EndsAt, s.clock.Now()) {
		unsettled := watch.Status == schematypes.WatchStatusWatching || watch.Status == schematypes.WatchStatusRegression
		dueAt, pending = *watch.EndsAt, unsettled
	}
	if !pending {
		return nil
	}
	args := jobs.RunWatchChecks{WatchID: watch.ID, DueAt: dueAt}
	if _, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: dueAt}); insertErr != nil {
		return fmt.Errorf("insert run watch checks job: %w", insertErr)
	}
	return nil
}

func (s *WatchService) RunWatchChecks(ctx context.Context, watchID uuid.UUID, lastAttempt bool) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		watch, definition, lockErr := s.lockWatch(ctx, tx, watchID)
		if lockErr != nil || watch == nil {
			return lockErr
		}
		buckets, bucketsErr := s.recordedResults(ctx, tx, watch.ID)
		if bucketsErr != nil {
			return bucketsErr
		}
		progress := newWatchProgress(watch, buckets)
		now := s.clock.Now()
		if now.Before(watch.StartsAt) && !watches.Ended(watch.EndsAt, now) {
			return s.scheduleNext(ctx, watch, buckets)
		}

		// A check starts only while the watch runs. Once it has ended, what its assessment left pending is
		// settled from the results recorded, without a final read.
		reads := watchReads{}
		for _, phase := range []wcr.Phase{wcr.PhaseBaseline, wcr.PhaseEvaluation, wcr.PhaseRecovery} {
			// A read already started may finish after the end, but none starts at or after it.
			if watches.Ended(watch.EndsAt, s.clock.Now()) {
				break
			}
			var due []time.Time
			switch phase {
			case wcr.PhaseBaseline:
				due = progress.baselineDue(now)
			case wcr.PhaseEvaluation:
				due = progress.evalDue(now)
			default:
				due = progress.recoveryDue(now)
			}
			if len(due) == 0 {
				continue
			}
			run := bucketRun{watch: watch, phase: phase, starts: due, readsUsed: watch.ReadsConsumed + reads.sent}
			read, readErr := s.readRun(ctx, tx, run, lastAttempt)
			if readErr != nil {
				return readErr
			}
			reads.sent += read.sent
			if read.succeeded && reads.firstAt == nil && watch.FirstReadAt == nil {
				finishedAt := read.finishedAt
				reads.firstAt = &finishedAt
			}
			saved, saveErr := s.saveResults(ctx, tx, run, read)
			if saveErr != nil {
				return saveErr
			}
			for _, bucket := range saved {
				progress.recorded[phase][bucket.BucketStart.Unix()] = bucket
			}
			buckets = append(buckets, saved...)
			// A delayed run whose evaluation results first confirm the regression reads the recovery buckets
			// already due before a passed deadline settles it.
			if phase == wcr.PhaseEvaluation && progress.recoveryDeadline == nil {
				confirmation, confirmErr := s.assessment(watch, buckets, now)
				if confirmErr != nil {
					return confirmErr
				}
				if confirmation.ConfirmedAt != nil {
					progress.watchRecovery(*confirmation.ConfirmedAt)
				}
			}
		}
		slices.SortFunc(buckets, watches.CompareResults)
		// The assessment is made as of the end of the reads, which may have crossed the watch's end. Without a read
		// it settles what a passed deadline or end decides.
		assessed, assessErr := s.assess(ctx, tx, watch, definition, buckets, reads, s.clock.Now())
		if assessErr != nil {
			return assessErr
		}
		return s.scheduleNext(ctx, assessed, buckets)
	})
}

// watchReads are the provider queries a check run sent, and when its first successful read returned when it was
// the watch's first.
type watchReads struct {
	sent    int
	firstAt *time.Time
}

// assessment is the watch's assessment of its results at now, by its check's kind.
func (s *WatchService) assessment(watch *ent.Watch, results []*ent.WatchCheckResult, now time.Time) (watches.Assessment, error) {
	check := watch.Check
	switch check.Kind {
	case schematypes.WatchCheckProviderRead:
		switch check.ProviderRead.Read {
		case schematypes.WatchReadErrorRatio:
			input := watches.AssessmentInput{
				Thresholds: check.Thresholds(),
				Windows:    watches.WatchWindows(watch),
				EndsAt:     watch.EndsAt,
				Results:    results,
				Now:        now,
			}
			return watches.AssessErrorRatio(input), nil
		}
	}
	return watches.Assessment{}, fmt.Errorf("watch %s has a check this version cannot assess", watch.ID)
}

// assess stores the watch's assessment of its recorded results, ordered by bucket start, at now, with the reads the
// caller made, raising its revision when the assessment changed, and returns the watch as stored. A regression
// confirmed for the first time records the watch's finding with its notice decision; an allowed finding tells
// situations of it and of every later change of the assessment. The watch is locked, and definition, nil for a
// standalone watch, is locked at least for share.
func (s *WatchService) assess(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, results []*ent.WatchCheckResult, reads watchReads, now time.Time) (*ent.Watch, error) {
	assessment, assessErr := s.assessment(watch, results, now)
	if assessErr != nil {
		return nil, assessErr
	}
	previous := watches.Assessment{Status: watch.Status, ConfirmedAt: watch.ConfirmedAt, RegressionFinishedAt: watch.RegressionFinishedAt}
	changed := !assessment.Equal(previous)
	saved := watch
	if changed || reads.sent > 0 || reads.firstAt != nil {
		update := tx.Watch.UpdateOne(watch).
			SetStatus(assessment.Status).
			SetNillableConfirmedAt(assessment.ConfirmedAt).
			SetNillableRegressionFinishedAt(assessment.RegressionFinishedAt).
			AddReadsConsumed(reads.sent).
			SetNillableFirstReadAt(reads.firstAt)
		if assessment.ConfirmedAt == nil {
			update.ClearConfirmedAt()
		}
		if assessment.RegressionFinishedAt == nil {
			update.ClearRegressionFinishedAt()
		}
		if changed {
			update.AddAssessmentRevision(1)
		}
		updated, saveErr := update.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save watch assessment: %w", saveErr)
		}
		saved = updated
	}
	if !changed {
		return saved, nil
	}

	finding, findingErr := s.watchFinding(ctx, tx, saved.ID)
	if findingErr != nil {
		return nil, findingErr
	}
	if finding == nil {
		if assessment.ConfirmedAt == nil {
			return saved, nil
		}
		decided, decideErr := s.decideFinding(ctx, tx, saved, definition, *assessment.ConfirmedAt)
		if decideErr != nil {
			return nil, decideErr
		}
		finding = decided
	}
	if finding.Notice != wfd.NoticeAllowed {
		return saved, nil
	}
	if notifyErr := s.notifyFinding(ctx, finding); notifyErr != nil {
		return nil, notifyErr
	}
	settled := func(status schematypes.WatchStatus) bool {
		return status == schematypes.WatchStatusRecovered || status == schematypes.WatchStatusRecoveryUnverified
	}
	if settled(assessment.Status) || settled(previous.Status) {
		args := jobs.VerifyWatchOutcome{WatchID: saved.ID}
		if _, insertErr := s.jobs.Insert(ctx, args, nil); insertErr != nil {
			return nil, fmt.Errorf("insert verify watch outcome job: %w", insertErr)
		}
	}
	return saved, nil
}

// watchFinding is the watch's finding, or nil.
func (s *WatchService) watchFinding(ctx context.Context, tx *ent.Client, watchID uuid.UUID) (*ent.WatchFinding, error) {
	finding, queryErr := tx.WatchFinding.Query().
		Where(wfd.WatchID(watchID)).
		Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query watch finding: %w", queryErr)
	}
	return finding, nil
}

// decideFinding records the finding of a watch's first confirmed regression with its notice decision, which no
// later change of the definition or correction of the watch's timing changes.
func (s *WatchService) decideFinding(ctx context.Context, tx *ent.Client, watch *ent.Watch, definition *ent.AutoWatchDefinition, confirmedAt time.Time) (*ent.WatchFinding, error) {
	notice, suppression := watches.NoticeDecision(watch, definition)
	createFinding := tx.WatchFinding.Create().
		SetWatchID(watch.ID).
		SetConfirmedAt(confirmedAt).
		SetNotice(notice).
		SetNillableSuppressionReason(suppression)
	finding, createErr := createFinding.Save(ctx)
	if createErr != nil {
		return nil, fmt.Errorf("create watch finding: %w", createErr)
	}
	return finding, nil
}

// notifyFinding tells situations that an allowed finding was decided or its watch's assessment changed.
func (s *WatchService) notifyFinding(ctx context.Context, finding *ent.WatchFinding) error {
	args := jobs.ProcessSituationObservation{Ref: rez.SituationObservationRef{WatchFindingID: finding.ID}}
	if _, insertErr := s.jobs.Insert(ctx, args, nil); insertErr != nil {
		return fmt.Errorf("insert process situation observation job: %w", insertErr)
	}
	return nil
}

// bucketRun is one phase's due buckets, read together.
type bucketRun struct {
	watch     *ent.Watch
	phase     wcr.Phase
	starts    []time.Time
	readsUsed int
}

func (r bucketRun) end() time.Time {
	return r.starts[len(r.starts)-1].Add(watches.BucketSize)
}

// runRead is what reading a run produced: counts by bucket start, or the reason every bucket failed.
type runRead struct {
	// reason is why every bucket failed when no counts were read.
	reason schematypes.WatchCheckReason
	counts map[int64]integrations.WatchBucketCounts
	// sent counts the provider queries sent, and readID records them with their queries and explore links.
	sent      int
	succeeded bool
	readID    *uuid.UUID
	// finishedAt is when the provider read returned, recorded with it.
	finishedAt time.Time
}

// readRun runs the watch's check over the run's buckets. The only kind of check is a provider read of the error
// ratio.
func (s *WatchService) readRun(ctx context.Context, tx *ent.Client, run bucketRun, lastAttempt bool) (*runRead, error) {
	check := run.watch.Check
	switch check.Kind {
	case schematypes.WatchCheckProviderRead:
		switch check.ProviderRead.Read {
		case schematypes.WatchReadErrorRatio:
			return s.readErrorRatio(ctx, tx, run, *check.ProviderRead, lastAttempt)
		}
	}
	return nil, fmt.Errorf("watch %s has a check this version cannot run", run.watch.ID)
}

// readErrorRatio reads the run's buckets in one range read, unless the watch could not read when it was created or
// used its read limit. A failed read, other than for a changed datasource, is returned as an error before anything
// is recorded unless it is the job's last attempt, so the job's retry reads the same buckets.
func (s *WatchService) readErrorRatio(ctx context.Context, tx *ent.Client, run bucketRun, check schematypes.WatchProviderReadCheck, lastAttempt bool) (*runRead, error) {
	switch eligibility := rez.WatchReadEligibility(check.ReadEligibility); {
	case eligibility != rez.WatchReadEligible:
		return &runRead{reason: schematypes.WatchCheckReason(eligibility)}, nil
	case run.readsUsed+watches.ReadsPerBucket > check.Thresholds.MaxReads:
		return &runRead{reason: schematypes.WatchReasonReadLimit}, nil
	}
	reader, lookupErr := integrations.LookupInstallationAs[integrations.WatchMetricReader](ctx, s.integrations, check.IntegrationID)
	if lookupErr != nil {
		reason := schematypes.WatchCheckReason(rez.WatchReadInstallationUnavailable)
		if errors.Is(lookupErr, errs.ErrNotFound) {
			reason = schematypes.WatchCheckReason(rez.WatchReadIntegrationRemoved)
		}
		return &runRead{reason: reason}, nil
	}

	params := integrations.WatchBucketReadParams{
		Definition: *check.ErrorRatio,
		Datasource: check.Datasource,
		Start:      run.starts[0],
		End:        run.end(),
	}
	result, readErr := reader.ReadWatchBuckets(ctx, params)
	finishedAt := s.clock.Now()
	if readErr != nil && !lastAttempt && !errors.Is(readErr, integrations.ErrWatchDatasourceChanged) {
		return nil, fmt.Errorf("read watch buckets: %w", readErr)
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
		return &runRead{reason: reason}, nil
	}

	read := &runRead{succeeded: readErr == nil, finishedAt: finishedAt}
	read.sent = watchReadRecord{Requests: result.RequestRead, Errors: result.ErrorRead}.queries()
	readID, recordErr := s.recordProviderRead(ctx, tx, run, check.IntegrationID, result, readErr, finishedAt)
	if recordErr != nil {
		return nil, recordErr
	}
	read.readID = &readID
	if readErr != nil {
		read.reason = schematypes.WatchCheckReason(result.FailureReason)
		if read.reason == "" {
			read.reason = schematypes.WatchCheckReason(integrations.WatchReadUnavailable)
		}
		return read, nil
	}
	read.counts = make(map[int64]integrations.WatchBucketCounts, len(result.Buckets))
	for _, bucket := range result.Buckets {
		read.counts[bucket.Start.Unix()] = bucket
	}
	return read, nil
}

// watchReadInput is what a watch's provider read was asked for.
type watchReadInput struct {
	WatchID uuid.UUID `json:"watch_id"`
	Phase   wcr.Phase `json:"phase"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
}

// watchReadRecord is the queries a watch's provider read sent.
type watchReadRecord struct {
	Requests *integrations.ReadRecord `json:"requests,omitempty"`
	Errors   *integrations.ReadRecord `json:"errors,omitempty"`
}

// evidence is the queries the read sent, with their explore links.
func (r watchReadRecord) evidence() rez.WatchReadEvidence {
	query := func(record *integrations.ReadRecord) *rez.WatchReadQuery {
		if record == nil {
			return nil
		}
		return &rez.WatchReadQuery{Query: record.Query, ExploreURL: record.ExploreURL}
	}
	return rez.WatchReadEvidence{Requests: query(r.Requests), Errors: query(r.Errors)}
}

// queries counts the provider queries the read sent.
func (r watchReadRecord) queries() int {
	sent := 0
	if r.Requests != nil {
		sent++
	}
	if r.Errors != nil {
		sent++
	}
	return sent
}

// recordProviderRead records the run's range read as one session-less provider read, finished when the provider
// returned.
func (s *WatchService) recordProviderRead(ctx context.Context, tx *ent.Client, run bucketRun, integrationID uuid.UUID, result *integrations.WatchBucketReadResult, readErr error, finishedAt time.Time) (uuid.UUID, error) {
	input, inputErr := json.Marshal(watchReadInput{WatchID: run.watch.ID, Phase: run.phase, Start: run.starts[0], End: run.end()})
	if inputErr != nil {
		return uuid.Nil, fmt.Errorf("encode watch read input: %w", inputErr)
	}
	record, recordErr := json.Marshal(watchReadRecord{Requests: result.RequestRead, Errors: result.ErrorRead})
	if recordErr != nil {
		return uuid.Nil, fmt.Errorf("encode watch read: %w", recordErr)
	}
	createRead := tx.ProviderRead.Create().
		SetToolName(watchReadTool).
		SetNillableSubjectEntityID(run.watch.KnowledgeEntityID).
		SetIntegrationID(integrationID).
		SetInput(input).
		SetRead(record).
		SetFinishedAt(finishedAt)
	if readErr != nil {
		createRead.SetStatus(providerread.StatusFailed).
			SetError(string(result.FailureReason))
	} else {
		createRead.SetStatus(providerread.StatusSucceeded)
	}
	read, createErr := createRead.Save(ctx)
	if createErr != nil {
		return uuid.Nil, fmt.Errorf("create watch provider read: %w", createErr)
	}
	return read.ID, nil
}

// saveResults records the run's results: the counts read for each bucket, no signal for a bucket the request query
// returned no series for, or the run's failure.
func (s *WatchService) saveResults(ctx context.Context, tx *ent.Client, run bucketRun, read *runRead) ([]*ent.WatchCheckResult, error) {
	creates := make([]*ent.WatchCheckResultCreate, 0, len(run.starts))
	for _, start := range run.starts {
		create := tx.WatchCheckResult.Create().
			SetWatchID(run.watch.ID).
			SetPhase(run.phase).
			SetBucketStart(start).
			SetBucketEnd(start.Add(watches.BucketSize)).
			SetNillableProviderReadID(read.readID)
		counts, counted := read.counts[start.Unix()]
		switch {
		case !counted:
			create.SetStatus(wcr.StatusFailed).
				SetReason(read.reason)
		case counts.Missing:
			create.SetStatus(wcr.StatusNoSignal).
				SetReason(schematypes.WatchReasonNoRequestSeries)
		case counts.Invalid:
			create.SetStatus(wcr.StatusFailed).
				SetReason(schematypes.WatchReasonInvalidSamples)
		default:
			values := &schematypes.WatchErrorRatioValues{Requests: counts.Requests, Errors: counts.Errors}
			if counts.Requests > 0 {
				rate := counts.Errors / counts.Requests
				values.ErrorRate = &rate
			}
			create.SetStatus(wcr.StatusSucceeded).
				SetValues(schematypes.WatchCheckValues{ErrorRatio: values})
		}
		creates = append(creates, create)
	}
	saved, saveErr := tx.WatchCheckResult.CreateBulk(creates...).Save(ctx)
	if saveErr != nil {
		return nil, fmt.Errorf("create watch check results: %w", saveErr)
	}
	return saved, nil
}

func (s *WatchService) ListWatches(ctx context.Context, params rez.ListWatchesParams) (*ent.ListResult[ent.Watch], error) {
	client := s.db.Client(ctx)
	query := client.Watch.Query().
		WithChangePoint(func(query *ent.ChangePointQuery) {
			query.WithDeploymentDetails()
		}).
		WithCheckResults(func(query *ent.WatchCheckResultQuery) {
			query.Order(wcr.ByBucketStart(), wcr.ByID())
		}).
		Order(wch.ByEvalStart(sql.OrderDesc()), wch.ByID())
	if params.AutoWatchDefinitionID != nil {
		query.Where(wch.AutoWatchDefinitionID(*params.AutoWatchDefinitionID))
	}
	if params.EntityID != nil {
		entityID, canonicalErr := ent.CanonicalKnowledgeEntityID(ctx, client, *params.EntityID)
		if canonicalErr != nil {
			return nil, fmt.Errorf("resolve entity: %w", canonicalErr)
		}
		query.Where(wch.KnowledgeEntityID(entityID))
	}
	if params.EnvironmentID != nil {
		query.Where(wch.EnvironmentID(*params.EnvironmentID))
	}
	return ent.DoListQuery[ent.Watch, *ent.WatchQuery](ctx, query, params.ListParams)
}

func (s *WatchService) ListWatchOutcomes(ctx context.Context, params rez.ListWatchOutcomesParams) ([]rez.WatchOutcome, error) {
	queryWatches := s.db.Client(ctx).Watch.Query().
		WithChangePoint().
		WithEnvironment().
		WithFinding().
		Order(ent.Desc(wch.FieldID))
	if params.ChangePointIDs != nil {
		queryWatches.Where(wch.ChangePointIDIn(params.ChangePointIDs...))
	}
	if params.EnvironmentID != nil {
		queryWatches.Where(wch.EnvironmentID(*params.EnvironmentID))
	}
	if params.SituationID != nil {
		queryWatches.Where(wch.HasFindingWith(wfd.HasSituationObservationsWith(sitobs.SituationID(*params.SituationID))))
	}
	if params.Limit > 0 {
		queryWatches.Limit(params.Limit)
	}
	listed, queryErr := queryWatches.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query watches: %w", queryErr)
	}
	if len(listed) == 0 {
		return nil, nil
	}
	watchIDs := make([]uuid.UUID, len(listed))
	for index, watch := range listed {
		watchIDs[index] = watch.ID
	}
	verifications, verificationsErr := s.db.Client(ctx).OutcomeVerification.Query().
		Where(ov.WatchIDIn(watchIDs...), currentOutcome()).
		All(ctx)
	if verificationsErr != nil {
		return nil, fmt.Errorf("query outcome verifications: %w", verificationsErr)
	}
	byWatch := make(map[uuid.UUID]*ent.OutcomeVerification, len(verifications))
	for _, verification := range verifications {
		byWatch[*verification.WatchID] = verification
	}
	outcomes := make([]rez.WatchOutcome, len(listed))
	for index, watch := range listed {
		outcomes[index] = rez.WatchOutcome{Watch: watch, Verification: byWatch[watch.ID]}
	}
	return outcomes, nil
}

func (s *WatchService) GetWatch(ctx context.Context, id uuid.UUID) (*rez.WatchDetail, error) {
	client := s.db.Client(ctx)
	queryWatch := client.Watch.Query().
		Where(wch.ID(id)).
		WithChangePoint(func(query *ent.ChangePointQuery) {
			query.WithDeploymentDetails()
		}).
		WithEnvironment().
		WithCheckResults(func(query *ent.WatchCheckResultQuery) {
			query.Order(wcr.ByBucketStart(), wcr.ByID()).
				WithProviderRead()
		}).
		WithFinding()
	watch, queryErr := queryWatch.Only(ctx)
	if queryErr != nil {
		return nil, queryErr
	}
	detail := &rez.WatchDetail{Watch: watch, Evidence: map[uuid.UUID]rez.WatchReadEvidence{}}
	for _, result := range watch.Edges.CheckResults {
		read := result.Edges.ProviderRead
		if read == nil {
			continue
		}
		if _, decoded := detail.Evidence[read.ID]; decoded {
			continue
		}
		var record watchReadRecord
		if decodeErr := json.Unmarshal(read.Read, &record); decodeErr != nil {
			return nil, fmt.Errorf("decode watch provider read: %w", decodeErr)
		}
		detail.Evidence[read.ID] = record.evidence()
	}

	if definitionID := watch.AutoWatchDefinitionID; definitionID != nil && len(watch.OverlappingChangePointIds) > 0 {
		queryOverlapping := client.Watch.Query().
			Where(
				wch.AutoWatchDefinitionID(*definitionID),
				wch.ChangePointIDIn(watch.OverlappingChangePointIds...),
			).
			WithChangePoint(func(query *ent.ChangePointQuery) {
				query.WithDeploymentDetails()
			}).
			Order(wch.ByEvalStart())
		overlapping, overlappingErr := queryOverlapping.All(ctx)
		if overlappingErr != nil {
			return nil, fmt.Errorf("query overlapping watches: %w", overlappingErr)
		}
		detail.Overlapping = overlapping
	}

	firings, firingsErr := s.alertFirings(ctx, watch)
	if firingsErr != nil {
		return nil, firingsErr
	}
	detail.Alerts = firings
	return detail, nil
}

// alertFirings are the alert instances that fired during the watch's windows, [baseline start, evaluation end),
// from the alerts that observe its scope's entity in its scope's environment, when it names one. An episode that
// began before the windows counts by its instances that fired inside them. A scope with no entity has none.
func (s *WatchService) alertFirings(ctx context.Context, watch *ent.Watch) ([]*ent.AlertInstance, error) {
	entityID := watch.KnowledgeEntityID
	if entityID == nil {
		return nil, nil
	}
	client := s.db.Client(ctx)
	// A withdrawn relationship still names an alert that observed the entity when it fired.
	queryObservers := client.KnowledgeRelationship.Query().
		Where(
			knr.PredicateEQ(knr.PredicateObserves),
			knr.TargetEntityID(*entityID),
			knr.MergedIntoIDIsNil(),
		).
		Select(knr.FieldSourceEntityID)
	observers, observersErr := queryObservers.All(ctx)
	if observersErr != nil {
		return nil, fmt.Errorf("query alerts observing the service: %w", observersErr)
	}
	if len(observers) == 0 {
		return nil, nil
	}
	alertEntityIDs := make([]uuid.UUID, len(observers))
	for i, observer := range observers {
		alertEntityIDs[i] = observer.SourceEntityID
	}

	episodeMatches := []predicate.AlertEpisode{
		alertepisode.HasAlertDefinitionWith(alertdefinition.KnowledgeEntityIDIn(alertEntityIDs...)),
	}
	if watch.EnvironmentID != nil {
		episodeMatches = append(episodeMatches, alertepisode.EnvironmentID(*watch.EnvironmentID))
	}
	queryFirings := client.AlertInstance.Query().
		Where(
			alertinstance.FiredAtGTE(watch.BaselineStart),
			alertinstance.FiredAtLT(watch.EvalEnd),
			alertinstance.HasEpisodeWith(episodeMatches...),
		).
		WithEpisode(func(query *ent.AlertEpisodeQuery) {
			query.WithAlertDefinition()
		}).
		Order(alertinstance.ByFiredAt(), alertinstance.ByID())
	firings, firingsErr := queryFirings.All(ctx)
	if firingsErr != nil {
		return nil, fmt.Errorf("query alert firings during watch: %w", firingsErr)
	}
	return firings, nil
}
