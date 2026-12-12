package schematypes

import "github.com/google/uuid"

// LearningExtractionAction is what an extraction decision does with a candidate takeaway.
type LearningExtractionAction string

const (
	LearningExtractionActionNew        LearningExtractionAction = "new"
	LearningExtractionActionReinforce  LearningExtractionAction = "reinforce"
	LearningExtractionActionContradict LearningExtractionAction = "contradict"
)

// LearningExtractionOutcome is what recording an extraction decision changed.
type LearningExtractionOutcome string

const (
	// LearningExtractionCreated created a learning.
	LearningExtractionCreated LearningExtractionOutcome = "created"
	// LearningExtractionReinforced added the observation to a learning's evidence.
	LearningExtractionReinforced LearningExtractionOutcome = "reinforced"
	// LearningExtractionContradicted recorded a contradiction of a learning.
	LearningExtractionContradicted LearningExtractionOutcome = "contradicted"
	// LearningExtractionAlreadyRecorded changed nothing: the observation already supports, created or
	// contradicts the learning.
	LearningExtractionAlreadyRecorded LearningExtractionOutcome = "already_recorded"
)

// LearningExtractionDecision is one decision an extraction run recorded, as validated, with what it changed.
type LearningExtractionDecision struct {
	Action LearningExtractionAction `json:"action"`
	// TargetLearningID is the learning a reinforce or contradict decision is about.
	TargetLearningID *uuid.UUID `json:"target_learning_id,omitempty"`
	// LearningID is the learning a new decision created, or that already held its observation.
	LearningID *uuid.UUID `json:"learning_id,omitempty"`
	Kind       string     `json:"kind,omitempty"`
	Origin     string     `json:"origin,omitempty"`
	Body       string     `json:"body,omitempty"`
	// Rationale is why a contradict decision disputes its learning; ProposedBody its proposed replacement.
	Rationale    string      `json:"rationale,omitempty"`
	ProposedBody string      `json:"proposed_body,omitempty"`
	EvidenceRefs []uuid.UUID `json:"evidence_refs"`
	// Subjects are the entity and relationship IDs a new learning is about.
	Subjects []uuid.UUID               `json:"subjects,omitempty"`
	Outcome  LearningExtractionOutcome `json:"outcome"`
}
