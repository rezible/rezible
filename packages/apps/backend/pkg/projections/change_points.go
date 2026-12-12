package projections

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent"
)

// The assertions of the evidence tying a change point's or proposal's event to an entity it involves.
const (
	AssertionDeploymentService    = "deployment_service"
	AssertionDeploymentRepository = "deployment_repository"
	AssertionChangeRepository     = "change_repository"
	AssertionChangeImpacted       = "change_impacted"
)

// RoleChangedSubject is the involvement role of an entity a change point directly changed, such as a
// deployment's service.
const RoleChangedSubject = "changed_subject"

// InvolvementRoles returns the involvement roles of an event kind's change points, the role that wins when an
// entity fills two first. A kind that records no change point has none.
func InvolvementRoles(kind string) []string {
	switch kind {
	case KindDeployment:
		return []string{RoleChangedSubject}
	default:
		return nil
	}
}

// InvolvementAssertions returns the assertions of the evidence a change point of the kind copies as
// involvement, in the order of InvolvementRoles.
func InvolvementAssertions(kind string) []string {
	switch kind {
	case KindDeployment:
		return []string{AssertionDeploymentService}
	default:
		return InvolvementRoles(kind)
	}
}

// ChangePointEventAfter reports whether the incoming event sorts after the current event of the same change
// point, each at its change point time: for deployments a terminal status over started first, then by later
// time, then by greater event ID. Event IDs are UUIDv7, so a greater ID was recorded later. An event never sorts
// after itself.
func ChangePointEventAfter(incoming *ent.NormalizedEvent, incomingAt time.Time, current *ent.NormalizedEvent, currentAt time.Time) bool {
	if incoming.Kind == KindDeployment {
		incomingFinished, currentFinished := deploymentEventFinished(incoming), deploymentEventFinished(current)
		if incomingFinished != currentFinished {
			return incomingFinished
		}
	}
	if !incomingAt.Equal(currentAt) {
		return incomingAt.After(currentAt)
	}
	return bytes.Compare(incoming.ID[:], current.ID[:]) > 0
}

// DeploymentPhaseEvents decodes a rollout's events into its phases, in order. An invalid event is reported by
// its own projection, and one that resolved to no environment records nothing, so neither is a phase.
func DeploymentPhaseEvents(events []*ent.NormalizedEvent) []*DeploymentEvent {
	phases := make([]*DeploymentEvent, 0, len(events))
	for _, event := range events {
		phase, decodeErr := DecodeDeploymentEvent(event)
		if decodeErr != nil || phase.Attributes.EnvironmentScope.Resolved == nil {
			continue
		}
		phases = append(phases, phase)
	}
	return phases
}

// DeploymentPhase is one recorded phase of a rollout, with what its evidence resolved to.
type DeploymentPhase struct {
	Event *DeploymentEvent
	// HasSubject is whether the phase has direct evidence of the deployed service.
	HasSubject bool
	// RepositoryEntityID is the repository the phase names, resolved in the knowledge graph.
	RepositoryEntityID *uuid.UUID
}

// rankedAfter reports whether the phase ranks above other (ChangePointEventAfter).
func (p DeploymentPhase) rankedAfter(other DeploymentPhase) bool {
	return ChangePointEventAfter(p.Event.Event, p.Event.Event.OccurredAt, other.Event.Event, other.Event.Event.OccurredAt)
}

// reportedStart is the start the phase reported, and its receipt-time stand-in when it is a start report that
// reported none.
func (p DeploymentPhase) reportedStart() (reported *time.Time, received *time.Time) {
	if p.Event.Attributes.StartedAt != nil {
		return p.Event.Attributes.StartedAt, nil
	}
	if p.Event.Attributes.Status == DeploymentStatusStarted {
		return nil, &p.Event.Event.ReceivedAt
	}
	return nil, nil
}

// DeploymentRollout is a deployment's rollout computed from all its recorded phases, so it is the same in any
// projection order. Empty strings and nil values are unknown.
type DeploymentRollout struct {
	// LatestEventID is the highest ranked phase's event, at OccurredAt.
	LatestEventID uuid.UUID
	OccurredAt    time.Time
	// FirstObservedAt is when the earliest phase was received.
	FirstObservedAt time.Time
	// SubjectEventID is the highest ranked phase with direct evidence of the deployed service; nil when none has
	// any.
	SubjectEventID *uuid.UUID
	// Status and FinishedAt are the highest ranked phase's.
	Status     string
	FinishedAt *time.Time
	// StartedAt is the earliest reported start, unless that is after the recorded finish. Without one, it is
	// when the earliest start report stating no time was received, StartedAtFromReceipt, unless that is not
	// before the recorded finish.
	StartedAt            *time.Time
	StartedAtFromReceipt bool
	// RevisionSha, VersionLabel, URL and RepositoryEntityID are each the highest ranked phase's that states it.
	RevisionSha        string
	VersionLabel       string
	URL                string
	RepositoryEntityID *uuid.UUID
	// A succeeded rollout whose reported start equals its finish took effect exactly then. Any other rollout
	// records no effective time.
	EffectiveAt *time.Time
}

// NewDeploymentRollout computes a rollout from its phases, of which there is at least one.
func NewDeploymentRollout(phases []DeploymentPhase) DeploymentRollout {
	ranked := slices.Clone(phases)
	slices.SortFunc(ranked, func(a, b DeploymentPhase) int {
		if a.rankedAfter(b) {
			return -1
		}
		if b.rankedAfter(a) {
			return 1
		}
		return 0
	})
	latest := ranked[0]
	rollout := DeploymentRollout{
		LatestEventID:   latest.Event.Event.ID,
		OccurredAt:      latest.Event.Event.OccurredAt,
		FirstObservedAt: latest.Event.Event.ReceivedAt,
		Status:          latest.Event.Attributes.Status,
	}
	if latest.Event.Attributes.Finished() {
		finishedAt := latest.Event.Event.OccurredAt
		if latest.Event.Attributes.FinishedAt != nil {
			finishedAt = *latest.Event.Attributes.FinishedAt
		}
		rollout.FinishedAt = &finishedAt
	}

	var receivedStart *time.Time
	for _, phase := range ranked {
		attributes := phase.Event.Attributes
		if phase.Event.Event.ReceivedAt.Before(rollout.FirstObservedAt) {
			rollout.FirstObservedAt = phase.Event.Event.ReceivedAt
		}
		if phase.HasSubject && rollout.SubjectEventID == nil {
			rollout.SubjectEventID = &phase.Event.Event.ID
		}
		if rollout.RevisionSha == "" {
			rollout.RevisionSha = attributes.Sha
		}
		if rollout.VersionLabel == "" {
			rollout.VersionLabel = attributes.Version
		}
		if rollout.URL == "" {
			rollout.URL = attributes.URL
		}
		if rollout.RepositoryEntityID == nil {
			rollout.RepositoryEntityID = phase.RepositoryEntityID
		}
		reported, received := phase.reportedStart()
		if reported != nil && (rollout.StartedAt == nil || reported.Before(*rollout.StartedAt)) {
			rollout.StartedAt = reported
		}
		if received != nil && (receivedStart == nil || received.Before(*receivedStart)) {
			receivedStart = received
		}
	}
	// Each report is valid alone, but a start after the finish is not one the rollout had: it stays on its event
	// and the rollout records none until a phase reports an earlier one. A start report received after the
	// finish says nothing of when the rollout started either.
	if rollout.StartedAt != nil && rollout.FinishedAt != nil && rollout.StartedAt.After(*rollout.FinishedAt) {
		rollout.StartedAt = nil
	}
	if rollout.StartedAt == nil && receivedStart != nil && (rollout.FinishedAt == nil || receivedStart.Before(*rollout.FinishedAt)) {
		rollout.StartedAt, rollout.StartedAtFromReceipt = receivedStart, true
	}

	if rollout.Status == DeploymentStatusSucceeded && rollout.StartedAt != nil && !rollout.StartedAtFromReceipt &&
		rollout.StartedAt.Equal(*rollout.FinishedAt) {
		rollout.EffectiveAt = rollout.FinishedAt
	}
	return rollout
}

// deploymentEventFinished reports whether a deployment event's status is terminal. Stored events were
// validated when normalized, so an undecodable one counts as not finished.
func deploymentEventFinished(event *ent.NormalizedEvent) bool {
	var attributes DeploymentEventAttributes
	if json.Unmarshal(event.Attributes, &attributes) != nil {
		return false
	}
	return attributes.Finished()
}
