package learnings

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/google/uuid"
)

// The kinds of observations an outcome's or a learning extraction's key is computed from.
const (
	// WatchObservationKind is a watch's recorded results.
	WatchObservationKind = "watch_check_results"
	// StatedObservationKind is the verdict a person stated for a situation.
	StatedObservationKind = "situation_stated_outcome"
	// ClosedSituationObservationKind is a situation's close.
	ClosedSituationObservationKind = "closed_situation"
)

// ObservationKey identifies an outcome's underlying observations from their IDs, in any order, so every record
// that reaches the same observations computes the same key.
func ObservationKey(kind string, ids []uuid.UUID) string {
	sorted := slices.Clone(ids)
	slices.SortFunc(sorted, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	sorted = slices.Compact(sorted)
	hash := sha256.New()
	hash.Write([]byte(kind))
	for _, id := range sorted {
		hash.Write(id[:])
	}
	return kind + ":" + hex.EncodeToString(hash.Sum(nil))
}

// CombinedObservationKey identifies the observations of several outcomes together, in any order: the key of the
// one outcome when there is one, so a record reaching one outcome directly or through its situation computes the
// same key.
func CombinedObservationKey(keys []string) string {
	sorted := slices.Clone(keys)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	if len(sorted) == 1 {
		return sorted[0]
	}
	hash := sha256.New()
	for _, key := range sorted {
		hash.Write([]byte(key))
		hash.Write([]byte{0})
	}
	return "combined:" + hex.EncodeToString(hash.Sum(nil))
}
