// Package learnings holds the pure rules of operational learnings: their limits, how recalled learnings rank, how
// disputes between learnings resolve, and the identity of the observations a learning is extracted from.
package learnings

import (
	"cmp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent"
)

const (
	// MaxBodyLength is the most characters a learning's body may have.
	MaxBodyLength = 2000
	// MaxSubjects is the most subjects one learning may have.
	MaxSubjects = 10
	// DefaultRecallLimit is how many learnings a recall returns by default, and MaxRecallLimit the most it may.
	DefaultRecallLimit = 10
	MaxRecallLimit     = 50
)

// Specificity is how closely a learning's scope matched a recall's: lower is closer.
type Specificity int

const (
	// SpecificityDirect is a match on a named entity or relationship.
	SpecificityDirect Specificity = iota
	// SpecificityDependency is a match only through an entity a named entity depends on.
	SpecificityDependency
	// SpecificityText is a match only on the query text.
	SpecificityText
)

// Rank is what orders recalled learnings.
type Rank struct {
	Specificity Specificity
	// EnvironmentExact is set when the recall named an environment and the learning is scoped to it, rather than
	// to every environment.
	EnvironmentExact bool
	Confirmed        bool
	// Clean is set when the learning is not disputed.
	Clean              bool
	LastVerifiedAt     time.Time
	CorroborationCount int
	ID                 uuid.UUID
}

// Compare orders r before other when it ranks higher: closer scope, then the exact environment, confirmed, clean,
// more recently verified and more corroborated, then by ID for a stable order.
func (r Rank) Compare(other Rank) int {
	return cmp.Or(
		cmp.Compare(r.Specificity, other.Specificity),
		compareTrueFirst(r.EnvironmentExact, other.EnvironmentExact),
		compareTrueFirst(r.Confirmed, other.Confirmed),
		compareTrueFirst(r.Clean, other.Clean),
		other.LastVerifiedAt.Compare(r.LastVerifiedAt),
		cmp.Compare(other.CorroborationCount, r.CorroborationCount),
		strings.Compare(r.ID.String(), other.ID.String()),
	)
}

func compareTrueFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}

// ContradictionOpen reports whether a contradiction recorded at createdAt is open on a learning disputed since
// disputedAt: one recorded at or after the current dispute began. A learning not disputed has none open.
func ContradictionOpen(disputedAt *time.Time, createdAt time.Time) bool {
	return disputedAt != nil && !createdAt.Before(*disputedAt)
}

// ContradictionProposal is when a contradiction was recorded and the text it proposed instead, if any.
type ContradictionProposal struct {
	CreatedAt    time.Time
	ProposedBody *string
}

// LearningProposedReplacement is ProposedReplacement for a learning loaded with its contradictions and its pending
// review item.
func LearningProposedReplacement(learning *ent.OperationalLearning) (string, bool) {
	proposals := make([]ContradictionProposal, len(learning.Edges.Contradictions))
	for i, contradiction := range learning.Edges.Contradictions {
		proposals[i] = ContradictionProposal{CreatedAt: contradiction.CreatedAt, ProposedBody: contradiction.ProposedBody}
	}
	var flagBody *string
	for _, item := range learning.Edges.ReviewItems {
		flagBody = item.FlagProposedBody
	}
	return ProposedReplacement(learning.DisputedAt, proposals, flagBody)
}

// ProposedReplacement returns the text a learning's conflict proposes instead of it: the newest open
// contradiction's proposed body, otherwise the text an engineer's flag proposed. It reports false when nothing
// was proposed.
func ProposedReplacement(disputedAt *time.Time, contradictions []ContradictionProposal, flagProposedBody *string) (string, bool) {
	var newest *ContradictionProposal
	for i, contradiction := range contradictions {
		if contradiction.ProposedBody == nil || strings.TrimSpace(*contradiction.ProposedBody) == "" {
			continue
		}
		if !ContradictionOpen(disputedAt, contradiction.CreatedAt) {
			continue
		}
		if newest == nil || contradiction.CreatedAt.After(newest.CreatedAt) {
			newest = &contradictions[i]
		}
	}
	if newest != nil {
		return *newest.ProposedBody, true
	}
	if flagProposedBody != nil && strings.TrimSpace(*flagProposedBody) != "" {
		return *flagProposedBody, true
	}
	return "", false
}
