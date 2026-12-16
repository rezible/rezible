package db

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	irep "github.com/rezible/rezible/ent/investigationreport"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	lc "github.com/rezible/rezible/ent/learningcontradiction"
	ler "github.com/rezible/rezible/ent/learningextractionrun"
	ol "github.com/rezible/rezible/ent/operationallearning"
	ole "github.com/rezible/rezible/ent/operationallearningevidence"
	ols "github.com/rezible/rezible/ent/operationallearningsubject"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitact "github.com/rezible/rezible/ent/situationaction"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/learnings"
	"github.com/rezible/rezible/pkg/situations"
)

const (
	// maxExpectedMutePatternCandidates bounds the expected mutes compared with a situation's pattern.
	maxExpectedMutePatternCandidates = 50
)

func (s *LearningExtractionService) GetLearningExtractionContext(ctx context.Context, runID uuid.UUID) (*rez.LearningExtractionContext, error) {
	client := s.db.Client(ctx)
	run, runErr := client.LearningExtractionRun.Get(ctx, runID)
	if runErr != nil {
		return nil, fmt.Errorf("query learning extraction run: %w", runErr)
	}
	extraction := &rez.LearningExtractionContext{Run: run}

	var situationIDs []uuid.UUID
	var verificationPred = ov.ID(run.SourceID)
	if run.SourceKind == ler.SourceKindSituation {
		situationIDs = []uuid.UUID{run.SourceID}
		listed, outcomesErr := s.outcomes.ListSituationOutcomes(ctx, run.SourceID)
		if outcomesErr != nil {
			return nil, fmt.Errorf("list situation outcomes: %w", outcomesErr)
		}
		ids := make([]uuid.UUID, len(listed.Verifications))
		for index, verification := range listed.Verifications {
			ids[index] = verification.ID
		}
		verificationPred = ov.IDIn(ids...)
	}
	queryVerifications := client.OutcomeVerification.Query().
		Where(verificationPred, currentOutcome()).
		WithWatch(func(q *ent.WatchQuery) {
			q.WithKnowledgeEntity().
				WithCheckResults(func(q *ent.WatchCheckResultQuery) {
					q.Order(wcr.ByBucketStart(sql.OrderAsc()), wcr.ByID(sql.OrderAsc()))
				})
		}).
		Order(ov.ByCreatedAt(sql.OrderAsc()))
	verifications, verificationsErr := queryVerifications.All(ctx)
	if verificationsErr != nil {
		return nil, fmt.Errorf("query outcome verifications: %w", verificationsErr)
	}
	extraction.Verifications = verifications

	changePointIDs := mapset.NewSet[uuid.UUID]()
	watched := mapset.NewSet[uuid.UUID]()
	for _, verification := range verifications {
		if verification.SituationID != nil && !slices.Contains(situationIDs, *verification.SituationID) {
			situationIDs = append(situationIDs, *verification.SituationID)
		}
		if watch := verification.Edges.Watch; watch != nil {
			if watch.EnvironmentID != nil {
				extraction.EnvironmentID = *watch.EnvironmentID
			}
			if watch.ChangePointID != nil {
				changePointIDs.Add(*watch.ChangePointID)
			}
			if service := watch.Edges.KnowledgeEntity; service != nil && watched.Add(service.ID) {
				extraction.WatchedServices = append(extraction.WatchedServices, service)
			}
		}
	}

	actionIDs := mapset.NewSet[uuid.UUID]()
	for _, situationID := range situationIDs {
		loaded, loadErr := s.loadExtractionSituation(ctx, situationID)
		if loadErr != nil {
			return nil, loadErr
		}
		if loaded == nil {
			continue
		}
		actions, actionsErr := s.situations.ListSituationActions(ctx, situationID)
		if actionsErr != nil {
			return nil, fmt.Errorf("list situation actions: %w", actionsErr)
		}
		loaded.ActionCount = len(actions)
		extraction.Situations = append(extraction.Situations, *loaded)
		extraction.EnvironmentID = loaded.Situation.EnvironmentID
		for _, action := range actions {
			if !actionIDs.Add(action.ID) {
				continue
			}
			extraction.Actions = append(extraction.Actions, action)
			if action.ChangePointID != nil {
				changePointIDs.Add(*action.ChangePointID)
			}
		}
	}

	changes, changesErr := s.loadExtractionChanges(ctx, changePointIDs.ToSlice())
	if changesErr != nil {
		return nil, changesErr
	}
	extraction.Changes = changes

	recalled, counted, recallErr := s.recallScopeLearnings(ctx, extraction)
	if recallErr != nil {
		return nil, recallErr
	}
	extraction.Learnings, extraction.CountedLearningIDs = recalled, counted
	extraction.Current = s.contextVersion(extraction).covers(run)
	return extraction, nil
}

// loadExtractionSituation loads the situation with the entities of its observations' scopes, the summary of its
// investigation's latest report, its expected mutes and its closure note; nil when it no longer exists.
func (s *LearningExtractionService) loadExtractionSituation(ctx context.Context, situationID uuid.UUID) (*rez.LearningExtractionSituation, error) {
	client := s.db.Client(ctx)
	querySituation := client.Situation.Query().
		Where(sit.ID(situationID)).
		WithObservations()
	situation, queryErr := querySituation.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query situation: %w", queryErr)
	}
	loaded := &rez.LearningExtractionSituation{Situation: situation}

	refs := make([]rez.SituationObservationRef, len(situation.Edges.Observations))
	for index, observation := range situation.Edges.Observations {
		refs[index] = observation.Ref()
	}
	scopes, scopesErr := s.situations.LoadObservationScopes(ctx, refs)
	if scopesErr != nil {
		return nil, fmt.Errorf("load situation observation scopes: %w", scopesErr)
	}
	for _, member := range situations.RuntimeEntities(scopes) {
		loaded.Entities = append(loaded.Entities, member.Entity)
	}

	if situation.InvestigationID != nil {
		queryReport := client.InvestigationReport.Query().
			Where(irep.InvestigationID(*situation.InvestigationID)).
			Order(irep.ByCreatedAt(sql.OrderDesc()))
		report, reportErr := queryReport.First(ctx)
		if reportErr != nil {
			if !ent.IsNotFound(reportErr) {
				return nil, fmt.Errorf("query investigation report: %w", reportErr)
			}
		}
		if report != nil {
			loaded.ReportSummary = report.Summary
		}
	}
	mutes, mutesErr := s.expectedMutes(ctx, situation)
	if mutesErr != nil {
		return nil, mutesErr
	}
	loaded.ExpectedMutes = mutes
	note, noteErr := s.closureNote(ctx, situation)
	if noteErr != nil {
		return nil, noteErr
	}
	loaded.ClosureNote = note
	return loaded, nil
}

// closureNote is the note the person who closed the situation wrote; nil when it is open, was closed by
// Rezible, or was closed without a note.
func (s *LearningExtractionService) closureNote(ctx context.Context, situation *ent.Situation) (*rez.LearningClosureNote, error) {
	if situation.ClosedAt == nil {
		return nil, nil
	}
	queryClose := s.db.Client(ctx).SituationAction.Query().
		Where(
			sitact.SituationID(situation.ID),
			sitact.ActionEQ(sitact.ActionClosed),
			sitact.UserIDNotNil(),
		).
		WithUser().
		Order(sitact.ByAt(sql.OrderDesc()))
	closed, queryErr := queryClose.First(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query situation close: %w", queryErr)
	}
	note := strings.TrimSpace(closed.Reason)
	if note == "" {
		return nil, nil
	}
	author := "a responder"
	if user := closed.Edges.User; user != nil && strings.TrimSpace(user.Name) != "" {
		author = user.Name
	}
	return &rez.LearningClosureNote{Author: author, Note: note, At: closed.At}, nil
}

// expectedMutes counts the situations muted as expected on the situation's pattern, itself included: those in
// its environment whose observations come from the same set of sources. A situation with a source-less
// observation shares its pattern with no other. Zero when the situation was not muted as expected.
func (s *LearningExtractionService) expectedMutes(ctx context.Context, situation *ent.Situation) (int, error) {
	if situation.MuteReason == nil || *situation.MuteReason != sit.MuteReasonExpected {
		return 0, nil
	}
	mutes := 1
	pattern, patterned := s.observationPattern(situation.Edges.Observations)
	if !patterned {
		return mutes, nil
	}
	queryCandidates := s.db.Client(ctx).Situation.Query().
		Where(
			sit.IDNEQ(situation.ID),
			sit.EnvironmentID(situation.EnvironmentID),
			sit.MuteReasonEQ(sit.MuteReasonExpected),
			sit.HasObservationsWith(sitobs.ObservationSourceIDIn(pattern.ToSlice()...)),
		).
		WithObservations().
		Limit(maxExpectedMutePatternCandidates)
	candidates, queryErr := queryCandidates.All(ctx)
	if queryErr != nil {
		return 0, fmt.Errorf("query expected mutes: %w", queryErr)
	}
	for _, candidate := range candidates {
		if candidatePattern, candidatePatterned := s.observationPattern(candidate.Edges.Observations); candidatePatterned && candidatePattern.Equal(pattern) {
			mutes++
		}
	}
	return mutes, nil
}

// observationPattern is the set of sources of the observations, unless one has no source.
func (s *LearningExtractionService) observationPattern(observations []*ent.SituationObservation) (mapset.Set[uuid.UUID], bool) {
	pattern := mapset.NewSet[uuid.UUID]()
	for _, observation := range observations {
		if observation.ObservationSourceID == nil {
			return nil, false
		}
		pattern.Add(*observation.ObservationSourceID)
	}
	return pattern, pattern.Cardinality() > 0
}

// loadExtractionChanges loads the changes with the entities they involved.
func (s *LearningExtractionService) loadExtractionChanges(ctx context.Context, ids []uuid.UUID) ([]rez.LearningExtractionChange, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	queryChanges := s.db.Client(ctx).ChangePoint.Query().
		Where(cp.IDIn(ids...)).
		WithDeploymentDetails().
		WithInvolvement(func(q *ent.ChangePointInvolvementQuery) {
			q.WithSubjectAlias()
		}).
		Order(cp.ByOccurredAt(sql.OrderAsc()), cp.ByID())
	points, queryErr := queryChanges.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query extraction changes: %w", queryErr)
	}
	changes := make([]rez.LearningExtractionChange, len(points))
	for index, point := range points {
		change := rez.LearningExtractionChange{ChangePoint: point}
		entities := mapset.NewSet[uuid.UUID]()
		for _, involvement := range point.Edges.Involvement {
			if alias := involvement.Edges.SubjectAlias; alias != nil && alias.EntityID != nil && entities.Add(*alias.EntityID) {
				change.EntityIDs = append(change.EntityIDs, *alias.EntityID)
			}
		}
		changes[index] = change
	}
	return changes, nil
}

// recallScopeLearnings recalls the active learnings about the run's scope entities, and lists those already holding one of the run's observations.
func (s *LearningExtractionService) recallScopeLearnings(ctx context.Context, extraction *rez.LearningExtractionContext) ([]rez.RecalledOperationalLearning, []uuid.UUID, error) {
	scope := newExtractionScope(extraction)
	params := rez.RecallOperationalMemoryParams{
		EntityIDs: scope.entityIDs.ToSlice(),
		Limit:     rezai.MaxRecalledLearnings,
	}
	if extraction.EnvironmentID != uuid.Nil {
		params.EnvironmentID = &extraction.EnvironmentID
	}
	if len(params.EntityIDs) == 0 {
		return nil, nil, nil
	}
	recalled, recallErr := s.learnings.RecallOperationalMemory(ctx, params)
	if recallErr != nil {
		return nil, nil, fmt.Errorf("recall scope learnings: %w", recallErr)
	}
	keys := make([]string, len(scope.observations))
	for index, observation := range scope.observations {
		keys[index] = observation.key
	}
	queryCounted := s.db.Client(ctx).OperationalLearning.Query().
		Where(ol.HasEvidenceWith(ole.ObservationKeyIn(keys...)))
	countedIDs, countedErr := queryCounted.IDs(ctx)
	if countedErr != nil {
		return nil, nil, fmt.Errorf("query learnings holding the observations: %w", countedErr)
	}
	return recalled.Learnings, countedIDs, nil
}

// extractionObservation is one underlying observation in a run's evidence: an outcome verification, measured by
// its watch or stated by a person, or the close of a situation. Its key is the verification's, which the outcome
// service computes from the watch's facts, or the closed situation's. Whichever source reaches an observation,
// its key is the same, so it counts once for a learning.
type extractionObservation struct {
	key          string
	verification *ent.OutcomeVerification
	// situation is the closed situation, when verification is nil.
	situation *ent.Situation
	// owners are the run's situations the verification is an outcome of: its own situation, and the run's
	// situation source, which lists the outcomes of the watches it observes however they are linked.
	owners mapset.Set[uuid.UUID]
}

// measured reports whether the observation is a verification whose watch measured its verdict.
func (o *extractionObservation) measured() bool {
	return o.verification != nil && o.verification.WatchID != nil && o.verification.RecoveryVerdict != ov.RecoveryVerdictUnknown
}

// recoveryWithAction reports whether the observation is a recovery of a situation it is an outcome of with at
// least one recorded action. Rezible does not judge which action helped; a person confirms that.
func (o *extractionObservation) recoveryWithAction(scope *extractionScope) bool {
	if o.verification == nil || o.verification.RecoveryVerdict != ov.RecoveryVerdictRecovered || o.owners == nil {
		return false
	}
	for owner := range o.owners.Iter() {
		if scope.situations[owner].ActionCount > 0 {
			return true
		}
	}
	return false
}

// evidenceRef is the evidence row the observation adds to a learning: its watch, its stated outcome's
// situation, or the closed situation.
func (o *extractionObservation) evidenceRef() rez.OperationalLearningEvidenceRef {
	ref := rez.OperationalLearningEvidenceRef{ObservationKey: o.key}
	switch {
	case o.verification != nil && o.verification.WatchID != nil:
		ref.WatchID = o.verification.WatchID
	case o.verification != nil:
		ref.SituationID = o.verification.SituationID
	default:
		ref.SituationID = &o.situation.ID
	}
	return ref
}

// extractionScope is what a run's decisions may name: the entities of its situations' scopes, its watched
// services and the entities its changes involved; its situations and changes as evidence; its underlying
// observations and what cites each.
type extractionScope struct {
	entityIDs      mapset.Set[uuid.UUID]
	situationIDs   []uuid.UUID
	changePointIDs []uuid.UUID

	// situationEntityIDs are the entities of the situations' scopes, which any decision may name.
	situationEntityIDs mapset.Set[uuid.UUID]
	changeEntityIDs    map[uuid.UUID][]uuid.UUID
	observations       []*extractionObservation
	// readObservations, changeObservations and situationObservations are the observations a cited provider read,
	// change or situation stands for: a watch's bucket read and watched change, and a situation's outcomes and,
	// with evidence of its own, its close.
	readObservations      map[uuid.UUID][]*extractionObservation
	changeObservations    map[uuid.UUID][]*extractionObservation
	situationObservations map[uuid.UUID][]*extractionObservation
	situations            map[uuid.UUID]rez.LearningExtractionSituation
}

func newExtractionScope(extraction *rez.LearningExtractionContext) *extractionScope {
	scope := &extractionScope{
		entityIDs:             mapset.NewSet[uuid.UUID](),
		situationEntityIDs:    mapset.NewSet[uuid.UUID](),
		changeEntityIDs:       make(map[uuid.UUID][]uuid.UUID),
		readObservations:      make(map[uuid.UUID][]*extractionObservation),
		changeObservations:    make(map[uuid.UUID][]*extractionObservation),
		situationObservations: make(map[uuid.UUID][]*extractionObservation),
		situations:            make(map[uuid.UUID]rez.LearningExtractionSituation),
	}
	for _, situation := range extraction.Situations {
		scope.situationIDs = append(scope.situationIDs, situation.Situation.ID)
		scope.situations[situation.Situation.ID] = situation
		for _, entity := range situation.Entities {
			scope.entityIDs.Add(entity.ID)
			scope.situationEntityIDs.Add(entity.ID)
		}
	}
	for _, service := range extraction.WatchedServices {
		scope.entityIDs.Add(service.ID)
	}
	for _, change := range extraction.Changes {
		scope.changePointIDs = append(scope.changePointIDs, change.ChangePoint.ID)
		scope.entityIDs.Append(change.EntityIDs...)
		scope.changeEntityIDs[change.ChangePoint.ID] = change.EntityIDs
	}

	watchedSituations := mapset.NewSet[uuid.UUID]()
	for _, verification := range extraction.Verifications {
		observation := &extractionObservation{key: verification.ObservationKey, verification: verification}
		scope.observations = append(scope.observations, observation)
		if watch := verification.Edges.Watch; watch != nil {
			if changePointID := watch.ChangePointID; changePointID != nil {
				scope.changeObservations[*changePointID] = scope.appendObservation(scope.changeObservations[*changePointID], observation)
			}
			for _, bucket := range watch.Edges.CheckResults {
				if bucket.ProviderReadID != nil {
					scope.readObservations[*bucket.ProviderReadID] = scope.appendObservation(scope.readObservations[*bucket.ProviderReadID], observation)
				}
			}
		}
		// Citing a situation cites its outcomes: a watch it observes is the same observation however it is
		// reached, and its stated outcome is one.
		owners := mapset.NewSet[uuid.UUID]()
		if verification.SituationID != nil {
			owners.Add(*verification.SituationID)
		}
		if extraction.Run.SourceKind == ler.SourceKindSituation {
			owners.Add(extraction.Run.SourceID)
		}
		observation.owners = owners
		for owner := range owners.Iter() {
			scope.situationObservations[owner] = scope.appendObservation(scope.situationObservations[owner], observation)
			if verification.WatchID != nil {
				watchedSituations.Add(owner)
			}
		}
	}
	for _, loaded := range extraction.Situations {
		situation := loaded.Situation
		if !situations.ClosedUnmerged(situation) {
			continue
		}
		// The close is an observation of its own only with evidence a watch did not already give: its closer's
		// note, its expected mute, or, without a watch, what its investigation and actions found.
		if loaded.ClosureNote == nil && loaded.ExpectedMutes == 0 && watchedSituations.Contains(situation.ID) {
			continue
		}
		observation := &extractionObservation{key: learnings.ObservationKey(learnings.ClosedSituationObservationKind, []uuid.UUID{situation.ID}), situation: situation}
		scope.observations = append(scope.observations, observation)
		scope.situationObservations[situation.ID] = append(scope.situationObservations[situation.ID], observation)
	}
	return scope
}

// appendObservation adds the observation to those a citation stands for, once.
func (e *extractionScope) appendObservation(observations []*extractionObservation, observation *extractionObservation) []*extractionObservation {
	if slices.Contains(observations, observation) {
		return observations
	}
	return append(observations, observation)
}

// citedEvidence is what one decision cites, mapped to the run's underlying observations.
type citedEvidence struct {
	observations []*extractionObservation
	// refs are the evidence rows the decision adds, one per cited observation, each with the cited provider reads
	// and changes that stand for it or for no observation.
	refs []rez.OperationalLearningEvidenceRef
	// situationIDs are the situations cited directly.
	situationIDs mapset.Set[uuid.UUID]
	// entityIDs are what the decision may name as subjects: the situations' entities, the watched services of the
	// verifications it cites, and the entities of the changes it cites, directly or as a cited watch's change.
	entityIDs mapset.Set[uuid.UUID]
	// aboutIDs are what the cited observations are about, which a reinforced or contradicted learning must be
	// about: a cited watch's service and change, a cited stated outcome's or close's situation entities, and the
	// cited changes' entities.
	aboutIDs mapset.Set[uuid.UUID]
}

func (c *citedEvidence) keys() []string {
	keys := make([]string, len(c.observations))
	for index, observation := range c.observations {
		keys[index] = observation.key
	}
	return keys
}

// cite maps the decision's resolved citations to the observations they stand for.
func (e *extractionScope) cite(resolved *resolvedCitations) *citedEvidence {
	cited := &citedEvidence{
		situationIDs: mapset.NewSet[uuid.UUID](),
		entityIDs:    e.situationEntityIDs.Clone(),
		aboutIDs:     mapset.NewSet[uuid.UUID](),
	}
	if resolved == nil {
		return cited
	}
	readsOf := make(map[*extractionObservation][]uuid.UUID)
	changesOf := make(map[*extractionObservation][]uuid.UUID)
	var unmappedReads, unmappedChanges []uuid.UUID
	var ordered []*extractionObservation
	add := func(observation *extractionObservation) {
		if !slices.Contains(ordered, observation) {
			ordered = append(ordered, observation)
		}
	}
	for _, read := range resolved.providerReads {
		observations := e.readObservations[read.ID]
		if len(observations) == 0 {
			unmappedReads = append(unmappedReads, read.ID)
		}
		for _, observation := range observations {
			add(observation)
			readsOf[observation] = append(readsOf[observation], read.ID)
		}
	}
	for _, changeID := range resolved.changePointIDs {
		cited.entityIDs.Append(e.changeEntityIDs[changeID]...)
		cited.aboutIDs.Append(e.changeEntityIDs[changeID]...)
		observations := e.changeObservations[changeID]
		if len(observations) == 0 {
			unmappedChanges = append(unmappedChanges, changeID)
		}
		for _, observation := range observations {
			add(observation)
			changesOf[observation] = append(changesOf[observation], changeID)
		}
	}
	for _, situationID := range resolved.situationIDs {
		cited.situationIDs.Add(situationID)
		for _, observation := range e.situationObservations[situationID] {
			add(observation)
		}
	}
	for _, observation := range ordered {
		switch {
		case observation.verification != nil && observation.verification.Edges.Watch != nil:
			watch := observation.verification.Edges.Watch
			if entityID := watch.KnowledgeEntityID; entityID != nil {
				cited.entityIDs.Add(*entityID)
				cited.aboutIDs.Add(*entityID)
			}
			if changePointID := watch.ChangePointID; changePointID != nil {
				cited.entityIDs.Append(e.changeEntityIDs[*changePointID]...)
				cited.aboutIDs.Append(e.changeEntityIDs[*changePointID]...)
			}
		case observation.verification != nil && observation.verification.SituationID != nil:
			for _, entity := range e.situations[*observation.verification.SituationID].Entities {
				cited.aboutIDs.Add(entity.ID)
			}
		case observation.situation != nil:
			for _, entity := range e.situations[observation.situation.ID].Entities {
				cited.aboutIDs.Add(entity.ID)
			}
		}
		ref := observation.evidenceRef()
		ref.CitedProviderReadIDs = append(append([]uuid.UUID{}, readsOf[observation]...), unmappedReads...)
		ref.CitedChangePointIDs = append(append([]uuid.UUID{}, changesOf[observation]...), unmappedChanges...)
		cited.refs = append(cited.refs, ref)
	}
	cited.observations = ordered
	return cited
}

// validatedDecision is a decision that passed validation, with its record and what applying it writes.
type validatedDecision struct {
	params rez.LearningExtractionDecisionParams
	record schematypes.LearningExtractionDecision
	target *ent.OperationalLearning
	cited  *citedEvidence
}

func (s *LearningExtractionService) RecordLearningExtractionDecisions(ctx context.Context, params rez.RecordLearningExtractionDecisionsParams) ([]schematypes.LearningExtractionDecision, error) {
	if len(params.Decisions) > rezai.MaxLearningExtractionDecisions {
		return nil, fmt.Errorf("%w: record at most %d decisions", errs.ErrInvalidInput, rezai.MaxLearningExtractionDecisions)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) ([]schematypes.LearningExtractionDecision, error) {
		// The run's row lock makes a second recording, or the turn's end, wait and then find the run completed.
		lockRun := tx.LearningExtractionRun.Query().
			Where(ler.ID(params.RunID)).
			ForUpdate()
		run, lockErr := lockRun.Only(ctx)
		if lockErr != nil {
			return nil, fmt.Errorf("lock learning extraction run: %w", lockErr)
		}
		if run.Status != ler.StatusRunning || run.AgentTurnID == nil || *run.AgentTurnID != params.TurnID {
			return nil, fmt.Errorf("%w: this extraction's decisions are already recorded", errs.ErrConflict)
		}
		extraction, contextErr := s.GetLearningExtractionContext(ctx, run.ID)
		if contextErr != nil {
			return nil, contextErr
		}
		// The turn was prompted with the evidence version the run was created for, and the decisions are
		// validated and written against the evidence loaded here. When that is another version, the decisions
		// answer evidence that no longer stands, so none applies and the run is left running. When the turn ends,
		// onAgentTurnUpdated finds the run's evidence version stale and restarts it at the current one.
		if !extraction.Current {
			return nil, fmt.Errorf("%w: the outcome's evidence changed after this extraction started; the extraction restarts with it", errs.ErrConflict)
		}
		// The turn's row lock, taken after the run's, keeps the decisions from committing after the turn's attempt
		// ended.
		turn, claimErr := s.attempts.lockClaimedTurn(ctx, params.TurnID, params.AttemptID)
		if claimErr != nil {
			return nil, fmt.Errorf("%w: the extractor's attempt ended: %w", errs.ErrConflict, claimErr)
		}
		scope := newExtractionScope(extraction)
		citations := citationScope{
			agentSessionID:        turn.AgentSessionID,
			situationIDs:          scope.situationIDs,
			citableSituationIDs:   mapset.NewSet(scope.situationIDs...),
			citableChangePointIDs: mapset.NewSet(scope.changePointIDs...),
		}

		validated := make([]*validatedDecision, len(params.Decisions))
		targeted := make(map[uuid.UUID]schematypes.LearningExtractionAction)
		for index, decision := range params.Decisions {
			checked, validateErr := s.validateDecision(ctx, scope, extraction.EnvironmentID, citations, decision)
			if validateErr != nil {
				return nil, fmt.Errorf("decision %d: %w", index+1, validateErr)
			}
			if checked.target != nil {
				if previous, seen := targeted[checked.target.ID]; seen && previous != decision.Action {
					return nil, fmt.Errorf("%w: decision %d: one extraction cannot both reinforce and contradict a learning", errs.ErrInvalidInput, index+1)
				}
				targeted[checked.target.ID] = decision.Action
			}
			validated[index] = checked
		}

		records := make([]schematypes.LearningExtractionDecision, len(validated))
		for index, decision := range validated {
			if applyErr := s.applyDecision(ctx, run, extraction, decision); applyErr != nil {
				return nil, fmt.Errorf("apply decision %d: %w", index+1, applyErr)
			}
			records[index] = decision.record
		}
		completeRun := tx.LearningExtractionRun.UpdateOne(run).
			SetStatus(ler.StatusCompleted).
			SetDecisionsJSON(records).
			ClearError()
		if completeErr := completeRun.Exec(ctx); completeErr != nil {
			return nil, fmt.Errorf("complete learning extraction run: %w", completeErr)
		}
		return records, nil
	})
}

// validateDecision checks one decision against the observations it cites and the run's scope. Nothing is written.
func (s *LearningExtractionService) validateDecision(ctx context.Context, scope *extractionScope, environmentID uuid.UUID, citations citationScope, decision rez.LearningExtractionDecisionParams) (*validatedDecision, error) {
	checked := &validatedDecision{
		params: decision,
		record: schematypes.LearningExtractionDecision{Action: decision.Action, EvidenceRefs: decision.EvidenceIDs},
	}
	if checked.record.EvidenceRefs == nil {
		checked.record.EvidenceRefs = []uuid.UUID{}
	}
	var resolved *resolvedCitations
	if len(decision.EvidenceIDs) > 0 {
		resolvedCited, resolveErr := s.citations.resolve(ctx, citations, decision.EvidenceIDs)
		if resolveErr != nil {
			return nil, resolveErr
		}
		resolved = resolvedCited
	}
	checked.cited = scope.cite(resolved)
	if len(checked.cited.observations) == 0 {
		return nil, fmt.Errorf("%w: a decision cites the observations it rests on: an outcome's bucket reads or watched change, or a situation", errs.ErrInvalidInput)
	}

	switch decision.Action {
	case schematypes.LearningExtractionActionNew:
		return checked, s.validateNewDecision(ctx, scope, checked)
	case schematypes.LearningExtractionActionReinforce, schematypes.LearningExtractionActionContradict:
		if decision.TargetLearningID == nil {
			return nil, fmt.Errorf("%w: %s names its target_learning", errs.ErrInvalidInput, decision.Action)
		}
		target, targetErr := s.citedTarget(ctx, checked.cited, environmentID, *decision.TargetLearningID)
		if targetErr != nil {
			return nil, targetErr
		}
		checked.target = target
		checked.record.TargetLearningID = &target.ID
		if decision.Action == schematypes.LearningExtractionActionReinforce {
			if claimErr := checked.checkClaim(scope, target.Kind, target.Origin); claimErr != nil {
				return nil, claimErr
			}
			return checked, nil
		}
		rationale := strings.TrimSpace(decision.Rationale)
		if rationale == "" {
			return nil, fmt.Errorf("%w: a contradiction gives its rationale", errs.ErrInvalidInput)
		}
		proposed := strings.TrimSpace(decision.ProposedBody)
		if len([]rune(rationale)) > learnings.MaxBodyLength || len([]rune(proposed)) > learnings.MaxBodyLength {
			return nil, fmt.Errorf("%w: a rationale and a proposed body have at most %d characters", errs.ErrInvalidInput, learnings.MaxBodyLength)
		}
		checked.record.Rationale, checked.record.ProposedBody = rationale, proposed
		return checked, nil
	default:
		return nil, fmt.Errorf("%w: action must be new, reinforce or contradict", errs.ErrInvalidInput)
	}
}

// checkClaim checks that the observations the decision cites support a claim of the kind and origin: observed
// rests only on measured outcomes, a verified resolution only on recoveries of situations with a recorded action,
// and expected behaviour on a cited situation muted as expected twice on its pattern or closed with a note.
func (d *validatedDecision) checkClaim(scope *extractionScope, kind ol.Kind, origin ol.Origin) error {
	var verifications, measured, withAction int
	for _, observation := range d.cited.observations {
		if observation.verification == nil {
			continue
		}
		verifications++
		if observation.measured() {
			measured++
		}
		if observation.recoveryWithAction(scope) {
			withAction++
		}
	}
	if origin == ol.OriginObserved && (verifications == 0 || measured != verifications) {
		return fmt.Errorf("%w: an observed learning cites only outcomes a watch measured", errs.ErrInvalidInput)
	}
	switch kind {
	case ol.KindVerifiedResolution:
		if verifications == 0 || withAction != verifications {
			return fmt.Errorf("%w: a verified resolution cites only recoveries of situations with a recorded action", errs.ErrInvalidInput)
		}
	case ol.KindExpectedBehavior:
		supported := false
		for situationID := range d.cited.situationIDs.Iter() {
			situation := scope.situations[situationID]
			if situation.ExpectedMutes >= 2 || (situation.ExpectedMutes == 1 && situation.ClosureNote != nil) {
				supported = true
			}
		}
		if !supported {
			return fmt.Errorf("%w: expected behaviour cites a situation muted as expected twice on its pattern, or closed with a note", errs.ErrInvalidInput)
		}
	}
	return nil
}

// validateNewDecision checks a new learning's claim against the observations it cites, its subjects against what
// it cites.
func (s *LearningExtractionService) validateNewDecision(ctx context.Context, scope *extractionScope, checked *validatedDecision) error {
	decision := checked.params
	if decision.Origin != ol.OriginObserved && decision.Origin != ol.OriginInferred {
		return fmt.Errorf("%w: an extracted learning's origin is observed or inferred", errs.ErrInvalidInput)
	}
	if claimErr := checked.checkClaim(scope, decision.Kind, decision.Origin); claimErr != nil {
		return claimErr
	}

	if len(decision.Subjects) == 0 || len(decision.Subjects) > learnings.MaxSubjects {
		return fmt.Errorf("%w: a new learning names 1 to %d subjects", errs.ErrInvalidInput, learnings.MaxSubjects)
	}
	subjects, subjectsErr := s.citedSubjects(ctx, checked.cited.entityIDs, decision.Subjects)
	if subjectsErr != nil {
		return subjectsErr
	}
	checked.params.Subjects = subjects

	checked.record.Kind = string(decision.Kind)
	checked.record.Origin = string(decision.Origin)
	checked.record.Body = strings.TrimSpace(decision.Body)
	for _, subject := range subjects {
		if subject.EntityID != nil {
			checked.record.Subjects = append(checked.record.Subjects, *subject.EntityID)
		} else if subject.RelationshipID != nil {
			checked.record.Subjects = append(checked.record.Subjects, *subject.RelationshipID)
		}
	}
	return nil
}

// citedSubjects resolves the subjects to the entities the decision may name and relationships between two of
// them. A subject named as an entity that is a relationship is taken as the relationship.
func (s *LearningExtractionService) citedSubjects(ctx context.Context, allowed mapset.Set[uuid.UUID], subjects []rez.OperationalLearningSubjectRef) ([]rez.OperationalLearningSubjectRef, error) {
	resolved := make([]rez.OperationalLearningSubjectRef, 0, len(subjects))
	for _, subject := range subjects {
		var id uuid.UUID
		switch {
		case subject.EntityID != nil && subject.RelationshipID == nil:
			id = *subject.EntityID
			if allowed.Contains(id) {
				resolved = append(resolved, subject)
				continue
			}
		case subject.RelationshipID != nil && subject.EntityID == nil:
			id = *subject.RelationshipID
		default:
			return nil, fmt.Errorf("%w: a subject is one entity or one relationship", errs.ErrInvalidInput)
		}
		queryRelationship := s.db.Client(ctx).KnowledgeRelationship.Query().
			Where(
				knr.ID(id),
				knr.SourceEntityIDIn(allowed.ToSlice()...),
				knr.TargetEntityIDIn(allowed.ToSlice()...),
			)
		inScope, queryErr := queryRelationship.Exist(ctx)
		if queryErr != nil {
			return nil, fmt.Errorf("query subject relationship: %w", queryErr)
		}
		if !inScope {
			return nil, fmt.Errorf("%w: subject %s is not an entity of the situations, of a cited outcome's watch or of a cited change, or a relationship between two", errs.ErrInvalidInput, id)
		}
		resolved = append(resolved, rez.OperationalLearningSubjectRef{RelationshipID: &id})
	}
	return resolved, nil
}

// citedTarget locks the active learning a decision targets, which must be about what the decision's cited
// observations are about, and apply in the run's environment.
func (s *LearningExtractionService) citedTarget(ctx context.Context, cited *citedEvidence, environmentID uuid.UUID, learningID uuid.UUID) (*ent.OperationalLearning, error) {
	about := cited.aboutIDs.ToSlice()
	predicates := []predicate.OperationalLearning{
		ol.ID(learningID),
		ol.Or(
			ol.HasSubjectsWith(ols.KnowledgeEntityIDIn(about...)),
			ol.HasSubjectsWith(ols.HasKnowledgeRelationshipWith(knr.Or(
				knr.SourceEntityIDIn(about...),
				knr.TargetEntityIDIn(about...),
			))),
		),
	}
	// A learning of every environment applies here; another environment's does not.
	if environmentID != uuid.Nil {
		predicates = append(predicates, ol.Or(ol.EnvironmentIDIsNil(), ol.EnvironmentID(environmentID)))
	}
	// The row lock keeps a person's supersede or retire of the target, and another run's evidence or
	// contradiction for it, from interleaving with what is written for it here.
	lockTarget := s.db.Client(ctx).OperationalLearning.Query().
		Where(predicates...).
		ForUpdate()
	target, lockErr := lockTarget.Only(ctx)
	if lockErr != nil {
		if ent.IsNotFound(lockErr) {
			return nil, fmt.Errorf("%w: learning %s is not an existing learning about what the decision cites, in this environment", errs.ErrInvalidInput, learningID)
		}
		return nil, fmt.Errorf("lock target learning: %w", lockErr)
	}
	if target.Status != ol.StatusActive {
		return nil, fmt.Errorf("%w: learning %s is %s; only an active learning is reinforced or contradicted", errs.ErrInvalidInput, learningID, target.Status)
	}
	return target, nil
}

// applyDecision writes a validated decision and completes its record with what it changed.
func (s *LearningExtractionService) applyDecision(ctx context.Context, run *ent.LearningExtractionRun, extraction *rez.LearningExtractionContext, decision *validatedDecision) error {
	switch decision.params.Action {
	case schematypes.LearningExtractionActionNew:
		return s.applyNew(ctx, extraction, decision)
	case schematypes.LearningExtractionActionReinforce:
		decision.record.LearningID = &decision.target.ID
		return s.addObservations(ctx, decision.target, decision)
	default:
		return s.applyContradict(ctx, run, decision)
	}
}

// applyNew creates the learning, unless an active learning of its kind about one of its subjects already holds
// one of its cited observations: the same observation reached through another source creates no duplicate and
// changes nothing. Only a reinforcement adds evidence to an existing learning.
func (s *LearningExtractionService) applyNew(ctx context.Context, extraction *rez.LearningExtractionContext, decision *validatedDecision) error {
	params := decision.params
	var entityIDs, relationshipIDs []uuid.UUID
	for _, subject := range params.Subjects {
		if subject.EntityID != nil {
			entityIDs = append(entityIDs, *subject.EntityID)
		} else if subject.RelationshipID != nil {
			relationshipIDs = append(relationshipIDs, *subject.RelationshipID)
		}
	}
	queryDuplicate := s.db.Client(ctx).OperationalLearning.Query().
		Where(
			ol.StatusEQ(ol.StatusActive),
			ol.KindEQ(params.Kind),
			ol.HasEvidenceWith(ole.ObservationKeyIn(decision.cited.keys()...)),
			ol.HasSubjectsWith(ols.Or(ols.KnowledgeEntityIDIn(entityIDs...), ols.KnowledgeRelationshipIDIn(relationshipIDs...))),
		).
		Order(ol.ByCreatedAt())
	duplicate, duplicateErr := queryDuplicate.First(ctx)
	if duplicateErr != nil {
		if !ent.IsNotFound(duplicateErr) {
			return fmt.Errorf("query duplicate learning: %w", duplicateErr)
		}
	}
	if duplicate != nil {
		decision.record.LearningID = &duplicate.ID
		decision.record.Outcome = schematypes.LearningExtractionAlreadyRecorded
		return nil
	}

	createParams := rez.CreateOperationalLearningParams{
		OperationalLearningContent: rez.OperationalLearningContent{
			Kind:                    params.Kind,
			Body:                    params.Body,
			ApplicabilityConditions: params.ApplicabilityConditions,
			Subjects:                params.Subjects,
		},
		Origin:   params.Origin,
		Evidence: decision.cited.refs,
	}
	if extraction.EnvironmentID != uuid.Nil {
		createParams.EnvironmentID = &extraction.EnvironmentID
	}
	created, createErr := s.learnings.CreateOperationalLearning(ctx, createParams)
	if createErr != nil {
		return createErr
	}
	decision.record.LearningID = &created.ID
	decision.record.Outcome = schematypes.LearningExtractionCreated
	return nil
}

// addObservations adds the cited observations the locked learning does not hold yet to its evidence, counting each
// once and refreshing when it was last verified. Holding them all changes nothing.
func (s *LearningExtractionService) addObservations(ctx context.Context, learning *ent.OperationalLearning, decision *validatedDecision) error {
	client := s.db.Client(ctx)
	queryHeld := client.OperationalLearningEvidence.Query().
		Where(ole.LearningID(learning.ID), ole.ObservationKeyIn(decision.cited.keys()...))
	held, heldErr := queryHeld.All(ctx)
	if heldErr != nil {
		return fmt.Errorf("query learning evidence: %w", heldErr)
	}
	heldKeys := mapset.NewSet[string]()
	for _, evidence := range held {
		heldKeys.Add(evidence.ObservationKey)
	}
	var added []rez.OperationalLearningEvidenceRef
	for _, ref := range decision.cited.refs {
		if !heldKeys.Contains(ref.ObservationKey) {
			added = append(added, ref)
		}
	}
	if len(added) == 0 {
		decision.record.Outcome = schematypes.LearningExtractionAlreadyRecorded
		return nil
	}
	createEvidence := client.OperationalLearningEvidence.MapCreateBulk(added, func(c *ent.OperationalLearningEvidenceCreate, i int) {
		ref := added[i]
		c.SetLearningID(learning.ID).
			SetObservationKey(ref.ObservationKey).
			SetNillableSituationID(ref.SituationID).
			SetNillableWatchID(ref.WatchID).
			SetCitedProviderReadIds(ref.CitedProviderReadIDs).
			SetCitedChangePointIds(ref.CitedChangePointIDs)
	})
	if createErr := createEvidence.Exec(ctx); createErr != nil {
		return fmt.Errorf("add learning evidence: %w", createErr)
	}
	reinforce := client.OperationalLearning.UpdateOne(learning).
		AddCorroborationCount(len(added)).
		SetLastVerifiedAt(s.clock.Now())
	if updateErr := reinforce.Exec(ctx); updateErr != nil {
		return fmt.Errorf("reinforce learning: %w", updateErr)
	}
	decision.record.Outcome = schematypes.LearningExtractionReinforced
	return nil
}

// applyContradict records a contradiction of the cited observations the target's contradictions do not cover yet,
// disputes the target if it is not already disputed, and sends it to review past the review thresholds. The
// learning's body, status and confirmation stay.
func (s *LearningExtractionService) applyContradict(ctx context.Context, run *ent.LearningExtractionRun, decision *validatedDecision) error {
	client := s.db.Client(ctx)
	target := decision.target
	decision.record.LearningID = &target.ID
	queryExisting := client.LearningContradiction.Query().
		Where(lc.OperationalLearningID(target.ID))
	existing, existingErr := queryExisting.All(ctx)
	if existingErr != nil {
		return fmt.Errorf("query learning contradictions: %w", existingErr)
	}
	covered := mapset.NewSet[string]()
	for _, contradiction := range existing {
		covered.Append(contradiction.ObservationKeys...)
	}
	var uncovered []string
	for _, key := range decision.cited.keys() {
		if !covered.Contains(key) {
			uncovered = append(uncovered, key)
		}
	}
	if len(uncovered) == 0 {
		decision.record.Outcome = schematypes.LearningExtractionAlreadyRecorded
		return nil
	}
	now := s.clock.Now()
	createContradiction := client.LearningContradiction.Create().
		SetOperationalLearningID(target.ID).
		SetExtractionRunID(run.ID).
		SetObservationKeys(uncovered).
		SetRationale(decision.record.Rationale).
		SetEvidenceRefs(decision.record.EvidenceRefs).
		SetCreatedAt(now)
	if decision.record.ProposedBody != "" {
		createContradiction.SetProposedBody(decision.record.ProposedBody)
	}
	if createErr := createContradiction.Exec(ctx); createErr != nil {
		return fmt.Errorf("record learning contradiction: %w", createErr)
	}
	// Only an undisputed learning is disputed now; a dispute already open keeps its start, so the contradictions
	// recorded since, this run's earlier ones included, stay open.
	dispute := client.OperationalLearning.Update().
		Where(ol.ID(target.ID), ol.DisputedAtIsNil()).
		SetDisputedAt(now)
	if updateErr := dispute.Exec(ctx); updateErr != nil {
		return fmt.Errorf("dispute learning: %w", updateErr)
	}
	if reviewErr := s.learnings.ReviewContradictedLearning(ctx, target.ID); reviewErr != nil {
		return fmt.Errorf("review contradicted learning: %w", reviewErr)
	}
	decision.record.Outcome = schematypes.LearningExtractionContradicted
	return nil
}
