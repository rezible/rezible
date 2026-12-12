package db

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	wch "github.com/rezible/rezible/ent/watch"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/learnings"
	"github.com/rezible/rezible/pkg/watches"
)

type OutcomeVerificationService struct {
	db    rez.Database
	clock rez.Clock
	msgs  rez.MessageQueue
}

var _ rez.OutcomeVerificationService = (*OutcomeVerificationService)(nil)

func NewOutcomeVerificationService(db rez.Database, clock rez.Clock, msgs rez.MessageQueue) *OutcomeVerificationService {
	return &OutcomeVerificationService{db: db, clock: clock, msgs: msgs}
}

func (s *OutcomeVerificationService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorkerFunc(func(ctx context.Context, args jobs.VerifyWatchOutcome) error {
			return s.VerifyWatchOutcome(ctx, args.WatchID)
		}),
	}
}

// loadSettledWatch loads the watch with its finding and check results once its assessment has settled a regression
// its allowed finding reported; nil otherwise.
func (s *OutcomeVerificationService) loadSettledWatch(ctx context.Context, watchID uuid.UUID) (*ent.Watch, error) {
	queryWatch := s.db.Client(ctx).Watch.Query().
		Where(wch.ID(watchID)).
		WithFinding().
		WithCheckResults(func(query *ent.WatchCheckResultQuery) {
			query.Order(wcr.ByBucketStart(), wcr.ByID())
		})
	watch, watchErr := queryWatch.Only(ctx)
	if watchErr != nil {
		if ent.IsNotFound(watchErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query watch: %w", watchErr)
	}
	finding := watch.Edges.Finding
	settled := slices.Contains(settledWatchStatuses, watch.Status)
	if finding == nil || finding.Notice != wfd.NoticeAllowed || !settled || watch.RegressionFinishedAt == nil {
		return nil, nil
	}
	return watch, nil
}

func (s *OutcomeVerificationService) VerifyWatchOutcome(ctx context.Context, watchID uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// Two verifications of one watch at once would both create it or both announce one change. The watch's row lock serializes them; it is the only lock
		// taken here, and the watch's reads release it once they record.
		lockWatch := tx.Watch.Query().
			Where(wch.ID(watchID)).
			ForUpdate()
		if _, lockErr := lockWatch.Only(ctx); lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return nil
			}
			return fmt.Errorf("lock watch: %w", lockErr)
		}
		return s.verifyLocked(ctx, watchID)
	})
}

// verifyLocked records the verification of the watch's finished finding from stored state; the watch's row is
// locked.
func (s *OutcomeVerificationService) verifyLocked(ctx context.Context, watchID uuid.UUID) error {
	client := s.db.Client(ctx)
	watch, loadErr := s.loadSettledWatch(ctx, watchID)
	if loadErr != nil || watch == nil {
		return loadErr
	}
	queryExisting := client.OutcomeVerification.Query().
		Where(ov.WatchID(watchID))
	existing, existingErr := queryExisting.Only(ctx)
	if existingErr != nil {
		if !ent.IsNotFound(existingErr) {
			return fmt.Errorf("query outcome verification: %w", existingErr)
		}
	}

	judged := watches.JudgeErrorRatio(watch.Check.Thresholds(), watch.EvalEnd, watch.Edges.CheckResults)
	measurement := judged.MeasureRecovery(watch.Status, *watch.RegressionFinishedAt)
	situation, situationErr := s.findingSituation(ctx, watch.Edges.Finding.ID)
	if situationErr != nil {
		return situationErr
	}
	var situationID *uuid.UUID
	if situation != nil {
		situationID = &situation.ID
	}
	verdict := ov.RecoveryVerdict(measurement.Verdict)
	summary := measurement.Summary(judged.Baseline.Rate())
	ids := judged.RecoveryObservationIDs(*watch.RegressionFinishedAt)
	key := learnings.ObservationKey(learnings.WatchObservationKind, ids)
	now := s.clock.Now()

	if existing == nil {
		createVerification := client.OutcomeVerification.Create().
			SetWatchID(watchID).
			SetNillableSituationID(situationID).
			SetObservationKey(key).
			SetRecoveryVerdict(verdict).
			SetSummary(summary).
			SetEvaluatedAt(now)
		created, createErr := createVerification.Save(ctx)
		if createErr != nil {
			return fmt.Errorf("create outcome verification: %w", createErr)
		}
		return s.publishChanged(ctx, created)
	}
	changed := verdict != existing.RecoveryVerdict
	update := client.OutcomeVerification.UpdateOne(existing).
		SetObservationKey(key).
		SetRecoveryVerdict(verdict).
		SetSummary(summary)
	if situationID != nil {
		update.SetSituationID(*situationID)
	} else {
		update.ClearSituationID()
	}
	if changed {
		update.SetEvaluatedAt(now)
	}
	updated, updateErr := update.Save(ctx)
	if updateErr != nil {
		return fmt.Errorf("update outcome verification: %w", updateErr)
	}
	if !changed {
		return nil
	}
	return s.publishChanged(ctx, updated)
}

func (s *OutcomeVerificationService) publishChanged(ctx context.Context, verification *ent.OutcomeVerification) error {
	event := rez.EventOnOutcomeVerificationChanged{OutcomeVerificationID: verification.ID, EvaluatedAt: verification.EvaluatedAt}
	if publishErr := s.msgs.Publish(ctx, event); publishErr != nil {
		return fmt.Errorf("publish outcome verification changed: %w", publishErr)
	}
	return nil
}

// findingSituation is the unmerged situation observing the finding, the newest opened when several do; nil
// when none does yet.
func (s *OutcomeVerificationService) findingSituation(ctx context.Context, findingID uuid.UUID) (*ent.Situation, error) {
	querySituation := s.db.Client(ctx).Situation.Query().
		Where(
			sit.MergedIntoIDIsNil(),
			sit.HasObservationsWith(sitobs.WatchFindingID(findingID)),
		).
		Order(sit.ByOpenedAt(sql.OrderDesc()), sit.ByID())
	situation, queryErr := querySituation.First(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query situation of finding: %w", queryErr)
	}
	return situation, nil
}

// settledWatchStatuses are the assessments a measured verdict is read from.
var settledWatchStatuses = []schematypes.WatchStatus{schematypes.WatchStatusRecovered, schematypes.WatchStatusRecoveryUnverified}

// currentOutcome matches stated verifications and the measured verifications whose watch still settles its
// regression. A correction that no longer confirms the regression leaves its verification in place, since
// retrospective drafts and extraction runs cite it by ID, but it no longer stands.
func currentOutcome() predicate.OutcomeVerification {
	return ov.Or(ov.WatchIDIsNil(), ov.HasWatchWith(wch.StatusIn(settledWatchStatuses...)))
}

// observesConfirmedFinding matches the observations of findings whose watch still confirms the regression.
func observesConfirmedFinding() predicate.SituationObservation {
	confirmed := []schematypes.WatchStatus{schematypes.WatchStatusRegression, schematypes.WatchStatusRecovered, schematypes.WatchStatusRecoveryUnverified}
	return sitobs.HasWatchFindingWith(wfd.HasWatchWith(wch.StatusIn(confirmed...)))
}

// observesWatch matches the verifications of the watches whose finding the situation observes.
func (s *OutcomeVerificationService) observesWatch(situationID uuid.UUID) predicate.OutcomeVerification {
	return ov.HasWatchWith(wch.HasFindingWith(wfd.HasSituationObservationsWith(sitobs.SituationID(situationID))))
}

func (s *OutcomeVerificationService) ListSituationOutcomes(ctx context.Context, situationID uuid.UUID) (*rez.SituationOutcomes, error) {
	client := s.db.Client(ctx)
	watched, watchedErr := client.Situation.Query().
		Where(sit.ID(situationID), sit.HasObservationsWith(observesConfirmedFinding())).
		Exist(ctx)
	if watchedErr != nil {
		return nil, fmt.Errorf("query situation watch findings: %w", watchedErr)
	}
	queryOutcomes := client.OutcomeVerification.Query().
		Where(
			ov.Or(
				s.observesWatch(situationID),
				ov.And(ov.SituationID(situationID), ov.WatchIDIsNil()),
			),
			currentOutcome(),
		).
		WithWatch().
		Order(ov.ByCreatedAt(), ov.ByID())
	verifications, queryErr := queryOutcomes.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query situation outcomes: %w", queryErr)
	}
	// A measured verdict comes before a stated one.
	slices.SortStableFunc(verifications, func(a, b *ent.OutcomeVerification) int {
		aStated, bStated := a.WatchID == nil, b.WatchID == nil
		switch {
		case aStated == bStated:
			return 0
		case aStated:
			return 1
		default:
			return -1
		}
	})
	listed := &rez.SituationOutcomes{Verifications: verifications}
	measured := len(verifications) > 0 && verifications[0].WatchID != nil
	stated := len(verifications) > 0 && verifications[len(verifications)-1].WatchID == nil
	switch {
	case watched && measured:
		listed.RecoverySource = rez.SituationRecoveryMeasured
	case watched:
		listed.RecoverySource = rez.SituationRecoveryWatchPending
	case stated:
		listed.RecoverySource = rez.SituationRecoveryStated
	default:
		listed.RecoverySource = rez.SituationRecoveryDefaultUnknown
	}
	return listed, nil
}

func (s *OutcomeVerificationService) SetSituationOutcome(ctx context.Context, situationID uuid.UUID, params rez.SetSituationOutcomeParams) (*ent.OutcomeVerification, error) {
	if verdictErr := ov.RecoveryVerdictValidator(params.Verdict); verdictErr != nil {
		return nil, fmt.Errorf("%w: unknown recovery verdict %q", errs.ErrInvalidInput, params.Verdict)
	}
	if _, hasUser := execution.GetContext(ctx).UserID(); !hasUser {
		return nil, fmt.Errorf("%w: a responder states an outcome", errs.ErrForbidden)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.OutcomeVerification, error) {
		// Two statements at once would both create the stated verdict. The situation's row lock serializes them.
		lockSituation := tx.Situation.Query().
			Where(sit.ID(situationID)).
			ForUpdate()
		situation, lockErr := lockSituation.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return nil, fmt.Errorf("%w: situation not found", errs.ErrNotFound)
			}
			return nil, fmt.Errorf("lock situation: %w", lockErr)
		}
		if situation.MergedIntoID != nil {
			return nil, fmt.Errorf("%w: a merged situation's outcome is the situation it was merged into", errs.ErrConflict)
		}
		measured, measuredErr := tx.Situation.Query().
			Where(sit.ID(situationID), sit.HasObservationsWith(observesConfirmedFinding())).
			Exist(ctx)
		if measuredErr != nil {
			return nil, fmt.Errorf("query situation watch findings: %w", measuredErr)
		}
		if measured {
			return nil, fmt.Errorf("%w: this situation's recovery is measured by its watch", errs.ErrConflict)
		}
		summary := strings.TrimSpace(params.Summary)
		queryExisting := tx.OutcomeVerification.Query().
			Where(ov.SituationID(situationID), ov.WatchIDIsNil())
		existing, existingErr := queryExisting.Only(ctx)
		if existingErr != nil {
			if !ent.IsNotFound(existingErr) {
				return nil, fmt.Errorf("query stated outcome: %w", existingErr)
			}
		}
		now := s.clock.Now()
		if existing == nil {
			createStated := tx.OutcomeVerification.Create().
				SetSituationID(situationID).
				SetObservationKey(learnings.ObservationKey(learnings.StatedObservationKind, []uuid.UUID{situationID})).
				SetRecoveryVerdict(params.Verdict).
				SetSummary(summary).
				SetEvaluatedAt(now)
			created, createErr := createStated.Save(ctx)
			if createErr != nil {
				return nil, fmt.Errorf("create stated outcome: %w", createErr)
			}
			return created, s.publishChanged(ctx, created)
		}
		changed := existing.RecoveryVerdict != params.Verdict
		update := tx.OutcomeVerification.UpdateOne(existing).
			SetRecoveryVerdict(params.Verdict).
			SetSummary(summary)
		if changed {
			update.SetEvaluatedAt(now)
		}
		updated, updateErr := update.Save(ctx)
		if updateErr != nil {
			return nil, fmt.Errorf("update stated outcome: %w", updateErr)
		}
		if !changed {
			return updated, nil
		}
		return updated, s.publishChanged(ctx, updated)
	})
}
