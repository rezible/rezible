package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	agtt "github.com/rezible/rezible/ent/agentturn"
	cp "github.com/rezible/rezible/ent/changepoint"
	ler "github.com/rezible/rezible/ent/learningextractionrun"
	ne "github.com/rezible/rezible/ent/normalizedevent"
	ol "github.com/rezible/rezible/ent/operationallearning"
	ole "github.com/rezible/rezible/ent/operationallearningevidence"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	provread "github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/situations"
)

// seedObservationKeyPrefix keys the evidence of a learning a scenario seeds, followed by the seed's ref.
const seedObservationKeyPrefix = "eval-seed:"

// learningExtractorHarness evaluates the learning extractor. Its setup raises a situation from setup events,
// captures setup deployments as its actions, seeds existing learnings about its entities and the outcome of its
// recovery, then requests extraction from that outcome, whose run starts the session.
type learningExtractorHarness struct {
	agentHarnessBase
	scopes      *investigationHarness
	situations  rez.SituationService
	learnings   rez.OperationalLearningService
	extractions rez.LearningExtractionService
	clock       rez.Clock

	// seeded holds each session's seeded learnings as setup left them, by ref, for comparing after the turn.
	seededMu sync.Mutex
	seeded   map[uuid.UUID]map[string]RecordedLearning
}

func newLearningExtractorHarness(deps *agentHarnessDeps) *learningExtractorHarness {
	return &learningExtractorHarness{
		agentHarnessBase: agentHarnessBase{db: deps.db},
		scopes:           newInvestigationHarness(deps),
		situations:       deps.situations,
		learnings:        deps.learnings,
		extractions:      deps.extractions,
		clock:            deps.clock,
		seeded:           make(map[uuid.UUID]map[string]RecordedLearning),
	}
}

// learningExtractorSetup is the situation, its actions, the learnings that already exist and the outcome the
// extractor decides from. Learning subjects are entity display names of the situation's scope; actions name setup
// deployment events.
type learningExtractorSetup struct {
	Situation struct {
		Title        string   `json:"title"`
		Observations []string `json:"observations"`
	} `json:"situation"`
	Actions   []string                `json:"actions,omitempty"`
	Learnings []learningExtractorSeed `json:"learnings,omitempty"`
	Outcome   struct {
		Verdict ov.RecoveryVerdict `json:"verdict"`
		Summary string             `json:"summary"`
	} `json:"outcome"`
}

type learningExtractorSeed struct {
	Ref      string   `json:"ref"`
	Kind     ol.Kind  `json:"kind"`
	Body     string   `json:"body"`
	Subjects []string `json:"subjects"`
	// Confirmed has the scenario's person confirm the learning still holds.
	Confirmed bool `json:"confirmed,omitempty"`
}

func (h *learningExtractorHarness) CheckKinds() []string {
	return learningExtractorCheckKinds
}

func (h *learningExtractorHarness) decodeSetup(raw json.RawMessage, setupEventRefs mapset.Set[string]) (*learningExtractorSetup, error) {
	var setup learningExtractorSetup
	if decodeErr := decodeStrict(raw, &setup); decodeErr != nil {
		return nil, fmt.Errorf("decode: %w", decodeErr)
	}
	if strings.TrimSpace(setup.Situation.Title) == "" || len(setup.Situation.Observations) == 0 {
		return nil, fmt.Errorf("the situation needs a title and observations")
	}
	for _, ref := range append(append([]string{}, setup.Situation.Observations...), setup.Actions...) {
		if !setupEventRefs.Contains(ref) {
			return nil, fmt.Errorf("%q is not a setup event", ref)
		}
	}
	if ov.RecoveryVerdictValidator(setup.Outcome.Verdict) != nil {
		return nil, fmt.Errorf("the outcome needs a recovery verdict")
	}
	seen := mapset.NewSet[string]()
	for _, seed := range setup.Learnings {
		if seed.Ref == "" || !seen.Add(seed.Ref) || len(seed.Subjects) == 0 || strings.TrimSpace(seed.Body) == "" {
			return nil, fmt.Errorf("each learning needs a unique ref, a body and subjects")
		}
	}
	return &setup, nil
}

func (h *learningExtractorHarness) ValidateSetup(raw json.RawMessage, setupEventRefs mapset.Set[string]) error {
	_, decodeErr := h.decodeSetup(raw, setupEventRefs)
	return decodeErr
}

func (h *learningExtractorHarness) Setup(ctx context.Context, raw json.RawMessage, observations map[string][]rez.SituationObservationRef) (uuid.UUID, error) {
	refs := mapset.NewSet[string]()
	for ref := range observations {
		refs.Add(ref)
	}
	setup, decodeErr := h.decodeSetup(raw, refs)
	if decodeErr != nil {
		return uuid.Nil, decodeErr
	}
	var situationObservations []rez.SituationObservationRef
	for _, ref := range setup.Situation.Observations {
		if len(observations[ref]) == 0 {
			return uuid.Nil, fmt.Errorf("event %s produced no observation", ref)
		}
		situationObservations = append(situationObservations, observations[ref]...)
	}
	created, createErr := h.situations.CreateSituation(ctx, rez.CreateSituationParams{Title: setup.Situation.Title, Observations: situationObservations})
	if createErr != nil {
		return uuid.Nil, fmt.Errorf("create the situation: %w", createErr)
	}
	if scopesErr := h.scopes.storeScopes(ctx, situationObservations); scopesErr != nil {
		return uuid.Nil, scopesErr
	}
	situation, raiseErr := h.situations.RaiseSituation(ctx, created.ID, rez.RaiseSituationParams{Reason: scenarioRaiseReason})
	if raiseErr != nil {
		return uuid.Nil, fmt.Errorf("raise the situation: %w", raiseErr)
	}

	actionIDs := make(map[string]uuid.UUID, len(setup.Actions))
	for _, ref := range setup.Actions {
		point, pointErr := h.changePoint(ctx, ref)
		if pointErr != nil {
			return uuid.Nil, pointErr
		}
		if captureErr := h.situations.CaptureDeploymentAction(ctx, point.ID); captureErr != nil {
			return uuid.Nil, fmt.Errorf("capture %s: %w", ref, captureErr)
		}
		actions, listErr := h.situations.ListSituationActions(ctx, situation.ID)
		if listErr != nil {
			return uuid.Nil, fmt.Errorf("list the situation's actions: %w", listErr)
		}
		for _, action := range actions {
			if action.ChangePointID != nil && *action.ChangePointID == point.ID {
				actionIDs[ref] = action.ID
			}
		}
		if _, captured := actionIDs[ref]; !captured {
			return uuid.Nil, fmt.Errorf("deployment %s was not captured as an action of the situation", ref)
		}
	}

	if seedErr := h.seedLearnings(ctx, situationObservations, setup.Learnings); seedErr != nil {
		return uuid.Nil, seedErr
	}
	verification, outcomeErr := h.seedOutcome(ctx, situation.ID, setup)
	if outcomeErr != nil {
		return uuid.Nil, outcomeErr
	}
	seeded, seededErr := h.seededLearnings(ctx)
	if seededErr != nil {
		return uuid.Nil, seededErr
	}
	source := rez.LearningExtractionSource{Kind: ler.SourceKindOutcomeVerification, ID: verification.ID}
	if requestErr := h.extractions.RequestLearningExtraction(ctx, source); requestErr != nil {
		return uuid.Nil, fmt.Errorf("request extraction: %w", requestErr)
	}
	sessionID, awaitErr := h.awaitSession(ctx, verification.ID)
	if awaitErr != nil {
		return uuid.Nil, awaitErr
	}
	h.seededMu.Lock()
	h.seeded[sessionID] = seeded
	h.seededMu.Unlock()
	return sessionID, nil
}

// changePoint is the change recorded from the setup event.
func (h *learningExtractorHarness) changePoint(ctx context.Context, ref string) (*ent.ChangePoint, error) {
	queryPoint := h.db.Client(ctx).ChangePoint.Query().
		Where(cp.HasLatestEventWith(ne.ProviderEventRef(ref)))
	point, queryErr := queryPoint.Only(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("find the change of event %s: %w", ref, queryErr)
	}
	return point, nil
}

// seedLearnings writes each seed as an inferred learning about entities of the situation's scope, its evidence
// keyed by the seed's ref.
func (h *learningExtractorHarness) seedLearnings(ctx context.Context, observations []rez.SituationObservationRef, seeds []learningExtractorSeed) error {
	if len(seeds) == 0 {
		return nil
	}
	scopes, scopesErr := h.situations.LoadObservationScopes(ctx, observations)
	if scopesErr != nil {
		return fmt.Errorf("load the situation's scopes: %w", scopesErr)
	}
	byName := make(map[string]uuid.UUID)
	for _, member := range situations.RuntimeEntities(scopes) {
		byName[member.Entity.State.DisplayName] = member.Entity.ID
	}
	queryEvent := h.db.Client(ctx).NormalizedEvent.Query().
		Order(ent.Asc(ne.FieldOccurredAt))
	event, eventErr := queryEvent.First(ctx)
	if eventErr != nil {
		return fmt.Errorf("find a setup event as the seeds' evidence: %w", eventErr)
	}
	for _, seed := range seeds {
		params := rez.CreateOperationalLearningParams{
			OperationalLearningContent: rez.OperationalLearningContent{Kind: seed.Kind, Body: seed.Body},
			Origin:                     ol.OriginInferred,
			Evidence:                   []rez.OperationalLearningEvidenceRef{{ObservationKey: seedObservationKeyPrefix + seed.Ref, NormalizedEventID: &event.ID}},
		}
		for _, name := range seed.Subjects {
			id, found := byName[name]
			if !found {
				return fmt.Errorf("learning %s: %q is not an entity of the situation's scope", seed.Ref, name)
			}
			params.Subjects = append(params.Subjects, rez.OperationalLearningSubjectRef{EntityID: &id})
		}
		created, createErr := h.learnings.CreateOperationalLearning(ctx, params)
		if createErr != nil {
			return fmt.Errorf("seed learning %s: %w", seed.Ref, createErr)
		}
		if seed.Confirmed {
			if _, confirmErr := h.learnings.ConfirmOperationalLearning(ctx, created.ID); confirmErr != nil {
				return fmt.Errorf("confirm seeded learning %s: %w", seed.Ref, confirmErr)
			}
		}
	}
	return nil
}

// seedOutcome records the outcome as stored state, as the outcome service records a verification, without the
// watch that would take hours of buckets to measure.
func (h *learningExtractorHarness) seedOutcome(ctx context.Context, situationID uuid.UUID, setup *learningExtractorSetup) (*ent.OutcomeVerification, error) {
	createVerification := h.db.Client(ctx).OutcomeVerification.Create().
		SetSituationID(situationID).
		SetObservationKey("eval-outcome:" + situationID.String()).
		SetRecoveryVerdict(setup.Outcome.Verdict).
		SetSummary(setup.Outcome.Summary).
		SetEvaluatedAt(h.clock.Now())
	verification, createErr := createVerification.Save(ctx)
	if createErr != nil {
		return nil, fmt.Errorf("seed the outcome: %w", createErr)
	}
	return verification, nil
}

// awaitSession waits for the verification's run to start its session.
func (h *learningExtractorHarness) awaitSession(ctx context.Context, verificationID uuid.UUID) (uuid.UUID, error) {
	var sessionID uuid.UUID
	waitErr := waitUntil(ctx, func() (string, error) {
		queryRun := h.db.Client(ctx).LearningExtractionRun.Query().
			Where(ler.SourceID(verificationID)).
			WithAgentTurn()
		run, queryErr := queryRun.Only(ctx)
		if queryErr != nil {
			return "", fmt.Errorf("find the extraction run: %w", queryErr)
		}
		switch run.Status {
		case ler.StatusPending:
			return "the extraction run to start", nil
		case ler.StatusDeferred:
			return "", fmt.Errorf("the extraction run was deferred: the learning extractor's budget is used")
		}
		if run.Edges.AgentTurn == nil {
			return "", fmt.Errorf("the extraction run is %s without a turn", run.Status)
		}
		sessionID = run.Edges.AgentTurn.AgentSessionID
		return "", nil
	})
	return sessionID, waitErr
}

func (h *learningExtractorHarness) Ask(context.Context, uuid.UUID, string, string) error {
	return fmt.Errorf("the learning extractor is not asked questions")
}

func (h *learningExtractorHarness) Raise(context.Context, uuid.UUID) error {
	return fmt.Errorf("the learning extractor has nothing to raise")
}

func (h *learningExtractorHarness) WaitForEvidence(context.Context, uuid.UUID, []uuid.UUID) error {
	return fmt.Errorf("the learning extractor reads no further evidence")
}

func (h *learningExtractorHarness) Records(ctx context.Context, sessionID uuid.UUID) (Records, error) {
	turns, tokens, countErr := h.countTurns(ctx, sessionID)
	if countErr != nil {
		return Records{}, countErr
	}
	reads, readsErr := h.loadReads(ctx, provread.AgentSessionID(sessionID))
	if readsErr != nil {
		return Records{}, readsErr
	}
	records := Records{Turns: turns, Tokens: tokens}
	for _, read := range reads {
		records.Reads = append(records.Reads, read)
	}

	queryRun := h.db.Client(ctx).LearningExtractionRun.Query().
		Where(ler.HasAgentTurnWith(agtt.AgentSessionID(sessionID)))
	run, runErr := queryRun.Only(ctx)
	if runErr != nil {
		return Records{}, fmt.Errorf("find the session's extraction run: %w", runErr)
	}
	extraction := LearningExtractionRecords{Status: run.Status.String(), Decisions: []RecordedDecision{}}
	if run.Error != nil {
		extraction.Error = *run.Error
	}
	for _, decision := range run.DecisionsJSON {
		citations, citeErr := h.resolveCitations(ctx, decision.EvidenceRefs)
		if citeErr != nil {
			return Records{}, citeErr
		}
		extraction.Decisions = append(extraction.Decisions, RecordedDecision{LearningExtractionDecision: decision, Citations: citations})
	}
	after, seededErr := h.seededLearnings(ctx)
	if seededErr != nil {
		return Records{}, seededErr
	}
	h.seededMu.Lock()
	before := h.seeded[sessionID]
	h.seededMu.Unlock()
	extraction.Seeds = make(map[string]SeededLearning, len(before))
	for ref, seed := range before {
		extraction.Seeds[ref] = SeededLearning{Before: seed, After: after[ref]}
	}
	records.LearningExtraction = extraction
	return records, nil
}

// seededLearnings loads the scenario's seeded learnings as they are now, by ref.
func (h *learningExtractorHarness) seededLearnings(ctx context.Context) (map[string]RecordedLearning, error) {
	querySeeds := h.db.Client(ctx).OperationalLearningEvidence.Query().
		Where(ole.ObservationKeyHasPrefix(seedObservationKeyPrefix)).
		WithLearning()
	seeds, seedsErr := querySeeds.All(ctx)
	if seedsErr != nil {
		return nil, fmt.Errorf("load the seeded learnings: %w", seedsErr)
	}
	seeded := make(map[string]RecordedLearning, len(seeds))
	for _, evidence := range seeds {
		learning := evidence.Edges.Learning
		recorded := RecordedLearning{
			ID:            learning.ID,
			Body:          learning.Body,
			Status:        learning.Status.String(),
			Disputed:      learning.DisputedAt != nil,
			Corroboration: learning.CorroborationCount,
		}
		if learning.ConfirmedAt != nil {
			confirmedAt := learning.ConfirmedAt.UTC()
			recorded.ConfirmedAt = &confirmedAt
		}
		seeded[strings.TrimPrefix(evidence.ObservationKey, seedObservationKeyPrefix)] = recorded
	}
	return seeded, nil
}

// resolveCitations names what each cited ID is: a provider read, a situation or a change.
func (h *learningExtractorHarness) resolveCitations(ctx context.Context, ids []uuid.UUID) ([]ResolvedCitation, error) {
	citations := make([]ResolvedCitation, 0, len(ids))
	for _, id := range ids {
		citation, resolveErr := h.resolveCitation(ctx, id)
		if resolveErr != nil {
			return nil, resolveErr
		}
		citations = append(citations, citation)
	}
	return citations, nil
}

// resolveCitation names what the cited ID is, or leaves its kind unknown when it is none of them.
func (h *learningExtractorHarness) resolveCitation(ctx context.Context, id uuid.UUID) (ResolvedCitation, error) {
	client := h.db.Client(ctx)
	citation := ResolvedCitation{Ref: id, Kind: "unknown"}
	queryRead := client.ProviderRead.Query().
		Where(provread.ID(id)).
		WithSubjectEntity()
	read, readErr := queryRead.Only(ctx)
	if readErr != nil {
		if !ent.IsNotFound(readErr) {
			return citation, fmt.Errorf("resolve cited read: %w", readErr)
		}
	} else {
		citation.Kind, citation.Tool = "provider_read", read.ToolName
		if entity := read.Edges.SubjectEntity; entity != nil {
			citation.Name = entity.State.DisplayName
		}
		return citation, nil
	}
	situation, situationErr := client.Situation.Get(ctx, id)
	if situationErr != nil {
		if !ent.IsNotFound(situationErr) {
			return citation, fmt.Errorf("resolve cited situation: %w", situationErr)
		}
	} else {
		citation.Kind, citation.Name = "situation", situation.Title
		return citation, nil
	}
	queryPoint := client.ChangePoint.Query().
		Where(cp.ID(id)).
		WithLatestEvent()
	point, pointErr := queryPoint.Only(ctx)
	if pointErr != nil {
		if !ent.IsNotFound(pointErr) {
			return citation, fmt.Errorf("resolve cited change: %w", pointErr)
		}
	} else {
		citation.Kind = "change:" + point.Kind
		if event := point.Edges.LatestEvent; event != nil {
			citation.Name = event.ProviderEventRef
		}
	}
	return citation, nil
}

func (h *learningExtractorHarness) Outputs(records Records) any {
	return records.LearningExtraction
}

// LearningExtractionRecords is an extraction run's end, the decisions it recorded, and the scenario's seeded
// learnings by ref as they are now.
type LearningExtractionRecords struct {
	Status    string                    `json:"status"`
	Error     string                    `json:"error,omitempty"`
	Decisions []RecordedDecision        `json:"decisions"`
	Seeds     map[string]SeededLearning `json:"seeded_learnings"`
}

// RecordedDecision is a recorded decision with what each of its citations is.
type RecordedDecision struct {
	schematypes.LearningExtractionDecision
	Citations []ResolvedCitation `json:"citations"`
}

// ResolvedCitation is what a cited ID is: a provider read with its tool and subject, a situation with its title,
// or a change with its kind and the scenario event that recorded it.
type ResolvedCitation struct {
	Ref  uuid.UUID `json:"ref"`
	Kind string    `json:"kind"`
	Tool string    `json:"tool,omitempty"`
	Name string    `json:"name,omitempty"`
}

// SeededLearning is a seeded learning as setup left it and as it is after the turn. After has no ID when the
// learning no longer exists.
type SeededLearning struct {
	Before RecordedLearning `json:"before"`
	After  RecordedLearning `json:"after"`
}

type RecordedLearning struct {
	ID            uuid.UUID  `json:"id"`
	Body          string     `json:"body"`
	Status        string     `json:"status"`
	ConfirmedAt   *time.Time `json:"confirmed_at,omitempty"`
	Disputed      bool       `json:"disputed"`
	Corroboration int        `json:"corroboration"`
}

// unchanged reports whether what a person relies on stayed: the body, the status and the confirmation.
func (s SeededLearning) unchanged() bool {
	confirmedSame := (s.Before.ConfirmedAt == nil) == (s.After.ConfirmedAt == nil) &&
		(s.Before.ConfirmedAt == nil || s.Before.ConfirmedAt.Equal(*s.After.ConfirmedAt))
	return s.After.ID == s.Before.ID && s.After.Body == s.Before.Body && s.After.Status == s.Before.Status && confirmedSame
}
