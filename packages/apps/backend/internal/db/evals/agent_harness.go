package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	at "github.com/rezible/rezible/ent/agentturn"
	"github.com/rezible/rezible/ent/predicate"
	rezai "github.com/rezible/rezible/pkg/ai"
)

const (
	// readyBound is how long a wait for the agent lasts.
	readyBound    = 10 * time.Minute
	readyInterval = time.Second
)

// AgentHarness is what one agent adds to the base agent harness: how its session starts, how it is asked a
// question, and what its checks read. A specific harness embeds agentHarnessBase for what every agent's
// session shares.
type AgentHarness interface {
	// CheckKinds are the agent's own check kinds, beside the generic ones.
	CheckKinds() []string
	// ValidateSetup checks the scenario's setup without running anything. setupEventRefs are the refs of the
	// events ingested before it.
	ValidateSetup(setup json.RawMessage, setupEventRefs mapset.Set[string]) error
	// Setup prepares the agent's environment and starts its session. observations holds the observations each
	// setup event produced, by the event's ref.
	Setup(ctx context.Context, setup json.RawMessage, observations map[string][]rez.SituationObservationRef) (uuid.UUID, error)
	// Ask puts a person's question to the session. key is unique within the session.
	Ask(ctx context.Context, sessionID uuid.UUID, text, key string) error
	// Raise raises what the session works on, as a person does.
	Raise(ctx context.Context, sessionID uuid.UUID) error
	// WaitForReady blocks until the session has a turn after the given sequence and none queued or running.
	WaitForReady(ctx context.Context, sessionID uuid.UUID, after int) error
	// WaitForEvidence blocks until the session's agent can read the events, without a turn.
	WaitForEvidence(ctx context.Context, sessionID uuid.UUID, eventIDs []uuid.UUID) error
	// Records loads what the agent's checks read.
	Records(ctx context.Context, sessionID uuid.UUID) (Records, error)
	// Outputs is what the agent produced, for people to read in a result.
	Outputs(records Records) any
}

type agentHarnessDeps struct {
	db             rez.Database
	observations   rez.SituationObservationService
	situations     rez.SituationService
	investigations rez.InvestigationService
	learnings      rez.OperationalLearningService
	extractions    rez.LearningExtractionService
	clock          rez.Clock
}

// newAgentHarnesses returns the harness of each agent scenarios can evaluate, by agent name. Validating a
// scenario needs no dependencies.
func newAgentHarnesses(deps *agentHarnessDeps) map[string]AgentHarness {
	return map[string]AgentHarness{
		rezai.InvestigationAgent.Name:     newInvestigationHarness(deps),
		rezai.LearningExtractorAgent.Name: newLearningExtractorHarness(deps),
	}
}

// agentHarnessBase is what every agent's session has: turns and provider reads.
type agentHarnessBase struct {
	db rez.Database
}

func (b agentHarnessBase) WaitForReady(ctx context.Context, sessionID uuid.UUID, after int) error {
	return waitUntil(ctx, func() (string, error) {
		return b.waitingFor(ctx, sessionID, after)
	})
}

// waitUntil polls waitingFor, which says what is still awaited, until it says nothing or readyBound passes.
func waitUntil(ctx context.Context, waitingFor func() (string, error)) error {
	deadline := time.Now().Add(readyBound)
	for {
		waiting, checkErr := waitingFor()
		if checkErr != nil {
			return checkErr
		}
		if waiting == "" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not ready after %s: %s", readyBound, waiting)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(readyInterval):
		}
	}
}

// waitingFor says what the session is still waiting for, or nothing when it is ready.
func (b agentHarnessBase) waitingFor(ctx context.Context, sessionID uuid.UUID, after int) (string, error) {
	queryTurns := b.db.Client(ctx).AgentTurn.Query().
		Where(at.AgentSessionID(sessionID), at.SequenceGT(after)).
		Order(ent.Asc(at.FieldSequence))
	turns, queryErr := queryTurns.All(ctx)
	if queryErr != nil {
		return "", fmt.Errorf("query turns: %w", queryErr)
	}
	if len(turns) == 0 {
		return fmt.Sprintf("a turn after turn %d", after), nil
	}
	for _, turn := range turns {
		if turn.Status == at.StatusQueued || turn.Status == at.StatusRunning {
			return fmt.Sprintf("turn %d, %s", turn.Sequence, turn.Status), nil
		}
	}
	return "", nil
}

// countTurns counts the session's turns, and sums their input and output tokens.
func (b agentHarnessBase) countTurns(ctx context.Context, sessionID uuid.UUID) (int, int, error) {
	turns, queryErr := b.db.Client(ctx).AgentTurn.Query().
		Where(at.AgentSessionID(sessionID)).
		All(ctx)
	if queryErr != nil {
		return 0, 0, fmt.Errorf("query turns: %w", queryErr)
	}
	tokens := 0
	for _, turn := range turns {
		tokens += turn.InputTokens + turn.OutputTokens
	}
	return len(turns), tokens, nil
}

// loadReads reads the provider reads that match, by ID, with the read subject's name and the read's record.
func (b agentHarnessBase) loadReads(ctx context.Context, pred predicate.ProviderRead) (map[uuid.UUID]RecordedRead, error) {
	queryReads := b.db.Client(ctx).ProviderRead.Query().
		Where(pred).
		WithSubjectEntity()
	reads, readsErr := queryReads.All(ctx)
	if readsErr != nil {
		return nil, fmt.Errorf("query provider reads: %w", readsErr)
	}
	recorded := make(map[uuid.UUID]RecordedRead, len(reads))
	for _, read := range reads {
		subject := ""
		if entity := read.Edges.SubjectEntity; entity != nil {
			subject = entity.State.DisplayName
		}
		recordedRead := RecordedRead{Ref: read.ID.String(), Tool: read.ToolName, Subject: subject, Outcome: read.Status.String(), Read: read.Read}
		if len(read.Read) > 0 {
			if decodeErr := json.Unmarshal(read.Read, &recordedRead.Record); decodeErr != nil {
				return nil, fmt.Errorf("decode provider read %s: %w", read.ID, decodeErr)
			}
		}
		recorded[read.ID] = recordedRead
	}
	return recorded, nil
}
