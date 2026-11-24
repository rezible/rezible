package watermill

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	wotelfloss "github.com/dentech-floss/watermill-opentelemetry-go-extra/pkg/opentelemetry"
	"github.com/rezible/rezible/pkg/messages"
	wotel "github.com/voi-oss/watermill-opentelemetry/pkg/opentelemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// decorateEventsPublisher carries the execution context and trace context in the message metadata, inside a
// named publish span.
func decorateEventsPublisher(pub message.Publisher) (message.Publisher, error) {
	traced := wotel.NewNamedPublisherDecorator("pub", wotelfloss.NewTracePropagatingPublisherDecorator(pub))
	return &messageExecutionContextPublisher{Publisher: traced}, nil
}

// makeCountedTransportPublisher counts the messages handed to the transport: forwarded and live events.
func (ms *MessageQueue) makeCountedTransportPublisher() (message.Publisher, error) {
	messagesPublished, messagesPublishedErr := otel.Meter("github.com/rezible/rezible").Int64Counter("backend.messages.published",
		metric.WithDescription("Watermill messages published"))
	if messagesPublishedErr != nil {
		return nil, fmt.Errorf("messages published counter: %w", messagesPublishedErr)
	}
	countMessage := func(msg *message.Message) {
		messagesPublished.Add(msg.Context(), 1)
	}
	return message.MessageTransformPublisherDecorator(countMessage)(ms.transport.Publisher())
}

type messageExecutionContextPublisher struct {
	message.Publisher
}

func (p messageExecutionContextPublisher) Publish(topic string, messages ...*message.Message) error {
	for _, msg := range messages {
		if ctxErr := setMessageExecutionContext(msg); ctxErr != nil {
			return ctxErr
		}
	}
	return p.Publisher.Publish(topic, messages...)
}

// goChannelTransport delivers in memory. Until a durable transport replaces it, a publish waits for every
// persistent handler to finish with the message, or give up and send it to the poison topic, so the outbox
// keeps an event until it has been handled. Live subscribers read from a separate channel that does not wait,
// so a slow stream cannot hold the outbox. A message being handled when the process stops is lost; that is
// accepted until the durable transport.
type goChannelTransport struct {
	handled *gochannel.GoChannel
	live    *gochannel.GoChannel
}

func NewGoChannelTransport() messages.Transport {
	logger := watermill.NewSlogLogger(slog.Default())
	handled := gochannel.NewGoChannel(gochannel.Config{BlockPublishUntilSubscriberAck: true}, logger)
	live := gochannel.NewGoChannel(gochannel.Config{}, logger)
	return &goChannelTransport{handled: handled, live: live}
}

func (t *goChannelTransport) Publisher() message.Publisher {
	return t
}

func (t *goChannelTransport) Publish(topic string, msgs ...*message.Message) error {
	if liveErr := t.live.Publish(topic, msgs...); liveErr != nil {
		return fmt.Errorf("publish to live subscribers: %w", liveErr)
	}
	if handledErr := t.handled.Publish(topic, msgs...); handledErr != nil {
		return fmt.Errorf("publish to handlers: %w", handledErr)
	}
	return nil
}

func (t *goChannelTransport) Subscriber(name string) (message.Subscriber, error) {
	return &wrappedSubscriber{Subscriber: t.handled}, nil
}

func (t *goChannelTransport) AdhocSubscriber(name string) (message.Subscriber, error) {
	return &wrappedSubscriber{Subscriber: t.live}, nil
}

func (t *goChannelTransport) Close() error {
	return errors.Join(t.handled.Close(), t.live.Close())
}

type wrappedSubscriber struct {
	message.Subscriber
}

func (s *wrappedSubscriber) Close() error {
	return nil
}
