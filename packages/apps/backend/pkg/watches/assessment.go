package watches

import (
	"bytes"
	"cmp"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	"slices"
	"time"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/autowatchdefinition"
	"github.com/rezible/rezible/ent/schema/schematypes"
	entwatch "github.com/rezible/rezible/ent/watch"
	"github.com/rezible/rezible/ent/watchfinding"
)

// DefaultThresholds are the default comparison thresholds and read limits.
func DefaultThresholds() schematypes.WatchThresholds {
	return schematypes.WatchThresholds{
		BucketMinutes:             int(BucketSize / time.Minute),
		BaselineMinutes:           int(BaselineWindow / time.Minute),
		EvaluationMinutes:         int(EvaluationWindow / time.Minute),
		ProvisionalRolloutMinutes: int(ProvisionalRollout / time.Minute),
		IngestionDelaySeconds:     int(IngestionDelay / time.Second),
		MinBaselineRequests:       200,
		MinBucketRequests:         100,
		MinBucketErrors:           5,
		MinRateIncrease:           0.01,
		MinRateRatio:              2,
		ConfirmationBuckets:       2,
		RecoveryRateRatio:         1.25,
		RecoveryRateIncrease:      0.005,
		RecoveryBuckets:           2,
		RecoveryCapMinutes:        int(RecoveryCap / time.Minute),
		MaxReads:                  MaxReads,
	}
}

// Baseline is the aggregate of a watch's baseline buckets that were read.
type Baseline struct {
	Requests float64
	Errors   float64
	// ReadBuckets counts the baseline buckets with counts.
	ReadBuckets int
}

// Rate is the baseline error rate; zero with no requests.
func (b Baseline) Rate() float64 {
	if b.Requests == 0 {
		return 0
	}
	return b.Errors / b.Requests
}

// Comparison compares evaluation buckets with a baseline under frozen thresholds. The baseline is the buckets of
// the baseline hour that were read: a missing or failed baseline bucket stays a visible gap and the comparison uses
// the rest, held only to the baseline traffic floor.
type Comparison struct {
	Thresholds schematypes.WatchThresholds
	Baseline   Baseline
}

// Classify is what an evaluation bucket's counts show. A bucket qualifies when the baseline and the bucket have
// enough traffic, the bucket has enough errors, and its rate is far enough above the baseline's, by percentage
// points and by ratio. At a zero baseline the ratio always holds, so the percentage points and errors decide.
func (c Comparison) Classify(requests, errors float64) (CheckStatus, schematypes.WatchCheckReason) {
	t := c.Thresholds
	switch {
	case c.Baseline.ReadBuckets == 0:
		return CheckMissing, schematypes.WatchReasonBaselineUnavailable
	case c.Baseline.Requests < t.MinBaselineRequests:
		return CheckInadequateTraffic, schematypes.WatchReasonLowBaselineTraffic
	case requests < t.MinBucketRequests:
		return CheckInadequateTraffic, schematypes.WatchReasonLowBucketTraffic
	}
	rate := errors / requests
	baseline := c.Baseline.Rate()
	if errors >= t.MinBucketErrors && rate >= baseline+t.MinRateIncrease && rate >= baseline*t.MinRateRatio {
		return CheckQualifying, ""
	}
	return CheckClear, ""
}

// Confirmation is the index of the evaluation bucket that confirms a regression, the last of the first run of
// consecutive qualifying buckets long enough; -1 when none does. Any other bucket breaks a run.
func Confirmation(thresholds schematypes.WatchThresholds, statuses []CheckStatus) int {
	streak := 0
	for i, status := range statuses {
		if status != CheckQualifying {
			streak = 0
			continue
		}
		streak++
		if streak >= thresholds.ConfirmationBuckets {
			return i
		}
	}
	return -1
}

// CheckStatus is what an error ratio result showed when its watch assessed it. Only clear, qualifying, recovered
// and elevated results were assessed; every other status is a gap with its schematypes.WatchCheckReason. It is
// computed from the stored results, not stored.
type CheckStatus string

const (
	// CheckClear is a bucket that was read and, in the evaluation, did not qualify as a regression.
	CheckClear CheckStatus = "clear"
	// CheckQualifying is an evaluation bucket whose error rate qualifies as a regression.
	CheckQualifying CheckStatus = "qualifying"
	// CheckRecovered is a recovery bucket whose error rate is within recovery tolerance.
	CheckRecovered CheckStatus = "recovered"
	// CheckElevated is a recovery bucket that was read and whose error rate is above recovery tolerance.
	CheckElevated          CheckStatus = "elevated"
	CheckInadequateTraffic CheckStatus = "inadequate_traffic"
	CheckMissing           CheckStatus = "missing"
	CheckError             CheckStatus = "error"
)

// Assessed reports whether the bucket's counts were compared.
func (s CheckStatus) Assessed() bool {
	return s == CheckClear || s == CheckQualifying || s == CheckRecovered || s == CheckElevated
}

// Judgment is what one error ratio result showed when its watch assessed it.
type Judgment struct {
	Status CheckStatus
	// Reason is why the result was not assessed; empty for an assessed one.
	Reason schematypes.WatchCheckReason
	// InWindow is false for an evaluation result outside the current evaluation window, which counts toward
	// nothing.
	InWindow bool
}

// JudgedResults are a watch's error ratio results, ordered by bucket start, each with its judgment against the
// baseline aggregated from the successful baseline results.
type JudgedResults struct {
	Baseline  Baseline
	Results   []*ent.WatchCheckResult
	Judgments []Judgment
}

// JudgeErrorRatio judges the results of a watch whose check has the thresholds and whose evaluation ends at
// evalEnd. A failed result is an error and one with no signal is missing, each with its reason. A successful
// evaluation result is compared with the baseline for a regression, a recovery result with the baseline's recovery
// tolerance, and a baseline result is clear. Every baseline result is recorded before an evaluation result is read,
// so a judgment does not change once its result is recorded.
func JudgeErrorRatio(thresholds schematypes.WatchThresholds, evalEnd time.Time, results []*ent.WatchCheckResult) JudgedResults {
	judged := JudgedResults{Results: results, Judgments: make([]Judgment, len(results))}
	for _, result := range results {
		if values := ErrorRatioValues(result); result.Phase == wcr.PhaseBaseline && values != nil {
			judged.Baseline.Requests += values.Requests
			judged.Baseline.Errors += values.Errors
			judged.Baseline.ReadBuckets++
		}
	}
	comparison := Comparison{Thresholds: thresholds, Baseline: judged.Baseline}
	for i, result := range results {
		judgment := Judgment{InWindow: InWindow(result.Phase, result.BucketEnd, evalEnd)}
		values := ErrorRatioValues(result)
		switch {
		case result.Status == wcr.StatusNoSignal:
			judgment.Status = CheckMissing
		case values == nil:
			judgment.Status = CheckError
		case result.Phase == wcr.PhaseEvaluation:
			judgment.Status, judgment.Reason = comparison.Classify(values.Requests, values.Errors)
		case result.Phase == wcr.PhaseRecovery:
			judgment.Status, judgment.Reason = comparison.ClassifyRecovery(values.Requests, values.Errors)
		default:
			judgment.Status = CheckClear
		}
		if result.Reason != nil {
			judgment.Reason = *result.Reason
		}
		judged.Judgments[i] = judgment
	}
	return judged
}

// ErrorRatioValues are a successful result's error ratio values; nil for a result without them.
func ErrorRatioValues(result *ent.WatchCheckResult) *schematypes.WatchErrorRatioValues {
	if result.Status != wcr.StatusSucceeded {
		return nil
	}
	return result.Values.ErrorRatio
}

// BucketTotals is what a watch's results add up to.
type BucketTotals struct {
	// BaselineRequests and BaselineErrors sum the successful baseline results, BaselineReadBuckets.
	BaselineRequests    float64
	BaselineErrors      float64
	BaselineReadBuckets int
	// EvaluationRecorded counts the evaluation results in the window, EvaluationAssessed those assessed.
	EvaluationRecorded int
	EvaluationAssessed int
}

// Totals totals the judged results.
func (j JudgedResults) Totals() BucketTotals {
	totals := BucketTotals{
		BaselineRequests:    j.Baseline.Requests,
		BaselineErrors:      j.Baseline.Errors,
		BaselineReadBuckets: j.Baseline.ReadBuckets,
	}
	for i, result := range j.Results {
		judgment := j.Judgments[i]
		if result.Phase != wcr.PhaseEvaluation || !judgment.InWindow {
			continue
		}
		totals.EvaluationRecorded++
		if judgment.Status.Assessed() {
			totals.EvaluationAssessed++
		}
	}
	return totals
}

// BaselineErrorRate is the baseline's errors over its requests; nil without requests.
func (t BucketTotals) BaselineErrorRate() *float64 {
	if t.BaselineRequests <= 0 {
		return nil
	}
	rate := t.BaselineErrors / t.BaselineRequests
	return &rate
}

// AssessmentInput is what an error ratio assessment is computed from: the watch's frozen thresholds, its current
// windows and end, its results ordered by bucket start, and when it is assessed.
type AssessmentInput struct {
	Thresholds schematypes.WatchThresholds
	Windows    Windows
	EndsAt     *time.Time
	Results    []*ent.WatchCheckResult
	Now        time.Time
	// RetryingRecovery is the range of a recovery read that failed transiently and that its job may still retry;
	// nil without one.
	RetryingRecovery *BucketRange
}

// BucketRange is the buckets that start from Start and before End.
type BucketRange struct {
	Start time.Time
	End   time.Time
}

// Contains is whether the bucket starting at start is in the range.
func (r BucketRange) Contains(start time.Time) bool {
	return !start.Before(r.Start) && start.Before(r.End)
}

// RetryingRecovery is the range of the watch's recovery read held for its job's retry; nil when the watch's retry
// hold protects no recovery read, or it has none.
func RetryingRecovery(watch *ent.Watch) *BucketRange {
	if watch.RetryPhase == nil || *watch.RetryPhase != entwatch.RetryPhaseRecovery {
		return nil
	}
	return &BucketRange{Start: *watch.RetryRangeStart, End: *watch.RetryRangeEnd}
}

// Assessment is a watch's assessment of its error ratio results.
type Assessment struct {
	Status schematypes.WatchStatus
	// ConfirmedAt is the end of the evaluation bucket that confirms a regression; nil without one.
	ConfirmedAt *time.Time
	// RegressionFinishedAt is when a confirmed regression recovered, or went unverified; nil while it is watched.
	RegressionFinishedAt *time.Time
}

// Equal reports whether two assessments state the same.
func (a Assessment) Equal(other Assessment) bool {
	same := func(x, y *time.Time) bool {
		return (x == nil && y == nil) || (x != nil && y != nil && x.Equal(*y))
	}
	return a.Status == other.Status && same(a.ConfirmedAt, other.ConfirmedAt) &&
		same(a.RegressionFinishedAt, other.RegressionFinishedAt)
}

// AssessErrorRatio assesses a watch's error ratio results. The evaluation results in the window are read in order
// up to the first unrecorded one; the first run of consecutive qualifying results long enough confirms a
// regression, and any other result breaks a run. Without one, the evaluation is clear once every baseline and
// evaluation result is recorded or the watch has ended, or unassessable when none of them was assessed.
//
// A confirmed regression's recovery results follow the last whole evaluation bucket once the evaluation end is
// exact, to its recovery cap. The first run of consecutive recovered results long enough recovers it at the end of
// its last bucket. Otherwise it goes unverified once every recovery result to the cap is recorded, its recovery
// deadline has passed, or the watch has ended, at its cap or the watch's earlier end. A passed deadline waits while
// a recovery bucket the retrying recovery read covers is missing, so the retry can record it.
func AssessErrorRatio(in AssessmentInput) Assessment {
	judged := JudgeErrorRatio(in.Thresholds, in.Windows.EvalEnd, in.Results)
	recorded := map[wcr.Phase]map[int64]int{
		wcr.PhaseBaseline:   {},
		wcr.PhaseEvaluation: {},
		wcr.PhaseRecovery:   {},
	}
	for i, result := range in.Results {
		recorded[result.Phase][result.BucketStart.Unix()] = i
	}
	// inOrder are the judgments of the phase's results at starts, up to the first unrecorded one, and whether
	// every start is recorded.
	inOrder := func(phase wcr.Phase, starts []time.Time) ([]CheckStatus, bool) {
		statuses := make([]CheckStatus, 0, len(starts))
		for _, start := range starts {
			index, found := recorded[phase][start.Unix()]
			if !found {
				return statuses, false
			}
			statuses = append(statuses, judged.Judgments[index].Status)
		}
		return statuses, true
	}

	ended := Ended(in.EndsAt, in.Now)
	_, baselineRecorded := inOrder(wcr.PhaseBaseline, BucketStarts(in.Windows.BaselineStart, in.Windows.BaselineEnd))
	evalStarts := BucketStarts(in.Windows.EvalStart, in.Windows.EvalEnd)
	evaluation, evalRecorded := inOrder(wcr.PhaseEvaluation, evalStarts)
	evalRecorded = evalRecorded && baselineRecorded

	confirmed := Confirmation(in.Thresholds, evaluation)
	if confirmed < 0 {
		switch {
		case !evalRecorded && !ended:
			return Assessment{Status: schematypes.WatchStatusWatching}
		case slices.ContainsFunc(evaluation, CheckStatus.Assessed):
			return Assessment{Status: schematypes.WatchStatusClear}
		default:
			return Assessment{Status: schematypes.WatchStatusUnassessable}
		}
	}

	confirmedAt := evalStarts[confirmed].Add(BucketSize)
	assessment := Assessment{Status: schematypes.WatchStatusRegression, ConfirmedAt: &confirmedAt}
	recoveryEndsAt := RecoveryEndsAt(in.Thresholds, confirmedAt)
	var recoveryStarts []time.Time
	if !in.Windows.Provisional {
		recoveryStarts = RecoveryStarts(in.Windows.EvalStart, in.Windows.EvalEnd, recoveryEndsAt)
	}
	recovery, recoveryRecorded := inOrder(wcr.PhaseRecovery, recoveryStarts)
	streak := 0
	for i, status := range recovery {
		if status != CheckRecovered {
			streak = 0
			continue
		}
		streak++
		if streak >= in.Thresholds.RecoveryBuckets {
			recoveredAt := recoveryStarts[i].Add(BucketSize)
			assessment.Status = schematypes.WatchStatusRecovered
			assessment.RegressionFinishedAt = &recoveredAt
			return assessment
		}
	}
	retrying := in.RetryingRecovery != nil && slices.ContainsFunc(recoveryStarts, func(start time.Time) bool {
		_, found := recorded[wcr.PhaseRecovery][start.Unix()]
		return !found && in.RetryingRecovery.Contains(start)
	})
	deadlinePassed := !in.Now.Before(RecoveryDeadline(recoveryEndsAt)) && !retrying
	complete := (recoveryRecorded && evalRecorded && !in.Windows.Provisional) || ended || deadlinePassed
	if complete {
		finishedAt := recoveryEndsAt
		if ended && in.EndsAt.Before(finishedAt) {
			finishedAt = *in.EndsAt
		}
		assessment.Status = schematypes.WatchStatusRecoveryUnverified
		assessment.RegressionFinishedAt = &finishedAt
	}
	return assessment
}

// NoticeDecision is whether a watch's regression, first confirmed now, may open a situation, with why not. Only a
// deployment's watch created with notices enabled, whose definition is still enabled with notices enabled, may. The
// decision is recorded once, so a later change of the definition does not change it. definition is nil for a
// standalone watch.
func NoticeDecision(watch *ent.Watch, definition *ent.AutoWatchDefinition) (watchfinding.Notice, *watchfinding.SuppressionReason) {
	suppressed := func(reason watchfinding.SuppressionReason) (watchfinding.Notice, *watchfinding.SuppressionReason) {
		return watchfinding.NoticeSuppressed, &reason
	}
	switch {
	case definition == nil:
		return suppressed(watchfinding.SuppressionReasonStandaloneWatch)
	case watch.Mode != entwatch.ModeNoticesEnabled:
		return suppressed(watchfinding.SuppressionReasonShadowWatch)
	case definition.DisabledAt != nil:
		return suppressed(watchfinding.SuppressionReasonDefinitionDisabled)
	case definition.Mode != autowatchdefinition.ModeNoticesEnabled:
		return suppressed(watchfinding.SuppressionReasonDefinitionShadow)
	}
	return watchfinding.NoticeAllowed, nil
}

// CompareResults orders check results by bucket start, then by ID: an evaluation result after the evaluation end
// and a recovery result can share a start.
func CompareResults(a, b *ent.WatchCheckResult) int {
	return cmp.Or(a.BucketStart.Compare(b.BucketStart), bytes.Compare(a.ID[:], b.ID[:]))
}
