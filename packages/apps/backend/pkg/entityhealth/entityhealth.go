// Package entityhealth holds the pure rules of entity health: where each poll's window falls and when it is due,
// how a check's reading is judged, how long its evidence stays current, and how check statuses combine into an
// entity's health. Every function judges the rules, counts and times it is given; none reads a clock, database or
// provider.
package entityhealth

import (
	"fmt"
	"math"

	"github.com/google/uuid"

	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/watches"
)

// DefaultMinRequests is the request count per five-minute bucket a request error ratio check needs unless it
// states another.
const DefaultMinRequests = 100

// MaxEnabledChecks is how many checks an organization may have in enabled profiles at once.
const MaxEnabledChecks = 5

// ValidateConfig checks a check's configuration: its kind, that exactly the matching payload is set, and the
// payload's own limits.
func ValidateConfig(config schematypes.EntityHealthCheckConfig) error {
	switch config.Kind {
	case schematypes.EntityHealthCheckRequestErrorRatio:
		if config.RequestErrorRatio == nil {
			return invalid("A request error ratio check needs its read and rule.")
		}
		return validateRequestErrorRatio(*config.RequestErrorRatio)
	default:
		return invalid("A health check is a request error ratio.")
	}
}

func validateRequestErrorRatio(config schematypes.RequestErrorRatioObjectiveConfig) error {
	if config.IntegrationID == uuid.Nil {
		return invalid("Choose the metrics installation the check reads.")
	}
	if config.Datasource == "" {
		return invalid("The check's read has no verified data source.")
	}
	if !finite(config.MaxErrorRatio) || config.MaxErrorRatio < 0 || config.MaxErrorRatio > 1 {
		return invalid("The maximum error ratio is between 0 and 1.")
	}
	if !finite(config.MinRequests) || config.MinRequests <= 0 {
		return invalid("The minimum request count is positive.")
	}
	return watches.ValidateErrorRatioRead(config.Read)
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func invalid(format string, args ...any) error {
	return errs.New(errs.CodeInvalidInput, fmt.Sprintf(format, args...))
}
