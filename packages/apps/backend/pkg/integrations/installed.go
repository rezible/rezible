package integrations

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/rezible/rezible/pkg/errs"
)

// HealthChecker reports whether an installation can currently reach its provider.
type HealthChecker interface {
	CheckHealth(ctx context.Context) error
}

// ReadRecord describes the read that produced a result.
type ReadRecord struct {
	DataSourceUID string
	Query         string // the exact query sent
	Start         time.Time
	End           time.Time
	Step          time.Duration // zero when the read has no step
	RanAt         time.Time
	Limits        []string // each limit that cut or adjusted the result, in plain words
	ExploreURL    string   // opens the same query and range in the provider; empty when there is none
}

// Limits on log and metric reads. A request outside them is errs.ErrInvalidInput naming the limit; the
// others adjust the result, and the result's ReadRecord.Limits says so.
const (
	MaxTelemetryReadRange = 6 * time.Hour
	MaxTelemetryPoints    = 300 // per series; sets the minimum step
	TelemetryReadTimeout  = 10 * time.Second
	// MaxTelemetryResponseBytes bounds one provider response; a larger response fails the read.
	MaxTelemetryResponseBytes = 5 << 20
)

// ErrResponseTooLarge is a provider response over MaxTelemetryResponseBytes.
var ErrResponseTooLarge = errors.New("the response was larger than 5 MB")

func validateReadService(service string) error {
	if strings.TrimSpace(service) == "" {
		return fmt.Errorf("%w: service is required", errs.ErrInvalidInput)
	}
	return nil
}

func validateReadRange(start, end time.Time) error {
	if !end.After(start) {
		return fmt.Errorf("%w: end must be after start", errs.ErrInvalidInput)
	}
	if end.Sub(start) > MaxTelemetryReadRange {
		return fmt.Errorf("%w: range of %s is longer than the %s limit", errs.ErrInvalidInput, end.Sub(start), MaxTelemetryReadRange)
	}
	return nil
}

// ReadStep returns the step, in whole seconds, for a range read of at most MaxTelemetryPoints points. A
// zero requested step uses the minimum. When a smaller step is raised, it also returns the limit to record.
func ReadStep(start, end time.Time, requested time.Duration) (time.Duration, string) {
	minSeconds := max(1, math.Ceil(end.Sub(start).Seconds()/MaxTelemetryPoints))
	minStep := time.Duration(minSeconds) * time.Second
	if requested == 0 {
		return minStep, ""
	}
	if requested < minStep {
		limit := fmt.Sprintf("step raised from %s to %s to stay within %d points", requested, minStep, MaxTelemetryPoints)
		return minStep, limit
	}
	return time.Duration(math.Ceil(requested.Seconds())) * time.Second, ""
}
