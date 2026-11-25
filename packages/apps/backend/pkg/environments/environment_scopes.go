// Package environments holds pure logic over an organization's environments and segment trees.
package environments

import (
	"slices"
	"strings"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
)

// SegmentTree is an environment's segments, archived or not, held in memory to relate facts by segment and to
// name segments by their path.
type SegmentTree struct {
	environmentID uuid.UUID
	byID          map[uuid.UUID]*ent.EnvironmentSegment
	// ids are the segments' IDs in the order given.
	ids []uuid.UUID
}

// NewSegmentTree holds the environment's segments. Segments of other environments are left out.
func NewSegmentTree(environmentID uuid.UUID, segments []*ent.EnvironmentSegment) *SegmentTree {
	tree := &SegmentTree{environmentID: environmentID, byID: make(map[uuid.UUID]*ent.EnvironmentSegment, len(segments))}
	for _, segment := range segments {
		if segment.EnvironmentID != environmentID {
			continue
		}
		tree.byID[segment.ID] = segment
		tree.ids = append(tree.ids, segment.ID)
	}
	return tree
}

// Contains reports whether the segment belongs to the tree's environment.
func (t *SegmentTree) Contains(segmentID uuid.UUID) bool {
	_, found := t.byID[segmentID]
	return found
}

// Path is the display names on the segment's path from the top segment down to it; nil for no segment or one
// not in the tree.
func (t *SegmentTree) Path(segmentID *uuid.UUID) []string {
	if segmentID == nil {
		return nil
	}
	var path []string
	for id := segmentID; id != nil; {
		segment, found := t.byID[*id]
		if !found {
			break
		}
		path = append(path, segment.DisplayName)
		id = segment.ParentID
	}
	slices.Reverse(path)
	return path
}

// Segment is the segment as facts show it; nil for no segment.
func (t *SegmentTree) Segment(segmentID *uuid.UUID) *rez.EnvironmentScopeSegment {
	if segmentID == nil {
		return nil
	}
	return &rez.EnvironmentScopeSegment{ID: *segmentID, Path: t.Path(segmentID)}
}

// isAncestorOrSelf reports whether ancestor is the segment or one of the segments above it.
func (t *SegmentTree) isAncestorOrSelf(ancestor, segmentID uuid.UUID) bool {
	for id := &segmentID; id != nil; {
		if *id == ancestor {
			return true
		}
		segment, found := t.byID[*id]
		if !found {
			return false
		}
		id = segment.ParentID
	}
	return false
}

// relateSegments is how a fact in one segment relates to a fact in another, uuid.Nil standing for none.
func (t *SegmentTree) relateSegments(a, b uuid.UUID) rez.EnvironmentScopeRelation {
	switch {
	case a == b:
		return rez.EnvironmentScopeSame
	case a == uuid.Nil || b == uuid.Nil:
		return rez.EnvironmentScopeMayOverlap
	case t.isAncestorOrSelf(a, b) || t.isAncestorOrSelf(b, a):
		return rez.EnvironmentScopeMayOverlap
	default:
		return rez.EnvironmentScopeOtherSegment
	}
}

// scopeSegments are the environment scope's segments, uuid.Nil when it states none.
func scopeSegments(envScope rez.EnvironmentScope) []uuid.UUID {
	if len(envScope.SegmentIDs) == 0 {
		return []uuid.UUID{uuid.Nil}
	}
	return envScope.SegmentIDs
}

// Relate is how a fact in the environment and segment relates to the environment scope: the closest relation
// across the scope's segments. The tree must hold the scope's environment.
func (t *SegmentTree) Relate(envScope rez.EnvironmentScope, environmentID uuid.UUID, segmentID *uuid.UUID) rez.EnvironmentScopeRelation {
	if environmentID != envScope.EnvironmentID {
		return rez.EnvironmentScopeDifferent
	}
	fact := uuid.Nil
	if segmentID != nil {
		fact = *segmentID
	}
	closest := rez.EnvironmentScopeOtherSegment
	for _, segment := range scopeSegments(envScope) {
		relation := t.relateSegments(segment, fact)
		if EnvironmentScopeRelationRank(relation) < EnvironmentScopeRelationRank(closest) {
			closest = relation
		}
	}
	return closest
}

// EnvironmentScopeRelationRank orders relations from the closest, EnvironmentScopeSame, to EnvironmentScopeDifferent.
func EnvironmentScopeRelationRank(relation rez.EnvironmentScopeRelation) int {
	return slices.Index([]rez.EnvironmentScopeRelation{
		rez.EnvironmentScopeSame,
		rez.EnvironmentScopeMayOverlap,
		rez.EnvironmentScopeOtherSegment,
		rez.EnvironmentScopeDifferent,
	}, relation)
}

// EnvironmentScopeSegmentFilter selects the facts in the environment scope's environment of one relation to it.
type EnvironmentScopeSegmentFilter struct {
	Relation rez.EnvironmentScopeRelation
	Segments rez.SegmentSelection
}

// Filters split the segments of the environment scope's environment, and stating none, by Relate, in rank
// order, so a lookup can rank by relation before it limits. Each segment of the tree, and stating none, is
// selected by exactly one filter; a relation nothing has is left out.
func (t *SegmentTree) Filters(envScope rez.EnvironmentScope) []EnvironmentScopeSegmentFilter {
	byRelation := map[rez.EnvironmentScopeRelation]*rez.SegmentSelection{}
	selection := func(relation rez.EnvironmentScopeRelation) *rez.SegmentSelection {
		if byRelation[relation] == nil {
			byRelation[relation] = &rez.SegmentSelection{}
		}
		return byRelation[relation]
	}
	selection(t.Relate(envScope, envScope.EnvironmentID, nil)).NoSegment = true
	for _, id := range t.ids {
		relation := t.Relate(envScope, envScope.EnvironmentID, &id)
		selected := selection(relation)
		selected.IDs = append(selected.IDs, id)
	}

	var filters []EnvironmentScopeSegmentFilter
	for _, relation := range []rez.EnvironmentScopeRelation{rez.EnvironmentScopeSame, rez.EnvironmentScopeMayOverlap, rez.EnvironmentScopeOtherSegment} {
		if selected, found := byRelation[relation]; found {
			filters = append(filters, EnvironmentScopeSegmentFilter{Relation: relation, Segments: *selected})
		}
	}
	return filters
}

// PathLabel joins a segment path for people, as "US / Cell 3".
func PathLabel(path []string) string {
	return strings.Join(path, " / ")
}

// EnvironmentScopeLabel names a fact's environment and segment for people, as "Production · US / Cell 3", or
// "Production". A fact that states no segment where one was stated is "Production · segment not stated", so it
// never reads as a match.
func EnvironmentScopeLabel(environmentName string, segmentPath []string, relation rez.EnvironmentScopeRelation) string {
	switch {
	case len(segmentPath) > 0:
		return environmentName + " · " + PathLabel(segmentPath)
	case relation == rez.EnvironmentScopeMayOverlap:
		return environmentName + " · segment not stated"
	default:
		return environmentName
	}
}
