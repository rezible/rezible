package learnings

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestObservationKey(t *testing.T) {
	a := uuid.MustParse("00000000-0000-0000-0000-000000000003")
	b := uuid.MustParse("ffffffff-0000-0000-0000-000000000001")
	c := uuid.MustParse("12345678-1234-1234-1234-123456789abc")

	t.Run("input order and duplicates do not change the key", func(t *testing.T) {
		assert.Equal(t, ObservationKey(WatchObservationKind, []uuid.UUID{a, b}), ObservationKey(WatchObservationKind, []uuid.UUID{b, a, a}))
	})
	t.Run("different observations have different keys", func(t *testing.T) {
		assert.NotEqual(t, ObservationKey(WatchObservationKind, []uuid.UUID{a}), ObservationKey(WatchObservationKind, []uuid.UUID{b}))
	})
	t.Run("different kinds have different keys", func(t *testing.T) {
		assert.NotEqual(t, ObservationKey(WatchObservationKind, []uuid.UUID{a}), ObservationKey(StatedObservationKind, []uuid.UUID{a}))
	})
	t.Run("keys keep their persisted format", func(t *testing.T) {
		assert.Equal(t, "watch_check_results:73be868741ac6ff7ba5591cf76ad53eb3fd154607f3548afa46f686f4bd49a85",
			ObservationKey(WatchObservationKind, []uuid.UUID{a, b, c, a}))
		assert.Equal(t, "situation_stated_outcome:63e7fa29e8e5a340b957b3f4649974c6fd72e8015686a0505a0806d516fad144",
			ObservationKey(StatedObservationKind, []uuid.UUID{c}))
		assert.Equal(t, "closed_situation:4e75e0cc3ac43a262e0ed2444e64e401ebd6bc000d4f76a231a1260f4613a821",
			ObservationKey(ClosedSituationObservationKind, nil))
	})
}

func TestCombinedObservationKey(t *testing.T) {
	t.Run("one unique key is preserved", func(t *testing.T) {
		assert.Equal(t, "x", CombinedObservationKey([]string{"x"}))
		assert.Equal(t, "x", CombinedObservationKey([]string{"x", "x"}))
	})
	t.Run("several keys are order and duplicate independent", func(t *testing.T) {
		combined := CombinedObservationKey([]string{"a:1", "b:2"})
		assert.Equal(t, combined, CombinedObservationKey([]string{"b:2", "a:1", "b:2"}))
		assert.Contains(t, combined, "combined:")
		assert.NotEqual(t, combined, CombinedObservationKey([]string{"a:1", "c:3"}))
		assert.Equal(t, "combined:f1dbb49edb27b3b5d7159c53669e810b70845ac8adc195f0b6788d24f0834e24", combined)
	})
}
