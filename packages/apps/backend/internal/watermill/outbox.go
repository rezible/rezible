package watermill

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

func (ms *MessageQueue) registerOutboxBacklogGauge() (metric.Registration, error) {
	meter := otel.Meter("github.com/rezible/rezible")
	backlog, backlogErr := meter.Int64ObservableGauge("backend.messages.outbox_backlog",
		metric.WithDescription("Events written to the message outbox and not yet handled"))
	if backlogErr != nil {
		return nil, fmt.Errorf("create gauge: %w", backlogErr)
	}
	return meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		count, countErr := ms.outbox.CountMessages(ctx)
		if countErr != nil {
			return countErr
		}
		observer.ObserveInt64(backlog, count)
		return nil
	}, backlog)
}
