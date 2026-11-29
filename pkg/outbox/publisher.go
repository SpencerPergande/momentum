package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/SpencerPergande/momentum/pkg/events"
)

// Publisher sends unsent outbox rows to JetStream. Run it in its own
// goroutine for the life of the service. Several replicas can run at once:
// each batch locks its rows with FOR UPDATE SKIP LOCKED.
type Publisher struct {
	pool *pgxpool.Pool
	js   jetstream.JetStream
	o    PublisherOptions
}

// PublisherOptions tunes a Publisher. The zero value is fine.
type PublisherOptions struct {
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// PollInterval is the longest wait between checks when no
	// notification arrives. Defaults to 1 second.
	PollInterval time.Duration
	// BatchSize is the most rows sent per transaction. Defaults to 100.
	BatchSize int
	// Retention is how long sent rows are kept before they are deleted.
	// Defaults to 24 hours.
	Retention time.Duration
}

// NewPublisher returns a Publisher that reads the outbox table through pool
// and publishes to js.
func NewPublisher(pool *pgxpool.Pool, js jetstream.JetStream, opts ...PublisherOptions) *Publisher {
	var o PublisherOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.PollInterval <= 0 {
		o.PollInterval = time.Second
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 100
	}
	if o.Retention <= 0 {
		o.Retention = 24 * time.Hour
	}
	return &Publisher{pool: pool, js: js, o: o}
}

// Run publishes until ctx is cancelled, then returns nil. It wakes on
// NOTIFY from Add's trigger, and polls every PollInterval in case a
// notification is missed or the listening connection is lost. Errors are
// logged and retried, never returned.
func (p *Publisher) Run(ctx context.Context) error {
	log := p.o.Logger.With("component", "outbox")
	wake := make(chan struct{}, 1)
	go p.listen(ctx, log, wake)

	lastCleanup := time.Time{}
	for {
		for {
			n, err := p.PublishBatch(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				log.Warn("publishing outbox failed; will retry", "error", err)
				break
			}
			if n < p.o.BatchSize {
				break
			}
		}
		if time.Since(lastCleanup) > time.Hour {
			if err := p.cleanup(ctx); err != nil && ctx.Err() == nil {
				log.Warn("outbox cleanup failed", "error", err)
			}
			lastCleanup = time.Now()
		}

		t := time.NewTimer(p.o.PollInterval)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// listen holds a connection that LISTENs on Channel and signals wake on
// each notification. It reconnects after errors.
func (p *Publisher) listen(ctx context.Context, log *slog.Logger, wake chan<- struct{}) {
	for ctx.Err() == nil {
		err := p.listenOnce(ctx, wake)
		if ctx.Err() != nil {
			return
		}
		log.Warn("outbox listener lost; polling until it reconnects", "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(p.o.PollInterval):
		}
	}
}

func (p *Publisher) listenOnce(ctx context.Context, wake chan<- struct{}) error {
	conn, err := p.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	// A connection that was LISTENing must not go back to the pool.
	defer func() {
		_ = conn.Conn().Close(context.WithoutCancel(ctx))
		conn.Release()
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+Channel); err != nil {
		return err
	}
	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			return err
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// PublishBatch sends up to BatchSize unsent rows, oldest first, and marks
// them sent. It returns how many rows it sent. Run calls it; tests may call
// it directly.
func (p *Publisher) PublishBatch(ctx context.Context) (int, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("outbox: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	rows, err := tx.Query(ctx, `SELECT id, subject, payload FROM outbox
		WHERE sent_at IS NULL ORDER BY created_at, id LIMIT $1
		FOR UPDATE SKIP LOCKED`, p.o.BatchSize)
	if err != nil {
		return 0, fmt.Errorf("outbox: select: %w", err)
	}
	type row struct {
		ID      uuid.UUID
		Subject string
		Payload []byte
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return 0, fmt.Errorf("outbox: select: %w", err)
	}
	if len(batch) == 0 {
		return 0, nil
	}

	sent := make([]uuid.UUID, 0, len(batch))
	var pubErr error
	for _, r := range batch {
		msg := events.RawMsg(r.ID.String(), r.Subject, r.Payload)
		if _, err := p.js.PublishMsg(ctx, msg); err != nil {
			pubErr = fmt.Errorf("outbox: publish %s %s: %w", r.Subject, r.ID, err)
			break
		}
		sent = append(sent, r.ID)
	}
	if len(sent) > 0 {
		if _, err := tx.Exec(ctx, "UPDATE outbox SET sent_at = now() WHERE id = ANY($1)", sent); err != nil {
			return 0, errors.Join(pubErr, fmt.Errorf("outbox: mark sent: %w", err))
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, errors.Join(pubErr, fmt.Errorf("outbox: commit: %w", err))
		}
	}
	return len(sent), pubErr
}

func (p *Publisher) cleanup(ctx context.Context) error {
	_, err := p.pool.Exec(ctx, "DELETE FROM outbox WHERE sent_at < now() - make_interval(secs => $1)", p.o.Retention.Seconds())
	return err
}
