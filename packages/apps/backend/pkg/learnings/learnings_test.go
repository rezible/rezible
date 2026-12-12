package learnings

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRankOrdersRecalledLearnings(t *testing.T) {
	now := time.Now()
	base := Rank{Specificity: SpecificityDirect, Confirmed: true, Clean: true, LastVerifiedAt: now, ID: uuid.New()}
	with := func(change func(*Rank)) Rank {
		r := base
		r.ID = uuid.New()
		change(&r)
		return r
	}

	dependency := with(func(r *Rank) { r.Specificity = SpecificityDependency })
	textOnly := with(func(r *Rank) { r.Specificity = SpecificityText })
	exactEnvironment := with(func(r *Rank) { r.EnvironmentExact = true })
	unconfirmed := with(func(r *Rank) { r.Confirmed = false })
	disputed := with(func(r *Rank) { r.Clean = false })
	older := with(func(r *Rank) { r.LastVerifiedAt = now.Add(-time.Hour) })
	corroborated := with(func(r *Rank) { r.LastVerifiedAt = now.Add(-time.Hour); r.CorroborationCount = 3 })
	// An unconfirmed learning on the exact scope still outranks a confirmed one through a dependency.
	unconfirmedDirect := with(func(r *Rank) { r.Confirmed = false; r.Clean = false })

	ranks := []Rank{textOnly, dependency, disputed, older, unconfirmed, base, corroborated, exactEnvironment, unconfirmedDirect}
	slices.SortFunc(ranks, Rank.Compare)
	require.Equal(t, []Rank{exactEnvironment, base, corroborated, older, disputed, unconfirmed, unconfirmedDirect, dependency, textOnly}, ranks)
}

func TestProposedReplacement(t *testing.T) {
	disputedAt := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	text := func(value string) *string { return &value }
	before := ContradictionProposal{CreatedAt: disputedAt.Add(-time.Hour), ProposedBody: text("closed")}
	first := ContradictionProposal{CreatedAt: disputedAt, ProposedBody: text("first")}
	newer := ContradictionProposal{CreatedAt: disputedAt.Add(time.Hour), ProposedBody: text("newer")}
	newestBare := ContradictionProposal{CreatedAt: disputedAt.Add(2 * time.Hour)}

	cases := []struct {
		name           string
		disputedAt     *time.Time
		contradictions []ContradictionProposal
		flag           *string
		want           string
		proposed       bool
	}{
		{name: "newest open proposal", disputedAt: &disputedAt, contradictions: []ContradictionProposal{first, newer, newestBare}, flag: text("flag"), want: "newer", proposed: true},
		{name: "a closed contradiction proposes nothing", disputedAt: &disputedAt, contradictions: []ContradictionProposal{before}, flag: text("flag"), want: "flag", proposed: true},
		{name: "an undisputed learning has only the flag", contradictions: []ContradictionProposal{first}, flag: text("flag"), want: "flag", proposed: true},
		{name: "nothing proposed", disputedAt: &disputedAt, contradictions: []ContradictionProposal{newestBare}, flag: text("  ")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, proposed := ProposedReplacement(tc.disputedAt, tc.contradictions, tc.flag)
			require.Equal(t, tc.proposed, proposed)
			require.Equal(t, tc.want, got)
		})
	}
}
