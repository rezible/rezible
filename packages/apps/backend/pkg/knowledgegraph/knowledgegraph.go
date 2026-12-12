package knowledgegraph

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

// Knowledge entity kinds Rezible reasons about. Every other kind is a free-form refinement of its category.
const (
	EntityKindService      = "service"
	EntityKindRepository   = "repository"
	EntityKindUser         = "user"
	EntityKindTeam         = "team"
	EntityKindAlert        = "alert"
	EntityKindSystemHazard = "system_hazard"
)

// IsService reports whether the category and kind name a service.
func IsService(category kne.Category, kind string) bool {
	return category == kne.CategoryContainer && kind == EntityKindService
}

// IsRepository reports whether the category and kind name a repository.
func IsRepository(category kne.Category, kind string) bool {
	return category == kne.CategoryCode && kind == EntityKindRepository
}

// IsMergeable reports whether a confirmed match can merge entities of the category and kind: services and
// repositories.
func IsMergeable(category kne.Category, kind string) bool {
	return IsService(category, kind) || (category == kne.CategoryCode && kind == EntityKindRepository)
}

// ParentClaim is a current contains relationship targeting an entity, as RankParentClaims ranks it: the highest
// authority and the earliest first observation among the relationship's live aliases.
type ParentClaim struct {
	RelationshipID  uuid.UUID
	Authority       schematypes.KnowledgeAuthority
	FirstObservedAt time.Time
}

// RankParentClaims orders an entity's parent claims best first: the highest authority, then the earliest first
// observation, then the lowest ID. All three come from stored evidence, so the order does not depend on the
// order claims were processed in. Placement chooses the best claim that closes no cycle. Staleness does not
// affect the rank.
func RankParentClaims(a, b ParentClaim) int {
	return cmp.Or(
		b.Authority.Compare(a.Authority),
		a.FirstObservedAt.Compare(b.FirstObservedAt),
		bytes.Compare(a.RelationshipID[:], b.RelationshipID[:]),
	)
}

// ClaimAliases returns the loaded aliases a parent claim stands on: its live aliases.
func ClaimAliases(claim *ent.KnowledgeRelationship) []*ent.KnowledgeSubjectAlias {
	claiming := make([]*ent.KnowledgeSubjectAlias, 0, len(claim.Edges.Aliases))
	for _, alias := range claim.Edges.Aliases {
		if alias.WithdrawnAt == nil {
			claiming = append(claiming, alias)
		}
	}
	return claiming
}

// ClaimProviders lists the providers of the aliases a parent claim stands on (ClaimAliases).
func ClaimProviders(claim *ent.KnowledgeRelationship) []string {
	aliases := ClaimAliases(claim)
	providers := make([]string, len(aliases))
	for i, alias := range aliases {
		providers[i] = alias.Provider
	}
	return providers
}

// MergeImpact is what confirming a match would change, as a person is shown it before confirming: the entity that
// survives and the one merged into it, the counts of records naming the merged entity, and the other proposals it
// would settle in the statuses they were shown.
type MergeImpact struct {
	SurvivorID       uuid.UUID
	MergedID         uuid.UUID
	Counts           []int
	ImpliedProposals []ImpliedProposal
}

// ImpliedProposal is another proposal a merge would settle, and the status it is shown in.
type ImpliedProposal struct {
	ID     uuid.UUID
	Status string
}

// Fingerprint identifies the impact independently of the order its proposals were listed in, so a confirmation
// can require the impact it was shown.
func (m MergeImpact) Fingerprint() string {
	implied := make([]string, len(m.ImpliedProposals))
	for i, proposal := range m.ImpliedProposals {
		implied[i] = proposal.ID.String() + ":" + proposal.Status
	}
	slices.Sort(implied)
	text := fmt.Sprintf("%s|%s|%v|%s", m.SurvivorID, m.MergedID, m.Counts, strings.Join(implied, ","))
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}
