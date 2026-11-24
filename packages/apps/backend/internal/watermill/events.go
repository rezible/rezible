package watermill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/ThreeDotsLabs/watermill/components/cqrs"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/execution"
)

var eventMarshaller = cqrs.JSONMarshaler{
	GenerateName: func(v any) string {
		if val := reflect.ValueOf(v); val.Kind() == reflect.Ptr && val.IsNil() {
			return ""
		}
		if msgEvent, ok := v.(rez.MessageEvent); ok {
			if name := msgEvent.MessageName(); name != "" {
				return name
			}
		}
		return cqrs.FullyQualifiedStructName(v)
	},
}

// makeOutboxEventBus publishes events to the outbox, in the caller's transaction when there is one.
func (ms *MessageQueue) makeOutboxEventBus() (*cqrs.EventBus, error) {
	outboxPub, outboxPubErr := ms.makeOutboxPublisher()
	if outboxPubErr != nil {
		return nil, fmt.Errorf("outbox publisher: %w", outboxPubErr)
	}
	fwdPub := forwarder.NewPublisher(outboxPub, forwarder.PublisherConfig{ForwarderTopic: outboxTopic})
	pub, pubErr := decorateEventsPublisher(fwdPub)
	if pubErr != nil {
		return nil, fmt.Errorf("decorate publisher: %w", pubErr)
	}
	return ms.makeEventBus(pub)
}

// makeLiveEventBus publishes events straight to the transport, skipping the outbox.
func (ms *MessageQueue) makeLiveEventBus(transportPub message.Publisher) (*cqrs.EventBus, error) {
	pub, pubErr := decorateEventsPublisher(transportPub)
	if pubErr != nil {
		return nil, fmt.Errorf("decorate publisher: %w", pubErr)
	}
	return ms.makeEventBus(pub)
}

func (ms *MessageQueue) makeEventBus(publisher message.Publisher) (*cqrs.EventBus, error) {
	return cqrs.NewEventBusWithConfig(publisher, cqrs.EventBusConfig{
		GeneratePublishTopic: func(params cqrs.GenerateEventPublishTopicParams) (string, error) {
			return ms.eventTopic(params.EventName), nil
		},
		OnPublish: func(params cqrs.OnEventSendParams) error {
			ms.setMessageEventScopesMetadata(params.Event, params.Message)
			return nil
		},
		Marshaler: eventMarshaller,
		Logger:    ms.logger,
	})
}

func (ms *MessageQueue) makeEventProcessor() (*cqrs.EventProcessor, error) {
	eventProcCfg := cqrs.EventProcessorConfig{
		SubscriberConstructor: func(params cqrs.EventProcessorSubscriberConstructorParams) (message.Subscriber, error) {
			return ms.transport.Subscriber(params.HandlerName)
		},
		GenerateSubscribeTopic: func(params cqrs.EventProcessorGenerateSubscribeTopicParams) (string, error) {
			return ms.eventTopic(params.EventName), nil
		},
		Marshaler: eventMarshaller,
		Logger:    ms.logger,
	}
	return cqrs.NewEventProcessorWithConfig(ms.router, eventProcCfg)
}

func (ms *MessageQueue) makeRetryMiddleware() message.HandlerMiddleware {
	retry := middleware.Retry{
		MaxRetries:      2,
		InitialInterval: time.Second,
		Logger:          ms.logger,
	}
	return retry.Middleware
}

func (ms *MessageQueue) makeThrottleMiddleware() message.HandlerMiddleware {
	throttle := middleware.NewThrottle(10, time.Second)
	return throttle.Middleware
}

func (ms *MessageQueue) attemptTimeout(next message.HandlerFunc) message.HandlerFunc {
	return func(msg *message.Message) ([]*message.Message, error) {
		attemptCtx, cancel := context.WithTimeout(msg.Context(), 30*time.Second)
		defer cancel()
		previousCtx := msg.Context()
		msg.SetContext(attemptCtx)
		out, handleErr := next(msg)
		msg.SetContext(previousCtx)
		return out, handleErr
	}
}

const messageMetadataKeyExecutionContext = execution.MetadataKey

func setMessageExecutionContext(msg *message.Message) error {
	if !execution.ContextExists(msg.Context()) {
		return fmt.Errorf("no execution context")
	}
	encodedExec, encodeErr := execution.GetContext(msg.Context()).Encode()
	if encodeErr != nil {
		return fmt.Errorf("marshal execution context: %w", encodeErr)
	}
	msg.Metadata.Set(messageMetadataKeyExecutionContext, string(encodedExec))
	return nil
}

func (ms *MessageQueue) restoreMessageContext(msg *message.Message) error {
	encodedExec := msg.Metadata.Get(messageMetadataKeyExecutionContext)
	if encodedExec == "" {
		return fmt.Errorf("message execution context metadata %q is missing", messageMetadataKeyExecutionContext)
	}

	exec, decodeErr := execution.DecodeContext([]byte(encodedExec))
	if decodeErr != nil {
		return fmt.Errorf("restoring execution context: %w", decodeErr)
	}

	msg.SetContext(execution.SetContext(msg.Context(), exec))
	return nil
}

func (ms *MessageQueue) restoreMessageAccessScope(fn message.HandlerFunc) message.HandlerFunc {
	return func(msg *message.Message) ([]*message.Message, error) {
		if err := ms.restoreMessageContext(msg); err != nil {
			return nil, err
		}
		return fn(msg)
	}
}

// dropDeletedTenantMessages acks, without forwarding it to any subscriber, an outbox message whose tenant was
// deleted after the message was committed. The forwarder's envelope carries the message's metadata; a message
// it cannot read goes on to the forwarder, which reports it.
func (ms *MessageQueue) dropDeletedTenantMessages(next message.HandlerFunc) message.HandlerFunc {
	return func(msg *message.Message) ([]*message.Message, error) {
		var envelope struct {
			Metadata message.Metadata `json:"metadata"`
		}
		if jsonErr := json.Unmarshal(msg.Payload, &envelope); jsonErr != nil {
			return next(msg)
		}
		exec, decodeErr := execution.DecodeContext([]byte(envelope.Metadata.Get(messageMetadataKeyExecutionContext)))
		if decodeErr != nil {
			return next(msg)
		}
		tenantID, hasTenant := exec.TenantID()
		if !hasTenant {
			return next(msg)
		}
		exists, existsErr := ms.tenantExists(msg.Context(), tenantID)
		if existsErr != nil {
			return nil, existsErr
		}
		if !exists {
			slog.InfoContext(msg.Context(), "dropped message for deleted tenant", "tenant_id", tenantID)
			return nil, nil
		}
		return next(msg)
	}
}

func (ms *MessageQueue) tenantExists(ctx context.Context, tenantID int) (bool, error) {
	rows, queryErr := ms.outboxDB.QueryContext(ctx, "SELECT EXISTS (SELECT 1 FROM tenants WHERE id = $1)", tenantID)
	if queryErr != nil {
		return false, fmt.Errorf("check message tenant exists: %w", queryErr)
	}
	// The query always returns a row; without one it failed, and the message must not be dropped.
	if !rows.Next() {
		return false, errors.Join(errors.New("check message tenant exists: no result"), rows.Close())
	}
	var exists bool
	if scanErr := rows.Scan(&exists); scanErr != nil {
		return false, errors.Join(fmt.Errorf("check message tenant exists: %w", scanErr), rows.Close())
	}
	return exists, rows.Close()
}
