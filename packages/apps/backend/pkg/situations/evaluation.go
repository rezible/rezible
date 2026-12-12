package situations

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	sitjudg "github.com/rezible/rezible/ent/situationjudgment"
)

// EvaluationInput is an unclosed situation's state as evaluation reads it, at one processing time.
type EvaluationInput struct {
	Now       time.Time
	OpenedAt  time.Time
	CreatedAt time.Time
	Raised    bool
	Muted     bool
	HoldUntil *time.Time
	Members   []Member
	Incidents []LinkedIncident
	// PriorOutcomes are by observation source; only judgment reads them.
	PriorOutcomes map[uuid.UUID]schematypes.SituationPriorOutcomeFacts
	// Latest is an unmuted candidate's latest judgment, if any.
	Latest *LatestJudgment
	// Context is set only when the model judge is about to be called.
	Context *JudgeContext
}

// LatestJudgment is what deciding again depends on from a situation's latest judgment.
type LatestJudgment struct {
	JudgedAt    time.Time
	Judge       string
	Fingerprint string
}

// JudgeContext is what only the model judge reads: the situation's entities, each observation's entities,
// and the relationships among them.
type JudgeContext struct {
	Entities []schematypes.SituationEntityFacts
	// ObservationEntityIDs are each observation's runtime entities.
	ObservationEntityIDs map[rez.SituationObservationRef][]uuid.UUID
	Relationships        []schematypes.SituationRelationshipFacts
}

// Member is one of the situation's observations with its attachment time.
type Member struct {
	Observation rez.SituationObservation
	AttachedAt  time.Time
}

// LinkedIncident is an incident linked to the situation. It is resolved once it has a resolution time.
type LinkedIncident struct {
	ID         uuid.UUID
	Title      string
	ResolvedAt *time.Time
}

// CloseableAt is the earliest time the situation may close given its data, even if already past. It is nil
// while something without a deadline keeps it open: an unresolved incident, unfinished evidence in a raised
// situation, or a person's report, which finishes only when its situation closes. A candidate's age counts from
// when watching began, not from an old provider start.
func (in *EvaluationInput) CloseableAt() *time.Time {
	var latest time.Time
	for _, incident := range in.Incidents {
		if incident.ResolvedAt == nil {
			return nil
		}
		latest = later(latest, *incident.ResolvedAt)
	}
	var closeableAt time.Time
	if in.finished() {
		for _, member := range in.Members {
			latest = later(later(latest, *member.Observation.FinishedAt), member.AttachedAt)
		}
		closeableAt = latest.Add(SituationQuietPeriod)
	} else if in.Raised || in.reported() {
		return nil
	} else {
		closeableAt = in.CreatedAt.Add(CandidateMaxAge)
	}
	if in.HoldUntil != nil {
		closeableAt = later(closeableAt, *in.HoldUntil)
	}
	return &closeableAt
}

// reported reports whether a person's report is one of its observations. A merge can move a report into a
// candidate.
func (in *EvaluationInput) reported() bool {
	return slices.ContainsFunc(in.Members, func(member Member) bool {
		return member.Observation.Ref.Kind() == schematypes.SituationObservationKindHumanReport
	})
}

func (in *EvaluationInput) finished() bool {
	return !slices.ContainsFunc(in.Members, func(member Member) bool {
		return member.Observation.FinishedAt == nil
	})
}

// CloseReason is why the situation closes automatically. A muted situation is dismissed, even a candidate
// reaching its maximum age. A raised situation stabilized, unless its observations finished only by a watch
// reaching its recovery cap unrecovered: it expired, since nothing was seen to recover.
func (in *EvaluationInput) CloseReason() sit.CloseReason {
	switch {
	case in.Muted:
		return sit.CloseReasonDismissed
	case !in.Raised, in.recoveryUnverified():
		return sit.CloseReasonExpired
	default:
		return sit.CloseReasonStabilized
	}
}

// recoveryUnverified reports whether every observation is a watch finding, none recovered, and one went
// unverified.
func (in *EvaluationInput) recoveryUnverified() bool {
	unverified := false
	for _, member := range in.Members {
		watch := member.Observation.WatchFinding
		if watch == nil || watch.Status == schematypes.WatchStatusRecovered {
			return false
		}
		unverified = unverified || watch.Status == schematypes.WatchStatusRecoveryUnverified
	}
	return unverified
}

// JudgmentStands reports whether the latest judgment decides facts with this fingerprint: it judged the same
// facts, and is not an unavailable or limited judgment due to be retried.
func (in *EvaluationInput) JudgmentStands(fingerprint string) bool {
	if in.Latest == nil || in.Latest.Fingerprint != fingerprint {
		return false
	}
	retryAt := in.retryJudgeAt()
	return retryAt == nil || in.Now.Before(*retryAt)
}

// Record updates the input with a judgment of facts with this fingerprint, recorded at Now.
func (in *EvaluationInput) Record(judgment Judgment, fingerprint string) {
	in.Raised = in.Raised || judgment.Decision == sitjudg.DecisionRaise
	in.Latest = &LatestJudgment{JudgedAt: in.Now, Judge: judgment.Judge, Fingerprint: fingerprint}
}

// retryJudgeAt is when an unavailable or limited latest judgment is due to be retried, or nil.
func (in *EvaluationInput) retryJudgeAt() *time.Time {
	if in.Latest == nil || (in.Latest.Judge != JudgeUnavailable && in.Latest.Judge != JudgeLimited) {
		return nil
	}
	return new(in.Latest.JudgedAt.Add(JudgeRetryAfter))
}

// Collecting reports whether the candidate is within its collection window, when only a hard reason raises.
func (in *EvaluationInput) Collecting() bool {
	return in.Now.Before(in.CreatedAt.Add(CollectionWindow))
}

// StartsEarly reports whether an unmuted candidate past its collection window is investigated before it is
// raised: one of its seeding alerts is critical, has default attention and is still active.
func (in *EvaluationInput) StartsEarly() bool {
	if in.Raised || in.Muted || in.Collecting() {
		return false
	}
	return slices.ContainsFunc(in.Members, func(member Member) bool {
		observation := member.Observation
		return Seeds(observation) &&
			observation.Alert != nil &&
			observation.Severity == schematypes.SignalSeverityCritical &&
			observation.Attention == obsrc.AttentionLevelDefault &&
			observation.Active
	})
}

// NextDeadline is the earliest future time at which the evaluation could change on its own: closure, the end
// of a raised situation's hold, which its notices show, the end of collection, an unmuted candidate's alert
// crossing its persistence or novelty active time, or the retry of its unavailable or limited judge. Nil when there is none.
func (in *EvaluationInput) NextDeadline() *time.Time {
	var deadlines []time.Time
	if closeableAt := in.CloseableAt(); closeableAt != nil {
		deadlines = append(deadlines, *closeableAt)
	}
	if in.Raised && in.HoldUntil != nil {
		deadlines = append(deadlines, *in.HoldUntil)
	}
	if !in.Raised {
		deadlines = append(deadlines, in.CreatedAt.Add(CollectionWindow))
	}
	if !in.Raised && !in.Muted {
		if retryAt := in.retryJudgeAt(); retryAt != nil {
			deadlines = append(deadlines, *retryAt)
		}
		for _, member := range in.Members {
			observation := member.Observation
			alert := observation.Alert
			if !Seeds(observation) || observation.Attention != obsrc.AttentionLevelDefault || alert == nil || !alert.Active {
				continue
			}
			active := time.Duration(alert.ActiveSeconds) * time.Second
			for _, threshold := range []time.Duration{persistenceThreshold(alert), NoveltyMinActive} {
				// Active seconds are whole seconds; rounding up keeps repeated evaluations on one deadline.
				crossing := in.Now.Add(threshold - active)
				if rounded := crossing.Truncate(time.Second); !rounded.Equal(crossing) {
					crossing = rounded.Add(time.Second)
				}
				deadlines = append(deadlines, crossing)
			}
		}
	}
	var next *time.Time
	for _, deadline := range deadlines {
		if deadline.After(in.Now) && (next == nil || deadline.Before(*next)) {
			next = &deadline
		}
	}
	return next
}

// priorOutcomes are the prior outcomes of the observation's source; nil without a source or outcomes.
func (in *EvaluationInput) priorOutcomes(observation rez.SituationObservation) *schematypes.SituationPriorOutcomeFacts {
	sourceID := ObservationSourceID(observation.SituationObservationEnvelope)
	if sourceID == nil {
		return nil
	}
	outcomes, found := in.PriorOutcomes[*sourceID]
	if !found {
		return nil
	}
	return &outcomes
}

// Facts describe the situation as of Now: its observations ordered by attachment then reference, and its
// linked incidents by ID. With a judge context, they also hold its entities, matching first then by ID, each
// observation's entities and the relationships among them.
func (in *EvaluationInput) Facts() schematypes.SituationFacts {
	members := slices.Clone(in.Members)
	slices.SortFunc(members, func(a, b Member) int {
		return cmp.Or(a.AttachedAt.Compare(b.AttachedAt), cmp.Compare(a.Observation.Ref.String(), b.Observation.Ref.String()))
	})
	facts := schematypes.SituationFacts{
		AsOf:            in.Now,
		OpenedAt:        in.OpenedAt,
		Observations:    make([]schematypes.SituationObservationFacts, 0, len(members)),
		LinkedIncidents: make([]schematypes.SituationIncidentFacts, 0, len(in.Incidents)),
	}
	for i, member := range members {
		observation := member.Observation
		kind := observation.Ref.Kind()
		observationFacts := schematypes.SituationObservationFacts{
			Ref:                     fmt.Sprintf("o%d", i+1),
			SituationObservationRef: observation.Ref,
			Kind:                    kind,
			Title:                   observation.Title,
			SourceID:                ObservationSourceID(observation.SituationObservationEnvelope),
			Seeding:                 Seeds(observation),
			Attention:               string(observation.Attention),
			AttentionSetAt:          observation.AttentionSetAt,
			StartedAt:               observation.StartedAt,
			FinishedAt:              observation.FinishedAt,
			PriorOutcomes:           in.priorOutcomes(observation),
			Alert:                   observation.Alert,
			WatchFinding:            observation.WatchFinding,
		}
		if in.Context != nil {
			observationFacts.EntityIDs = slices.SortedFunc(slices.Values(in.Context.ObservationEntityIDs[observation.Ref]), compareIDs)
		}
		facts.Observations = append(facts.Observations, observationFacts)
	}
	for _, incident := range in.Incidents {
		incidentFacts := schematypes.SituationIncidentFacts{
			ID:         incident.ID,
			Title:      incident.Title,
			ResolvedAt: incident.ResolvedAt,
		}
		facts.LinkedIncidents = append(facts.LinkedIncidents, incidentFacts)
	}
	slices.SortFunc(facts.LinkedIncidents, func(a, b schematypes.SituationIncidentFacts) int {
		return compareIDs(a.ID, b.ID)
	})
	if in.Context != nil {
		in.Context.addTo(&facts)
	}
	return facts
}

// addTo adds the context to the facts in a stable order, without duplicate relationships.
func (c JudgeContext) addTo(facts *schematypes.SituationFacts) {
	facts.Entities = slices.SortedFunc(slices.Values(c.Entities), func(a, b schematypes.SituationEntityFacts) int {
		if a.Matching != b.Matching {
			if a.Matching {
				return -1
			}
			return 1
		}
		return compareIDs(a.ID, b.ID)
	})
	facts.Relationships = slices.Compact(slices.SortedFunc(slices.Values(c.Relationships), func(a, b schematypes.SituationRelationshipFacts) int {
		return cmp.Or(compareIDs(a.SourceID, b.SourceID), cmp.Compare(a.Predicate, b.Predicate), compareIDs(a.TargetID, b.TargetID))
	}))
}

func compareIDs(a, b uuid.UUID) int {
	return bytes.Compare(a[:], b[:])
}

// persistenceThreshold is the active time at which a seeding alert persists: a multiple of its definition's
// median firing duration with a baseline, a shorter fixed time for critical alerts before the organization
// has sufficient history, otherwise a fixed time.
func persistenceThreshold(alert *schematypes.SituationAlertFacts) time.Duration {
	if !alert.Baseline.HasSufficientHistory && alert.Severity == schematypes.SignalSeverityCritical {
		return PersistenceNoBaselineCritical
	}
	median := alert.Baseline.MedianDurationSeconds
	if !alert.Baseline.HasSufficientHistory || median == nil {
		return PersistenceNoBaseline
	}
	return max(PersistenceFactor*time.Duration(*median)*time.Second, PersistenceMin)
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
