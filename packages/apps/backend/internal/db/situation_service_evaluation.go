package db

import (
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ale "github.com/rezible/rezible/ent/alertepisode"
	inc "github.com/rezible/rezible/ent/incident"
	inv "github.com/rezible/rezible/ent/investigation"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitjudg "github.com/rezible/rezible/ent/situationjudgment"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/situations"
)

func NewEvaluateSituationWorker(service *SituationService) jobs.WorkerDefinition {
	return jobs.DefineWorkerFunc(func(ctx context.Context, args jobs.EvaluateSituation) error {
		return service.EvaluateSituation(ctx, args.SituationID)
	})
}

// requestEvaluation inserts an immediate evaluation of the situation in the caller's transaction.
func (s *SituationService) requestEvaluation(ctx context.Context, situationID uuid.UUID) error {
	args := jobs.EvaluateSituation{SituationID: situationID}
	if _, insertErr := s.jobs.Insert(ctx, args, nil); insertErr != nil {
		return fmt.Errorf("insert situation evaluation job: %w", insertErr)
	}
	return nil
}

// scheduleEvaluation inserts an evaluation of the situation due at the deadline, if there is one.
func (s *SituationService) scheduleEvaluation(ctx context.Context, situationID uuid.UUID, deadline *time.Time) error {
	if deadline == nil {
		return nil
	}
	dueAt := deadline.UTC()
	args := jobs.EvaluateSituation{SituationID: situationID, DueAt: &dueAt}
	if _, insertErr := s.jobs.Insert(ctx, args, &river.InsertOpts{ScheduledAt: dueAt}); insertErr != nil {
		return fmt.Errorf("schedule situation evaluation: %w", insertErr)
	}
	return nil
}

// EvaluateSituation brings an unclosed situation up to date as of one processing time, under its row lock:
// it closes the situation if the closure rule allows, starts a critical candidate's investigation, refreshes
// its investigation for changed evidence and a raised situation's notices, judges an unmuted candidate, and
// schedules the next deadline. Repeating it changes nothing.
//
// When the model judge is to decide a candidate, evaluation runs in three phases and holds no transaction or
// lock while the model runs: capture under the row lock, judge outside any transaction, then apply under the
// lock only if the facts are unchanged.
func (s *SituationService) EvaluateSituation(ctx context.Context, id uuid.UUID) error {
	captured, evaluateErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*candidateSnapshot, error) {
		return s.evaluateLocked(ctx, id)
	})
	if evaluateErr != nil || captured == nil {
		return evaluateErr
	}
	judgment, judgeErr := s.judgeWithinLimit(ctx, captured)
	if judgeErr != nil {
		return judgeErr
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		return s.applyModelJudgment(ctx, captured, judgment)
	})
}

// evaluateLocked evaluates the situation in the caller's transaction. It returns the snapshot of a candidate
// the model judge is to decide, leaving its judgment and the next deadline to the later phases.
func (s *SituationService) evaluateLocked(ctx context.Context, id uuid.UUID) (*candidateSnapshot, error) {
	locked, lockErr := s.lockSituations(ctx, id)
	if lockErr != nil {
		return nil, lockErr
	}
	situation := locked[id]
	if situation.ClosedAt != nil {
		return nil, nil
	}
	now := s.clock.Now()
	input, members, inputErr := s.loadEvaluationInput(ctx, situation, now)
	if inputErr != nil {
		return nil, inputErr
	}
	if closeableAt := input.CloseableAt(); closeableAt != nil && !now.Before(*closeableAt) {
		return nil, s.closeLocked(ctx, situation, input.CloseReason(), nil, "", *closeableAt, now)
	}
	if situation.InvestigationID == nil && input.StartsEarly() {
		if startErr := s.startEarly(ctx, situation, now); startErr != nil {
			return nil, startErr
		}
	} else if refreshErr := s.refreshInvestigation(ctx, situation, members, input); refreshErr != nil {
		return nil, refreshErr
	}
	// Every change of the situation's evidence requests an evaluation, so a raised situation's notices are
	// refreshed here; a refresh that shows nothing new edits nothing.
	if input.Raised {
		if publishErr := s.msgs.Publish(ctx, rez.EventOnSituationUpdated{SituationID: id}); publishErr != nil {
			return nil, fmt.Errorf("publish situation updated: %w", publishErr)
		}
	}
	if !input.Raised && !input.Muted {
		snapshot, snapshotErr := s.snapshotCandidate(ctx, situation, input)
		if snapshotErr != nil {
			return nil, snapshotErr
		}
		// While collecting, only a hard reason is judged, and a latest judgment of the same facts stands.
		collecting := input.Collecting() && snapshot.outcome != sitjudg.OutcomeRaise
		if !collecting && !input.JudgmentStands(snapshot.fingerprint) {
			if snapshot.input.Context != nil {
				return snapshot, nil
			}
			judgment := snapshot.reasons.JudgeByRules()
			if recordErr := s.recordJudgment(ctx, situation, snapshot, judgment, now); recordErr != nil {
				return nil, recordErr
			}
			input.Record(judgment, snapshot.fingerprint)
		}
	}
	return nil, s.scheduleEvaluation(ctx, id, input.NextDeadline())
}

// loadEvaluationInput loads the situation's observations, including history, its linked
// incidents and, for an unmuted candidate, its latest judgment.
func (s *SituationService) loadEvaluationInput(ctx context.Context, situation *ent.Situation, now time.Time) (situations.EvaluationInput, []*ent.SituationObservation, error) {
	input := situations.EvaluationInput{
		Now:       now,
		OpenedAt:  situation.OpenedAt,
		CreatedAt: situation.CreatedAt,
		Raised:    situation.RaisedAt != nil,
		Muted:     situation.MutedAt != nil,
		HoldUntil: situation.HoldUntil,
	}
	client := s.db.Client(ctx)
	queryMembers := client.SituationObservation.Query().
		Where(sitobs.SituationID(situation.ID))
	members, membersErr := queryMembers.All(ctx)
	if membersErr != nil {
		return input, nil, fmt.Errorf("query situation observations: %w", membersErr)
	}
	memberRefs := make([]rez.SituationObservationRef, len(members))
	for i, member := range members {
		memberRefs[i] = member.Ref()
	}
	observations, loadErr := s.LoadObservations(ctx, memberRefs, rez.LoadSituationObservationsOptions{History: true})
	if loadErr != nil {
		return input, nil, loadErr
	}
	for i, member := range members {
		evaluated := situations.Member{
			Observation: observations[memberRefs[i]],
			AttachedAt:  member.AttachedAt,
		}
		input.Members = append(input.Members, evaluated)
	}

	queryIncidents := client.Situation.QueryIncidents(situation).
		Select(inc.FieldID, inc.FieldTitle, inc.FieldResolvedAt)
	incidents, incidentsErr := queryIncidents.All(ctx)
	if incidentsErr != nil {
		return input, nil, fmt.Errorf("query situation incidents: %w", incidentsErr)
	}
	for _, incident := range incidents {
		linked := situations.LinkedIncident{ID: incident.ID, Title: incident.Title, ResolvedAt: incident.ResolvedAt}
		input.Incidents = append(input.Incidents, linked)
	}
	if !input.Raised && !input.Muted {
		latest, latestErr := s.latestJudgment(ctx, situation.ID)
		if latestErr != nil || latest == nil {
			return input, members, latestErr
		}
		input.Latest = &situations.LatestJudgment{
			JudgedAt:    latest.JudgedAt,
			Judge:       latest.Judge,
			Fingerprint: latest.Fingerprint,
		}
	}
	return input, members, nil
}

// refreshInvestigation refreshes the analysis of an unmuted situation's investigation for the observations
// that changed since the investigation last saw them. A raised situation also records one evidence revision
// for the change and that the investigation saw them. A candidate's investigation waits: it sees the changes
// once raised, in one revision however many evaluations happened meanwhile. A muted situation is left alone,
// and catches up once after an unmute.
func (s *SituationService) refreshInvestigation(ctx context.Context, situation *ent.Situation, members []*ent.SituationObservation, input situations.EvaluationInput) error {
	if input.Muted || situation.InvestigationID == nil {
		return nil
	}
	investigation, queryErr := s.db.Client(ctx).Investigation.Get(ctx, *situation.InvestigationID)
	if queryErr != nil {
		return fmt.Errorf("query situation investigation: %w", queryErr)
	}

	revisions := make(map[rez.SituationObservationRef]int, len(members))
	for _, member := range members {
		revisions[member.Ref()] = member.ObservedRevision
	}
	var changed []rez.SituationObservation
	var keyParts, titles []string
	var changedEventIDs []uuid.UUID
	for _, evaluated := range input.Members {
		observation := evaluated.Observation
		if revisions[observation.Ref] == observation.Revision {
			continue
		}
		changed = append(changed, observation)
		changedEventIDs = append(changedEventIDs, observation.EventIDs...)
		keyParts = append(keyParts, fmt.Sprintf("%s@%d", observation.Ref, observation.Revision))
		titles = append(titles, observation.Title)
	}
	if len(changed) == 0 {
		return nil
	}
	analysisID := investigation.SystemAnalysisID
	if refreshErr := s.prepareOrRefreshSituationAnalysis(ctx, analysisID, changedEventIDs); refreshErr != nil {
		return fmt.Errorf("refresh situation investigation analysis: %w", refreshErr)
	}
	if !input.Raised {
		return nil
	}
	slices.Sort(keyParts)
	digest := sha256.Sum256([]byte(strings.Join(keyParts, ",")))
	revisionParams := rez.RecordInvestigationEvidenceRevisionParams{
		InvestigationID: investigation.ID,
		CallerKey:       "situation:" + situation.ID.String() + ":evidence:" + hex.EncodeToString(digest[:16]),
		Explanation:     "Evidence changed: " + strings.Join(titles, ", ") + ".",
	}
	if _, revisionErr := s.investigations.RecordInvestigationEvidenceRevision(ctx, revisionParams); revisionErr != nil {
		return fmt.Errorf("record investigation evidence revision: %w", revisionErr)
	}
	return s.observeRevisions(ctx, situation.ID, changed)
}

// observeRevisions records that the situation's investigation saw the observations' current revisions.
func (s *SituationService) observeRevisions(ctx context.Context, situationID uuid.UUID, observations []rez.SituationObservation) error {
	for _, observation := range observations {
		observeRevision := s.db.Client(ctx).SituationObservation.Update().
			Where(sitobs.SituationID(situationID), s.observesAny(observation.Ref)).
			SetObservedRevision(observation.Revision)
		if observeErr := observeRevision.Exec(ctx); observeErr != nil {
			return fmt.Errorf("observe situation observation revision: %w", observeErr)
		}
	}
	return nil
}

// candidateSnapshot is an unmuted candidate's decision inputs at one processing time.
type candidateSnapshot struct {
	situationID uuid.UUID
	input       situations.EvaluationInput
	facts       schematypes.SituationFacts
	reasons     situations.Reasons
	outcome     sitjudg.Outcome
	fingerprint string
}

// snapshotCandidate builds the candidate's facts, reasons, outcome and fingerprint. Only when the model judge
// is to decide, after collection, does it load the judge's context into the facts and their fingerprint.
func (s *SituationService) snapshotCandidate(ctx context.Context, situation *ent.Situation, input situations.EvaluationInput) (*candidateSnapshot, error) {
	outcomes, outcomesErr := s.priorOutcomes(ctx, situation.ID, input)
	if outcomesErr != nil {
		return nil, outcomesErr
	}
	input.PriorOutcomes = outcomes
	reasons := situations.CheckReasons(input.Facts())
	outcome := reasons.Outcome()
	if s.cfg.ModelJudge && outcome == sitjudg.OutcomeNeedsDecision && !input.Collecting() {
		judgeContext, contextErr := s.loadJudgeContext(ctx, situation.ID, input)
		if contextErr != nil {
			return nil, contextErr
		}
		input.Context = judgeContext
	}
	facts := input.Facts()
	fingerprint, fingerprintErr := reasons.Fingerprint(facts)
	if fingerprintErr != nil {
		return nil, fingerprintErr
	}
	snapshot := &candidateSnapshot{
		situationID: situation.ID,
		input:       input,
		facts:       facts,
		reasons:     reasons,
		outcome:     outcome,
		fingerprint: fingerprint,
	}
	return snapshot, nil
}

// recordJudgment records the judgment of the snapshot's facts at the processing time and raises the candidate automatically when it decides to.
func (s *SituationService) recordJudgment(ctx context.Context, situation *ent.Situation, snapshot *candidateSnapshot, judgment situations.Judgment, now time.Time) error {
	client := s.db.Client(ctx)
	createJudgment := client.SituationJudgment.Create().
		SetSituationID(situation.ID).
		SetJudgedAt(now).
		SetOutcome(snapshot.outcome).
		SetDecision(judgment.Decision).
		SetReasons(snapshot.reasons).
		SetCitedReasons(judgment.Cited).
		SetFacts(snapshot.facts).
		SetExplanation(judgment.Explanation).
		SetJudge(judgment.Judge).
		SetFingerprint(snapshot.fingerprint)
	if createErr := createJudgment.Exec(ctx); createErr != nil {
		return fmt.Errorf("record situation judgment: %w", createErr)
	}
	if judgment.Decision != sitjudg.DecisionRaise {
		return nil
	}
	return s.raiseAutomatically(ctx, situation, judgment.Cited, now)
}

// priorOutcomes counts, for each kind and source of the situation's observations, the other situations
// opened within PastIncidentLookback with an observation of that kind from that source: raised, muted as
// not noteworthy, and linked to an incident.
func (s *SituationService) priorOutcomes(ctx context.Context, situationID uuid.UUID, input situations.EvaluationInput) (map[schematypes.SituationObservationKind]map[uuid.UUID]schematypes.SituationPriorOutcomeFacts, error) {
	outcomes := make(map[schematypes.SituationObservationKind]map[uuid.UUID]schematypes.SituationPriorOutcomeFacts)
	alertDefinitionIDs := mapset.NewSet[uuid.UUID]()
	for _, member := range input.Members {
		kind := member.Observation.Ref.Kind()
		switch kind {
		case schematypes.SituationObservationKindAlertEpisode:
			alertDefinitionIDs.Add(member.Observation.SourceID)
		default:
			panic(fmt.Sprintf("unhandled situation observation kind %q", kind))
		}
		if outcomes[kind] == nil {
			outcomes[kind] = make(map[uuid.UUID]schematypes.SituationPriorOutcomeFacts)
		}
		outcomes[kind][member.Observation.SourceID] = schematypes.SituationPriorOutcomeFacts{}
	}
	if alertDefinitionIDs.Cardinality() == 0 {
		return outcomes, nil
	}
	// Ent's group-by cannot join the observations' alert episodes or filter an aggregate, so the grouping is
	// written on the selector.
	countBySource := func(sel *sql.Selector) {
		// Joining aliases the tables, so their columns are read after the joins.
		observations := sql.Table(sitobs.Table)
		episodes := sql.Table(ale.Table)
		sel.Join(observations).
			On(sel.C(sit.FieldID), observations.C(sitobs.FieldSituationID)).
			Join(episodes).
			On(observations.C(sitobs.FieldAlertEpisodeID), episodes.C(ale.FieldID))
		source := episodes.C(ale.FieldAlertDefinitionID)
		sources := make([]driver.Value, 0, alertDefinitionIDs.Cardinality())
		for _, id := range alertDefinitionIDs.ToSlice() {
			sources = append(sources, id)
		}
		incidentLinks := sql.Table(sit.IncidentsTable)
		linked := sql.Select().From(incidentLinks)
		linked.Select(incidentLinks.C(sit.IncidentsPrimaryKey[1])).
			Where(sql.ColumnsEQ(incidentLinks.C(sit.IncidentsPrimaryKey[1]), sel.C(sit.FieldID)))
		countWhere := func(condition sql.Querier) sql.Querier {
			return sql.ExprFunc(func(b *sql.Builder) {
				b.WriteString(fmt.Sprintf("count(DISTINCT %s) FILTER (WHERE ", sel.C(sit.FieldID))).
					Join(condition).
					WriteString(")")
			})
		}
		sel.Where(sql.InValues(source, sources...)).
			GroupBy(source).
			Select(sql.As(source, "source_id")).
			AppendSelectExprAs(countWhere(sql.NotNull(sel.C(sit.FieldRaisedAt))), "raised").
			AppendSelectExprAs(countWhere(sql.EQ(sel.C(sit.FieldMuteReason), string(sit.MuteReasonNotNoteworthy))), "muted").
			AppendSelectExprAs(countWhere(sql.Exists(linked)), "incident_linked")
	}
	queryOutcomes := s.db.Client(ctx).Situation.Query().
		Where(
			sit.IDNEQ(situationID),
			sit.OpenedAtGTE(input.Now.Add(-situations.PastIncidentLookback)),
		).
		Modify(countBySource)
	var counts []struct {
		SourceID       uuid.UUID `json:"source_id"`
		Raised         int       `json:"raised"`
		Muted          int       `json:"muted"`
		IncidentLinked int       `json:"incident_linked"`
	}
	if scanErr := queryOutcomes.Scan(ctx, &counts); scanErr != nil {
		return nil, fmt.Errorf("count prior situation outcomes: %w", scanErr)
	}
	for _, count := range counts {
		outcomes[schematypes.SituationObservationKindAlertEpisode][count.SourceID] = schematypes.SituationPriorOutcomeFacts{
			Raised:             count.Raised,
			MutedNotNoteworthy: count.Muted,
			IncidentLinked:     count.IncidentLinked,
		}
	}
	return outcomes, nil
}

// raiseAutomatically raises the candidate with no user, citing its reasons. A candidate investigated before
// it was raised is evaluated again at once, so its investigation catches up with the evidence that changed
// while it was held. Otherwise the investigation starts unless the automatic limit is reached or the budget is
// used, and which of them is recorded as the reason none started; a person can start it.
func (s *SituationService) raiseAutomatically(ctx context.Context, situation *ent.Situation, cited []schematypes.SituationRaiseReason, now time.Time) error {
	reasons := make([]string, len(cited))
	for i, reason := range cited {
		reasons[i] = string(reason)
	}
	params := rez.RaiseSituationParams{Reason: strings.Join(reasons, ", ")}
	if raiseErr := s.raiseLocked(ctx, situation, params, now); raiseErr != nil {
		return raiseErr
	}
	if situation.InvestigationID != nil {
		return s.requestEvaluation(ctx, situation.ID)
	}
	notStarted, startErr := s.startInvestigationAutomatically(ctx, situation, now)
	if startErr != nil || notStarted == nil {
		return startErr
	}
	return s.recordInvestigationNotStarted(ctx, situation.ID, *notStarted)
}

// startEarly investigates a critical candidate before it is raised. Over the budget or the automatic limit it
// starts nothing, and the candidate waits for a later evaluation. A start skipped over budget is not a
// refused request, so the budget is read rather than checked.
func (s *SituationService) startEarly(ctx context.Context, situation *ent.Situation, now time.Time) error {
	budget, budgetErr := s.agents.GetAgentTokenBudget(ctx)
	if budgetErr != nil {
		return fmt.Errorf("read agent token budget: %w", budgetErr)
	}
	if budget.Exhausted() {
		return nil
	}
	_, startErr := s.startInvestigationAutomatically(ctx, situation, now)
	return startErr
}

// startInvestigationAutomatically starts the situation's investigation on Rezible's own behalf. It returns why
// none started when the tenant's investigations started this way within AutoInvestigationWindow have reached
// AutoInvestigationLimit, or when the investigation budget is used. Concurrent evaluations may overshoot the
// limit by the number running at once.
func (s *SituationService) startInvestigationAutomatically(ctx context.Context, situation *ent.Situation, now time.Time) (*sit.InvestigationNotStartedReason, error) {
	countStarted := s.db.Client(ctx).Investigation.Query().
		Where(inv.StartedAutomaticallyAtGT(now.Add(-situations.AutoInvestigationWindow)))
	started, countErr := countStarted.Count(ctx)
	if countErr != nil {
		return nil, fmt.Errorf("count investigations started automatically: %w", countErr)
	}
	if started >= situations.AutoInvestigationLimit {
		return new(sit.InvestigationNotStartedReasonAutomaticLimit), nil
	}
	startErr := s.createInvestigation(ctx, situation, &now)
	if errors.Is(startErr, errs.ErrAgentTokenBudgetUsed) {
		return new(sit.InvestigationNotStartedReasonBudget), nil
	}
	return nil, startErr
}
