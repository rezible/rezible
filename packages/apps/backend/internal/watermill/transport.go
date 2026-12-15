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

// makeCountedTransportPublisher counts the messages handed to the transport: forwarded and ephemeral events.
func (ms *MessageQueue) makeCountedTransportPublisher(pub message.Publisher) (message.Publisher, error) {
	messagesPublished, messagesPublishedErr := otel.Meter("github.com/rezible/rezible").Int64Counter("backend.messages.published",
		metric.WithDescription("Watermill messages published"))
	if messagesPublishedErr != nil {
		return nil, fmt.Errorf("messages published counter: %w", messagesPublishedErr)
	}
	countMessage := func(msg *message.Message) {
		messagesPublished.Add(msg.Context(), 1)
	}
	return message.MessageTransformPublisherDecorator(countMessage)(pub)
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

// GoChannelTransport delivers in memory. Until a durable transport replaces it, a durable publish waits for every
// persistent handler to finish with the message, or give up and send it to the poison topic, so the outbox
// keeps an event until it has been handled. Live subscribers read from a separate channel that does not wait,
// so a slow stream cannot hold the outbox. A message being handled when the process stops is lost; that is
// accepted until the durable transport.
type GoChannelTransport struct {
	handled   *gochannel.GoChannel
	ephemeral *gochannel.GoChannel
}

var _ messages.Transport = (*GoChannelTransport)(nil)

func NewGoChannelTransport() *GoChannelTransport {
	return &GoChannelTransport{
		handled:   gochannel.NewGoChannel(gochannel.Config{BlockPublishUntilSubscriberAck: true}, goChannelLogger{channelLogger("handled")}),
		ephemeral: gochannel.NewGoChannel(gochannel.Config{}, channelLogger("live")),
	}
}

func (t *GoChannelTransport) EphemeralPublisher() message.Publisher {
	return t.ephemeral
}

func (t *GoChannelTransport) DurablePublisher() message.Publisher {
	return t
}

func (t *GoChannelTransport) Publish(topic string, msgs ...*message.Message) error {
	if liveErr := t.ephemeral.Publish(topic, msgs...); liveErr != nil {
		return fmt.Errorf("publish to live subscribers: %w", liveErr)
	}
	if handledErr := t.handled.Publish(topic, msgs...); handledErr != nil {
		return fmt.Errorf("publish to handlers: %w", handledErr)
	}
	return nil
}

func (t *GoChannelTransport) Subscriber(name string) (message.Subscriber, error) {
	return &wrappedSubscriber{Subscriber: t.handled}, nil
}

func (t *GoChannelTransport) LiveSubscriber(name string) (message.Subscriber, error) {
	return &wrappedSubscriber{Subscriber: t.ephemeral}, nil
}

func (t *GoChannelTransport) Close() error {
	return errors.Join(t.handled.Close(), t.ephemeral.Close())
}

type wrappedSubscriber struct {
	message.Subscriber
}

func (s *wrappedSubscriber) Close() error {
	return nil
}

// GoChannel logs empty channels at Info. A topic can legitimately have only live or only persistent listeners.
func channelLogger(component string) watermill.LoggerAdapter {
	return watermill.NewSlogLoggerWithLevelMapping(
		slog.Default().With("component", "watermill", "subsystem", component),
		map[slog.Level]slog.Level{slog.LevelDebug: watermill.LevelTrace, slog.LevelInfo: watermill.LevelTrace},
	)
}

// GoChannel has no discard callback. These two diagnostics cover a subscriber that closed before
// delivery or while sending or waiting for acknowledgement. Live subscribers may disconnect at any time.
type goChannelLogger struct {
	watermill.LoggerAdapter
}

func (l goChannelLogger) With(fields watermill.LogFields) watermill.LoggerAdapter {
	return goChannelLogger{l.LoggerAdapter.With(fields)}
}

func (l goChannelLogger) Info(msg string, fields watermill.LogFields) {
	if msg == "Pub/Sub closed, discarding msg" {
		l.discard(fields)
		return
	}
	l.LoggerAdapter.Info(msg, fields)
}

func (l goChannelLogger) Trace(msg string, fields watermill.LogFields) {
	if msg == "Closing, message discarded" {
		l.discard(fields)
		return
	}
	l.LoggerAdapter.Trace(msg, fields)
}

func (l goChannelLogger) discard(fields watermill.LogFields) {
	slog.Warn("persistent subscriber closed before acknowledgement", "component", "watermill",
		"topic", fields["topic"], "message_uuid", fields["message_uuid"])
}
