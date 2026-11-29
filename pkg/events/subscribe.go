package events

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
)

// Handler handles one event. Returning an error redelivers the event later
// with a growing delay. A handler must be idempotent: JetStream delivers at
// least once. Use Once or OnceTx to skip event IDs already handled.
type Handler[T proto.Message] func(ctx context.Context, event T) error

// SubscribeOptions tunes Subscribe. The zero value is fine.
type SubscribeOptions struct {
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// AckWait is how long JetStream waits for an ack before redelivering.
	// Defaults to 30 seconds. A handler that runs longer is cancelled.
	AckWait time.Duration
	// MinBackoff and MaxBackoff bound the redelivery delay after a handler
	// error. The delay doubles on each attempt. Defaults: 1s and 1m.
	MinBackoff, MaxBackoff time.Duration
	// MaxAckPending limits events in flight at once. Defaults to 64.
	MaxAckPending int
}

func (o *SubscribeOptions) defaults() {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.AckWait <= 0 {
		o.AckWait = 30 * time.Second
	}
	if o.MinBackoff <= 0 {
		o.MinBackoff = time.Second
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = time.Minute
	}
	if o.MaxBackoff < o.MinBackoff {
		o.MaxBackoff = o.MinBackoff
	}
	if o.MaxAckPending <= 0 {
		o.MaxAckPending = 64
	}
}

// Backoff returns the redelivery delay after the given delivery attempt
// (1 for the first delivery): min doubled per attempt, capped at max.
func Backoff(attempt uint64, min, max time.Duration) time.Duration {
	d := min
	for i := uint64(1); i < attempt; i++ {
		d *= 2
		if d >= max || d <= 0 {
			return max
		}
	}
	if d > max {
		return max
	}
	return d
}

// Subscribe consumes events of type T from MOMENTUM_EVENTS with the durable
// pull consumer consumerName (see ConsumerName), filtered to T's subject.
// The consumer is created, or updated, on the stream, and starts from the
// first event in the stream the first time it is created.
//
// Each event is decoded and passed to handler. On success the event is
// acked. On error it is Nak'ed with a delay (see Backoff). An event that
// cannot be decoded is terminated and logged, because retrying cannot fix
// it.
//
// Consuming stops when ctx is cancelled or when Stop is called on the
// returned ConsumeContext. The stream must exist (see EnsureStream).
func Subscribe[T proto.Message](ctx context.Context, js jetstream.JetStream, consumerName string, handler Handler[T], opts ...SubscribeOptions) (jetstream.ConsumeContext, error) {
	var o SubscribeOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	o.defaults()

	var zero T
	msgType := zero.ProtoReflect().Type()
	subject := string(msgType.Descriptor().FullName())
	if err := checkSubject(subject); err != nil {
		return nil, err
	}

	cons, err := js.CreateOrUpdateConsumer(ctx, StreamName, jetstream.ConsumerConfig{
		Durable:       consumerName,
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		AckWait:       o.AckWait,
		MaxDeliver:    -1,
		MaxAckPending: o.MaxAckPending,
	})
	if err != nil {
		return nil, fmt.Errorf("events: consumer %s on %s: %w", consumerName, subject, err)
	}

	log := o.Logger.With("consumer", consumerName, "subject", subject)
	cc, err := cons.Consume(func(msg jetstream.Msg) {
		handle(ctx, log, msg, msgType.New().Interface().(T), handler, o)
	})
	if err != nil {
		return nil, fmt.Errorf("events: consume %s: %w", consumerName, err)
	}
	go func() {
		select {
		case <-ctx.Done():
			cc.Stop()
		case <-cc.Closed():
		}
	}()
	return cc, nil
}

func handle[T proto.Message](ctx context.Context, log *slog.Logger, msg jetstream.Msg, event T, handler Handler[T], o SubscribeOptions) {
	var attempt, seq uint64 = 1, 0
	if md, err := msg.Metadata(); err == nil {
		attempt = md.NumDelivered
		seq = md.Sequence.Stream
	}
	if err := proto.Unmarshal(msg.Data(), event); err != nil {
		log.Error("dropping event that cannot be decoded", "error", err, "msg_id", msg.Headers().Get(HeaderMsgID))
		_ = msg.Term()
		return
	}
	hctx, cancel := context.WithTimeout(withSeq(ctx, seq), o.AckWait)
	defer cancel()
	if err := handler(hctx, event); err != nil {
		delay := Backoff(attempt, o.MinBackoff, o.MaxBackoff)
		log.Warn("event handler failed; will retry", "error", err, "attempt", attempt, "retry_in", delay, "msg_id", msg.Headers().Get(HeaderMsgID))
		_ = msg.NakWithDelay(delay)
		return
	}
	if err := msg.Ack(); err != nil {
		log.Warn("ack failed; the event may be redelivered", "error", err)
	}
}

type seqKey struct{}

func withSeq(ctx context.Context, seq uint64) context.Context {
	return context.WithValue(ctx, seqKey{}, seq)
}

// Seq returns the stream sequence of the event a handler is running for, or
// 0 outside a Subscribe handler. The sequence grows with every event in
// MOMENTUM_EVENTS, and a service's outbox publishes its events in the order
// it wrote them. So, unlike occurred_at, it orders two events of one service
// that carry the same time (for example under the frozen dev clock). Store it
// with the state an event sets, and let a later sequence win.
func Seq(ctx context.Context) uint64 {
	s, _ := ctx.Value(seqKey{}).(uint64)
	return s
}

// WithSeq returns ctx carrying seq, for tests that call a handler directly.
func WithSeq(ctx context.Context, seq uint64) context.Context { return withSeq(ctx, seq) }
