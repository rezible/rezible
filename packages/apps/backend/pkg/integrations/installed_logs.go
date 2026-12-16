package integrations

import (
	"context"
	"fmt"
	"time"

	"github.com/rezible/rezible/pkg/errs"
)

// LogQuerier reads logs for one service on demand. Results are returned to the
// caller and are never ingested as provider events.
type LogQuerier interface {
	SearchLogs(ctx context.Context, params LogSearchParams) (*LogSearchResult, error)
	CountLogs(ctx context.Context, params LogCountParams) (*LogCountResult, error)
	// CheckLogsAvailable returns why the installation cannot read logs, or nil, without calling the provider.
	CheckLogsAvailable() error
	// LogServiceName chooses the value the service's logs are read by, without calling the provider. It is
	// FromAlias only when one of the service's aliases is usable by the installation.
	LogServiceName(service LogService) LogServiceName
}

// LogService identifies the service whose logs are read. The integration chooses the value to query by.
type LogService struct {
	DisplayName string
	// Aliases are the reading installation's own provider resource refs for the service.
	Aliases []string
}

// LogServiceName is the value an integration read a service's logs by.
type LogServiceName struct {
	Value string
	// FromAlias is whether the value came from the installation's aliases rather than the display name.
	FromAlias bool
}

type LogSearchParams struct {
	Service  LogService
	Start    time.Time
	End      time.Time
	Contains string // optional literal text each line must contain
	Limit    int    // 0 uses DefaultLogSearchLimit
}

type LogCountParams struct {
	Service  LogService
	Start    time.Time
	End      time.Time
	Contains string        // optional literal text each counted line must contain
	Step     time.Duration // 0 uses the minimum step for the range
}

type LogLine struct {
	Time   time.Time
	Line   string
	Labels map[string]string
}

type LogSearchResult struct {
	Service LogServiceName
	Lines   []LogLine // newest first
	Read    ReadRecord
}

type LogCountResult struct {
	Service LogServiceName
	Points  []MetricPoint
	Read    ReadRecord
}

// Limits on log reads. A request outside them is errs.ErrInvalidInput naming the limit; the others adjust the
// result, and the result's ReadRecord.Limits says so.
const (
	DefaultLogSearchLimit = 50
	MaxLogSearchLimit     = 200
	MaxLogLineLength      = 2000 // runes
)

func (p LogSearchParams) Validate() error {
	if serviceErr := validateReadService(p.Service.DisplayName); serviceErr != nil {
		return serviceErr
	}
	if p.Limit < 0 {
		return fmt.Errorf("%w: limit must not be negative", errs.ErrInvalidInput)
	}
	if p.Limit > MaxLogSearchLimit {
		return fmt.Errorf("%w: limit of %d is above the maximum of %d lines", errs.ErrInvalidInput, p.Limit, MaxLogSearchLimit)
	}
	return validateReadRange(p.Start, p.End)
}

// EffectiveLimit is the number of lines the search may return.
func (p LogSearchParams) EffectiveLimit() int {
	if p.Limit == 0 {
		return DefaultLogSearchLimit
	}
	return p.Limit
}

func (p LogCountParams) Validate() error {
	if serviceErr := validateReadService(p.Service.DisplayName); serviceErr != nil {
		return serviceErr
	}
	if p.Step < 0 {
		return fmt.Errorf("%w: step must not be negative", errs.ErrInvalidInput)
	}
	return validateReadRange(p.Start, p.End)
}
