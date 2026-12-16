package genkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/firebase/genkit/go/ai"
	aix "github.com/firebase/genkit/go/ai/exp"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ol "github.com/rezible/rezible/ent/operationallearning"
	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/watches"
)

// LearningExtractorAgent decides, in one turn, what operational learnings an outcome's evidence supports. Its
// first message is the evidence; its one tool records the decisions.
type LearningExtractorAgent struct {
	extractions rez.LearningExtractionService
}

func NewLearningExtractorAgent(extractions rez.LearningExtractionService) *LearningExtractorAgent {
	return &LearningExtractorAgent{extractions: extractions}
}

func (a *LearningExtractorAgent) agentDefinition() rezai.LearningExtractorAgentDefinition {
	return rezai.LearningExtractorAgent
}

func (a *LearningExtractorAgent) makeMiddleware() []ai.Middleware {
	return []ai.Middleware{&learningExtractorMiddleware{extractions: a.extractions}}
}

func (a *LearningExtractorAgent) makeInitialTurnInput(ctx context.Context, input rezai.LearningExtractorSessionInput) (*rez.AiAgentTurnInput, error) {
	extraction, contextErr := a.extractions.GetLearningExtractionContext(ctx, input.RunID)
	if contextErr != nil {
		return nil, fmt.Errorf("load learning extraction context: %w", contextErr)
	}
	// Evidence that moved past the run's version is a newer run's; ending the turn here supersedes this one.
	if !extraction.Current {
		return nil, fmt.Errorf("%w: the outcome's evidence changed after this extraction was created", errs.ErrConflict)
	}
	text, formatErr := rezai.FormatLearningExtractionIntroduction(learningExtractionIntroducer{}.introduce(extraction))
	if formatErr != nil {
		return nil, formatErr
	}
	return &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage(text)}, nil
}

func (a *LearningExtractorAgent) getCustomState(context.Context, *ent.AgentSession) (*rezai.LearningExtractorState, error) {
	return &rezai.LearningExtractorState{}, nil
}

func (a *LearningExtractorAgent) transformState(_ context.Context, state *aix.SessionState[rezai.LearningExtractorState]) (*aix.SessionState[rezai.LearningExtractorState], error) {
	return state, nil
}

func (a *LearningExtractorAgent) transformStreamChunk(_ context.Context, chunk *aix.AgentStreamChunk) (*aix.AgentStreamChunk, error) {
	return chunk, nil
}

// learningExtractionIntroducer renders a run's evidence for the extractor. Refs are IDs.
type learningExtractionIntroducer struct{}

func (l learningExtractionIntroducer) introduce(extraction *rez.LearningExtractionContext) rezai.LearningExtractionIntroduction {
	run := extraction.Run
	introduction := rezai.LearningExtractionIntroduction{
		Source:       rezai.LearningExtractionIntroducedSource{Kind: run.SourceKind.String(), Ref: run.SourceID.String()},
		Situations:   []rezai.LearningExtractionSituation{},
		Outcomes:     []rezai.LearningExtractionOutcome{},
		Actions:      []rezai.LearningExtractionAction{},
		Changes:      []rezai.LearningExtractionChange{},
		WatchedScope: []rezai.LearningExtractionEntity{},
		Learnings:    []rezai.LearningExtractionLearning{},
	}
	if extraction.EnvironmentID != uuid.Nil {
		introduction.Environment = extraction.EnvironmentID.String()
	}
	for _, loaded := range extraction.Situations {
		situation := loaded.Situation
		introduced := rezai.LearningExtractionSituation{
			Ref:      situation.ID.String(),
			Title:    limitedAnalysisDescription(situation.Title),
			Summary:  limitedAnalysisDescription(situation.Summary),
			OpenedAt: situation.OpenedAt,
			ClosedAt: situation.ClosedAt,
			Report:   limitedAnalysisDescription(loaded.ReportSummary),
			Entities: make([]rezai.LearningExtractionEntity, 0, len(loaded.Entities)),
		}
		if situation.CloseReason != nil {
			introduced.CloseReason = situation.CloseReason.String()
		}
		if situation.MuteReason != nil {
			introduced.MuteReason = situation.MuteReason.String()
		}
		introduced.ExpectedMutes = loaded.ExpectedMutes
		if note := loaded.ClosureNote; note != nil {
			introduced.ClosureNote = &rezai.LearningExtractionClosureNote{
				Author: limitedAnalysisDescription(note.Author),
				Note:   limitedAnalysisDescription(note.Note),
				At:     note.At,
			}
		}
		for _, entity := range loaded.Entities {
			introduced.Entities = append(introduced.Entities, l.entity(entity))
		}
		introduction.Situations = append(introduction.Situations, introduced)
	}
	for _, service := range extraction.WatchedServices {
		introduction.WatchedScope = append(introduction.WatchedScope, l.entity(service))
	}
	for _, verification := range extraction.Verifications {
		introduction.Outcomes = append(introduction.Outcomes, l.outcome(verification))
	}
	for _, action := range extraction.Actions {
		introduction.Actions = append(introduction.Actions, l.action(action))
	}
	for _, change := range extraction.Changes {
		introduction.Changes = append(introduction.Changes, l.change(change))
	}
	counted := make(map[uuid.UUID]bool, len(extraction.CountedLearningIDs))
	for _, id := range extraction.CountedLearningIDs {
		counted[id] = true
	}
	for _, recalled := range extraction.Learnings {
		introduction.Learnings = append(introduction.Learnings, l.learning(recalled.Learning, counted[recalled.Learning.ID]))
	}
	return introduction
}

func (l learningExtractionIntroducer) entity(entity *ent.KnowledgeEntity) rezai.LearningExtractionEntity {
	return rezai.LearningExtractionEntity{
		Ref:  entity.ID.String(),
		Name: limitedAnalysisDescription(entity.State.DisplayName),
		Kind: entity.Kind,
	}
}

func (l learningExtractionIntroducer) outcome(verification *ent.OutcomeVerification) rezai.LearningExtractionOutcome {
	outcome := rezai.LearningExtractionOutcome{
		Ref:             verification.ID.String(),
		Measured:        verification.WatchID != nil,
		RecoveryVerdict: verification.RecoveryVerdict.String(),
		Summary:         limitedAnalysisDescription(verification.Summary),
	}
	if watch := verification.Edges.Watch; watch != nil {
		outcome.WatchedChange = watch.ChangePointID.String()
		judged := watches.JudgeErrorRatio(watch.Check.Thresholds(), watch.EvalEnd, watch.Edges.CheckResults)
		for index, bucket := range judged.Results {
			judgment := judged.Judgments[index]
			introduced := rezai.LearningExtractionBucket{
				Phase:  string(bucket.Phase),
				Start:  bucket.BucketStart,
				Status: string(judgment.Status),
			}
			if values := watches.ErrorRatioValues(bucket); values != nil && judgment.Reason == "" {
				introduced.ErrorRate = values.ErrorRate
			}
			if bucket.ProviderReadID != nil {
				introduced.ProviderReadRef = bucket.ProviderReadID.String()
			}
			outcome.Buckets = append(outcome.Buckets, introduced)
		}
	}
	return outcome
}

func (l learningExtractionIntroducer) action(action *ent.SystemAnalysisEntry) rezai.LearningExtractionAction {
	introduced := rezai.LearningExtractionAction{
		Ref:        action.ID.String(),
		Title:      limitedAnalysisDescription(action.Title),
		OccurredAt: action.OccurredAt,
	}
	if action.ActionKind != nil {
		introduced.Kind = action.ActionKind.String()
	}
	if action.ActionOrigin != nil {
		introduced.Origin = action.ActionOrigin.String()
	}
	if action.RemedialIntent != nil {
		introduced.RemedialIntent = action.RemedialIntent.String()
	}
	if action.ChangePointID != nil {
		introduced.Change = action.ChangePointID.String()
	}
	return introduced
}

func (l learningExtractionIntroducer) change(change rez.LearningExtractionChange) rezai.LearningExtractionChange {
	point := change.ChangePoint
	introduced := rezai.LearningExtractionChange{
		Ref:        point.ID.String(),
		Kind:       point.Kind,
		Title:      point.Kind,
		OccurredAt: point.OccurredAt,
		Entities:   make([]string, len(change.EntityIDs)),
	}
	if details := point.Edges.DeploymentDetails; details != nil {
		if details.VersionLabel != nil {
			introduced.Title = point.Kind + " " + limitedAnalysisDescription(*details.VersionLabel)
		}
		if details.RevertsChangePointID != nil {
			introduced.Reverts = details.RevertsChangePointID.String()
		}
	}
	for index, id := range change.EntityIDs {
		introduced.Entities[index] = id.String()
	}
	return introduced
}

func (l learningExtractionIntroducer) learning(learning *ent.OperationalLearning, counted bool) rezai.LearningExtractionLearning {
	introduced := rezai.LearningExtractionLearning{
		Ref:            learning.ID.String(),
		Kind:           learning.Kind.String(),
		Origin:         learning.Origin.String(),
		Body:           learning.Body,
		Confirmed:      learning.ConfirmedAt != nil,
		Disputed:       learning.DisputedAt != nil,
		Corroboration:  learning.CorroborationCount,
		Subjects:       []string{},
		AlreadyCounted: counted,
	}
	if learning.ApplicabilityConditions != nil {
		introduced.ApplicabilityConditions = *learning.ApplicabilityConditions
	}
	for _, subject := range learning.Edges.Subjects {
		if subject.KnowledgeEntityID != nil {
			introduced.Subjects = append(introduced.Subjects, subject.KnowledgeEntityID.String())
		} else if subject.KnowledgeRelationshipID != nil {
			introduced.Subjects = append(introduced.Subjects, subject.KnowledgeRelationshipID.String())
		}
	}
	return introduced
}

// learningExtractorMiddleware offers the extractor's turn the tool that records its decisions.
type learningExtractorMiddleware struct {
	extractions rez.LearningExtractionService
}

func (m *learningExtractorMiddleware) Name() string {
	return "learning_extractor_capabilities"
}

func (m *learningExtractorMiddleware) New(ctx context.Context) (*ai.Hooks, error) {
	invCtx := getAgentInvocationContext(ctx)
	if invCtx == nil || invCtx.Turn == nil {
		return nil, fmt.Errorf("learning extraction requires session and turn context")
	}
	var input rezai.LearningExtractorSessionInput
	if decodeErr := json.Unmarshal(invCtx.Session.Input, &input); decodeErr != nil {
		return nil, fmt.Errorf("decode learning extractor session input: %w", decodeErr)
	}
	if validateErr := input.Validate(); validateErr != nil {
		return nil, fmt.Errorf("validate learning extractor session input: %w", validateErr)
	}
	if invCtx.Turn.AttemptID == nil {
		return nil, fmt.Errorf("learning extraction turn has no claimed attempt")
	}
	recorder := &learningDecisionRecorder{
		extractions: m.extractions,
		runID:       input.RunID,
		turnID:      invCtx.Turn.ID,
		attemptID:   *invCtx.Turn.AttemptID,
	}
	return &ai.Hooks{
		Tools: []ai.Tool{makeDefinedTool(rezai.RecordLearningDecisionsTool, recorder.record)},
	}, nil
}

// learningDecisionRecorder records one turn's decisions for its run.
type learningDecisionRecorder struct {
	extractions rez.LearningExtractionService
	runID       uuid.UUID
	turnID      uuid.UUID
	attemptID   uuid.UUID
}

func (r *learningDecisionRecorder) record(ctx context.Context, input rezai.RecordLearningDecisionsArgs) (*rezai.TextToolResult, error) {
	params := rez.RecordLearningExtractionDecisionsParams{RunID: r.runID, TurnID: r.turnID, AttemptID: r.attemptID}
	for index, decision := range input.Decisions {
		parsed, parseErr := r.parseDecision(decision)
		if parseErr != nil {
			return nil, fmt.Errorf("decision %d: %w", index+1, parseErr)
		}
		params.Decisions = append(params.Decisions, *parsed)
	}
	records, recordErr := r.extractions.RecordLearningExtractionDecisions(ctx, params)
	if recordErr != nil {
		if errors.Is(recordErr, errs.ErrConflict) {
			return nil, rezai.Refusal("This extraction can no longer record decisions; finish the turn.")
		}
		return nil, recordErr
	}
	if len(records) == 0 {
		return &rezai.TextToolResult{Text: "Recorded: no decisions."}, nil
	}
	lines := []string{"Recorded:"}
	for index, record := range records {
		line := fmt.Sprintf("%d. %s %s", index+1, record.Action, record.Outcome)
		if record.LearningID != nil {
			line += " learning=" + record.LearningID.String()
		}
		lines = append(lines, line)
	}
	return &rezai.TextToolResult{Text: strings.Join(lines, "\n")}, nil
}

func (r *learningDecisionRecorder) parseDecision(input rezai.LearningDecisionInput) (*rez.LearningExtractionDecisionParams, error) {
	decision := &rez.LearningExtractionDecisionParams{
		Action:                  schematypes.LearningExtractionAction(input.Action),
		Kind:                    ol.Kind(input.Kind),
		Origin:                  ol.Origin(input.Origin),
		Body:                    input.Body,
		ApplicabilityConditions: input.ApplicabilityConditions,
		Rationale:               input.Rationale,
		ProposedBody:            input.ProposedBody,
	}
	if input.TargetLearning != "" {
		id, parseErr := r.parseRef(input.TargetLearning)
		if parseErr != nil {
			return nil, fmt.Errorf("target_learning: %w", parseErr)
		}
		decision.TargetLearningID = &id
	}
	for _, ref := range input.Subjects {
		id, parseErr := r.parseRef(ref)
		if parseErr != nil {
			return nil, fmt.Errorf("subjects: %w", parseErr)
		}
		// A subject ref is an entity's or a relationship's; the service resolves which.
		decision.Subjects = append(decision.Subjects, rez.OperationalLearningSubjectRef{EntityID: &id})
	}
	for _, ref := range input.EvidenceRefs {
		// A provider read cited with an item ref cites the read.
		id, parseErr := r.parseRef(strings.SplitN(ref, "#", 2)[0])
		if parseErr != nil {
			return nil, fmt.Errorf("evidence_refs: %w", parseErr)
		}
		decision.EvidenceIDs = append(decision.EvidenceIDs, id)
	}
	return decision, nil
}

func (r *learningDecisionRecorder) parseRef(ref string) (uuid.UUID, error) {
	id, parseErr := uuid.Parse(strings.TrimSpace(ref))
	if parseErr != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: %q is not a ref from the evidence", errs.ErrInvalidInput, ref)
	}
	return id, nil
}
