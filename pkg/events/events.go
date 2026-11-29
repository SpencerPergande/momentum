// Package events holds the NATS JetStream helpers every Momentum service
// uses: the MOMENTUM_EVENTS stream, event subjects and headers, a typed
// subscriber with durable pull consumers, and an idempotency table so a
// handler runs once per event ID.
//
// Services that write state publish through pkg/outbox, not Publish, so the
// event and the change commit together.
package events

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	// StreamName is the JetStream stream that carries every Momentum event.
	StreamName = "MOMENTUM_EVENTS"
	// StreamSubjects is the subject filter of StreamName.
	StreamSubjects = "momentum.>"
	// HeaderType carries the event message's full protobuf name, for
	// example "momentum.identity.v1.UserCreated".
	HeaderType = "Momentum-Type"
	// HeaderMsgID is the JetStream deduplication header. It carries the
	// event ID.
	HeaderMsgID = jetstream.MsgIDHeader
)

// Subject returns the subject an event is published to:
// momentum.<service>.v1.<Event>, which is the message's full protobuf name.
func Subject(event proto.Message) string {
	return string(event.ProtoReflect().Descriptor().FullName())
}

// checkSubject reports an error when the message is not a Momentum event
// type, so a wrong message cannot leak onto the stream.
func checkSubject(subject string) error {
	parts := strings.Split(subject, ".")
	if len(parts) != 4 || parts[0] != "momentum" || parts[2] != "v1" {
		return fmt.Errorf("events: %q is not a momentum.<service>.v1.<Event> message", subject)
	}
	return nil
}

// eventIDField returns the event_id field of the message, or an error when
// the message has none.
func eventIDField(m protoreflect.Message) (protoreflect.FieldDescriptor, error) {
	fd := m.Descriptor().Fields().ByName("event_id")
	if fd == nil || fd.Kind() != protoreflect.StringKind || fd.Cardinality() == protoreflect.Repeated {
		return nil, fmt.Errorf("events: %s has no string field event_id", m.Descriptor().FullName())
	}
	return fd, nil
}

// EventID returns the event's event_id field. It returns an error when the
// message has no event_id field or the value is not a UUID.
func EventID(event proto.Message) (string, error) {
	m := event.ProtoReflect()
	fd, err := eventIDField(m)
	if err != nil {
		return "", err
	}
	id := m.Get(fd).String()
	if _, err := uuid.Parse(id); err != nil {
		return "", fmt.Errorf("events: %s event_id %q is not a UUID", m.Descriptor().FullName(), id)
	}
	return id, nil
}

// EnsureEventID sets event_id to a new random UUID when it is empty, and
// returns the event's ID.
func EnsureEventID(event proto.Message) (string, error) {
	m := event.ProtoReflect()
	fd, err := eventIDField(m)
	if err != nil {
		return "", err
	}
	if m.Get(fd).String() == "" {
		m.Set(fd, protoreflect.ValueOfString(uuid.NewString()))
	}
	return EventID(event)
}

// NewMsg builds the NATS message for an event: its subject, the marshalled
// payload, and the Nats-Msg-Id and Momentum-Type headers. The event must
// already have an event_id.
func NewMsg(event proto.Message) (*nats.Msg, error) {
	subject := Subject(event)
	if err := checkSubject(subject); err != nil {
		return nil, err
	}
	id, err := EventID(event)
	if err != nil {
		return nil, err
	}
	payload, err := proto.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("events: marshal %s: %w", subject, err)
	}
	return RawMsg(id, subject, payload), nil
}

// RawMsg builds the NATS message for an already marshalled event.
func RawMsg(eventID, subject string, payload []byte) *nats.Msg {
	msg := nats.NewMsg(subject)
	msg.Data = payload
	msg.Header.Set(HeaderMsgID, eventID)
	msg.Header.Set(HeaderType, subject)
	return msg
}

// Publish sends one event straight to JetStream, filling event_id when it
// is empty. It does not go through an outbox, so use it only where no
// database change goes with the event (tests, the dev tools).
func Publish(ctx context.Context, js jetstream.JetStream, event proto.Message) error {
	if _, err := EnsureEventID(event); err != nil {
		return err
	}
	msg, err := NewMsg(event)
	if err != nil {
		return err
	}
	if _, err := js.PublishMsg(ctx, msg); err != nil {
		return fmt.Errorf("events: publish %s: %w", msg.Subject, err)
	}
	return nil
}

// EnsureStream creates the MOMENTUM_EVENTS stream on subjects momentum.>
// when it does not exist, and returns it. An existing stream is left as it
// is, whatever its settings.
//
// This is a convenience for dev and tests. In prod the platform (the NATS
// deploy config) owns the stream and its retention, replicas and limits.
func EnsureStream(ctx context.Context, js jetstream.JetStream) (jetstream.Stream, error) {
	s, err := js.Stream(ctx, StreamName)
	if err == nil {
		return s, nil
	}
	if !errors.Is(err, jetstream.ErrStreamNotFound) {
		return nil, fmt.Errorf("events: look up stream %s: %w", StreamName, err)
	}
	s, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:      StreamName,
		Subjects:  []string{StreamSubjects},
		Storage:   jetstream.FileStorage,
		Retention: jetstream.LimitsPolicy,
	})
	if errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) {
		// Another replica created it first.
		return js.Stream(ctx, StreamName)
	}
	if err != nil {
		return nil, fmt.Errorf("events: create stream %s: %w", StreamName, err)
	}
	return s, nil
}

// ConsumerName returns the durable consumer name for a service that
// consumes an event: <consumer-service>-<Event>, for example
// "rhythm-UserCreated".
func ConsumerName(service string, event proto.Message) string {
	return service + "-" + string(event.ProtoReflect().Descriptor().Name())
}
