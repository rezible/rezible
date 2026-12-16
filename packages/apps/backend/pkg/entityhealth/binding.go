package entityhealth

import (
	"cmp"
	"slices"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

// Binding is what a check reads: its installation, the datasource it was verified against, its scope within its
// profile's environment and its complete counter definition. Each check owns one binding; a profile never holds the
// same binding twice.
type Binding struct {
	IntegrationID uuid.UUID
	Datasource    string
	SegmentID     *uuid.UUID
	Read          schematypes.RequestErrorRatioRead
}

// ConfigBinding is the binding of a check with the configuration and segment.
func ConfigBinding(config schematypes.EntityHealthCheckConfig, segmentID *uuid.UUID) Binding {
	binding := Binding{SegmentID: segmentID}
	switch config.Kind {
	case schematypes.EntityHealthCheckRequestErrorRatio:
		if objective := config.RequestErrorRatio; objective != nil {
			binding.IntegrationID = objective.IntegrationID
			binding.Datasource = objective.Datasource
			binding.Read = objective.Read
		}
	}
	return binding
}

// Same reports whether two bindings read the same series. Matchers compare independent of order, each by its label,
// operator and exact value, and an empty collection equals an absent one.
func (b Binding) Same(other Binding) bool {
	sameSegment := (b.SegmentID == nil && other.SegmentID == nil) ||
		(b.SegmentID != nil && other.SegmentID != nil && *b.SegmentID == *other.SegmentID)
	return sameSegment &&
		b.IntegrationID == other.IntegrationID &&
		b.Datasource == other.Datasource &&
		b.Read.RequestMetric == other.Read.RequestMetric &&
		b.Read.Errors.Kind == other.Read.Errors.Kind &&
		b.Read.Errors.ErrorMetric == other.Read.Errors.ErrorMetric &&
		sameMatchers(b.Read.ServiceMatchers, other.Read.ServiceMatchers) &&
		sameMatchers(b.Read.Errors.ErrorMatchers, other.Read.Errors.ErrorMatchers)
}

func sameMatchers(a, b []schematypes.WatchLabelMatcher) bool {
	return slices.Equal(sortedMatchers(a), sortedMatchers(b))
}

func sortedMatchers(matchers []schematypes.WatchLabelMatcher) []schematypes.WatchLabelMatcher {
	sorted := slices.Clone(matchers)
	slices.SortFunc(sorted, func(x, y schematypes.WatchLabelMatcher) int {
		return cmp.Or(cmp.Compare(x.Label, y.Label), cmp.Compare(x.Op, y.Op), cmp.Compare(x.Value, y.Value))
	})
	return sorted
}
