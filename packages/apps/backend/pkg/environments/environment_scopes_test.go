package environments

import (
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
)

// testTree is Production with US, its cells 3 and 4, and EU.
type testTree struct {
	production, staging  uuid.UUID
	us, cell3, cell4, eu uuid.UUID
	tree                 *SegmentTree
}

func newTestTree() testTree {
	tt := testTree{
		production: uuid.New(),
		staging:    uuid.New(),
		us:         uuid.New(),
		cell3:      uuid.New(),
		cell4:      uuid.New(),
		eu:         uuid.New(),
	}
	segment := func(id uuid.UUID, name string, parent *uuid.UUID) *ent.EnvironmentSegment {
		return &ent.EnvironmentSegment{ID: id, EnvironmentID: tt.production, ParentID: parent, DisplayName: name}
	}
	tt.tree = NewSegmentTree(tt.production, []*ent.EnvironmentSegment{
		segment(tt.us, "US", nil),
		segment(tt.cell3, "Cell 3", &tt.us),
		segment(tt.cell4, "Cell 4", &tt.us),
		segment(tt.eu, "EU", nil),
		{ID: uuid.New(), EnvironmentID: tt.staging, DisplayName: "Staging US"},
	})
	return tt
}

func TestRelate(t *testing.T) {
	tt := newTestTree()
	none := uuid.Nil
	cases := []struct {
		name        string
		observed    []uuid.UUID
		environment uuid.UUID
		segment     *uuid.UUID
		want        rez.EnvironmentScopeRelation
	}{
		{"both state none", nil, tt.production, nil, rez.EnvironmentScopeSame},
		{"an observed none is the same as no segments", []uuid.UUID{none}, tt.production, nil, rez.EnvironmentScopeSame},
		{"the same segment", []uuid.UUID{tt.eu, tt.cell3}, tt.production, &tt.cell3, rez.EnvironmentScopeSame},
		{"the fact states none where one was observed", []uuid.UUID{tt.eu}, tt.production, nil, rez.EnvironmentScopeMayOverlap},
		{"the fact states one where none was observed", nil, tt.production, &tt.eu, rez.EnvironmentScopeMayOverlap},
		{"the fact is in an ancestor", []uuid.UUID{tt.cell3}, tt.production, &tt.us, rez.EnvironmentScopeMayOverlap},
		{"the fact is in a descendant", []uuid.UUID{tt.us}, tt.production, &tt.cell4, rez.EnvironmentScopeMayOverlap},
		{"one observation stated none", []uuid.UUID{none, tt.eu}, tt.production, &tt.us, rez.EnvironmentScopeMayOverlap},
		{"a sibling", []uuid.UUID{tt.cell3}, tt.production, &tt.cell4, rez.EnvironmentScopeOtherSegment},
		{"another branch", []uuid.UUID{tt.cell3}, tt.production, &tt.eu, rez.EnvironmentScopeOtherSegment},
		{"another environment", nil, tt.staging, nil, rez.EnvironmentScopeDifferent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			envScope := rez.EnvironmentScope{EnvironmentID: tt.production, SegmentIDs: tc.observed}
			assert.Equal(t, tc.want, tt.tree.Relate(envScope, tc.environment, tc.segment))
		})
	}
}

func TestFiltersSelectEachSegmentByItsRelation(t *testing.T) {
	tt := newTestTree()
	observedSets := [][]uuid.UUID{nil, {tt.eu}, {tt.cell3}, {tt.us, tt.eu}, {uuid.Nil, tt.cell4}}
	facts := []*uuid.UUID{nil, &tt.us, &tt.cell3, &tt.cell4, &tt.eu}
	for _, observed := range observedSets {
		envScope := rez.EnvironmentScope{EnvironmentID: tt.production, SegmentIDs: observed}
		filters := tt.tree.Filters(envScope)
		for index := 1; index < len(filters); index++ {
			assert.Less(t, EnvironmentScopeRelationRank(filters[index-1].Relation), EnvironmentScopeRelationRank(filters[index].Relation), "filters are in rank order")
		}
		for _, fact := range facts {
			var selected []rez.EnvironmentScopeRelation
			for _, filter := range filters {
				if selects(filter.Segments, fact) {
					selected = append(selected, filter.Relation)
				}
			}
			want := tt.tree.Relate(envScope, tt.production, fact)
			assert.Equal(t, []rez.EnvironmentScopeRelation{want}, selected, "observed %v, fact %v", observed, fact)
		}
	}
}

// selects is whether the selection keeps a fact in the segment, as the lookup it parameterizes does.
func selects(selection rez.SegmentSelection, segmentID *uuid.UUID) bool {
	if segmentID == nil {
		return selection.NoSegment
	}
	return slices.Contains(selection.IDs, *segmentID)
}

func TestPathAndEnvironmentScopeLabel(t *testing.T) {
	tt := newTestTree()
	path := tt.tree.Path(&tt.cell3)
	assert.Equal(t, []string{"US", "Cell 3"}, path)
	assert.Equal(t, "Production · US / Cell 3", EnvironmentScopeLabel("Production", path, rez.EnvironmentScopeSame))
	assert.Equal(t, "Production", EnvironmentScopeLabel("Production", nil, rez.EnvironmentScopeSame))
	assert.Equal(t, "Production · segment not stated", EnvironmentScopeLabel("Production", nil, rez.EnvironmentScopeMayOverlap), "never worded as a match")
	assert.Equal(t, "Staging", EnvironmentScopeLabel("Staging", nil, rez.EnvironmentScopeDifferent))
}
