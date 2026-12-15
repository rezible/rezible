package watermill

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/ThreeDotsLabs/watermill"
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
	outboxPub, outboxPubErr := ms.outbox.Publisher(protocolLogger("outbox"))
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

// makeEphemeralEventBus publishes events straight to the transport, skipping the outbox.
func (ms *MessageQueue) makeEphemeralEventBus(transportPub message.Publisher) (*cqrs.EventBus, error) {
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
		// Retry logs only retry notifications. Exhausted attempts go to the poison handler.
		Logger: watermill.NewSlogLoggerWithLevelMapping(slog.Default().With("component", "watermill"), map[slog.Level]slog.Level{
			slog.LevelError: slog.LevelWarn,
		}),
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
		if restoreErr := ms.restoreMessageContext(msg); restoreErr != nil {
			return nil, restoreErr
		}
		return fn(msg)
	}
}
