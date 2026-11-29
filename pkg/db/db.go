// Package db connects a service to its own Postgres database and applies
// its SQL migrations at startup.
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SpencerPergande/momentum/pkg/config"
)

// EnvURL is the environment variable that holds the Postgres URL.
const EnvURL = "DATABASE_URL"

// Connect opens a pool to url and checks that the database answers.
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The URL holds the password; do not echo it.
		return nil, fmt.Errorf("db: parse %s: invalid connection string", EnvURL)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: open pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping: %w", err)
	}
	return pool, nil
}

// ConnectFromEnv is Connect with the URL from DATABASE_URL.
func ConnectFromEnv(ctx context.Context) (*pgxpool.Pool, error) {
	url, err := config.Required(EnvURL)
	if err != nil {
		return nil, err
	}
	return Connect(ctx, url)
}

// Pinger is what Ready needs; *pgxpool.Pool satisfies it.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Ready returns a readiness check for server.Options.Ready: the database
// must answer a ping within 2 seconds.
func Ready(p Pinger) func(context.Context) error {
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := p.Ping(ctx); err != nil {
			return fmt.Errorf("db: not ready: %w", err)
		}
		return nil
	}
}

// InTx runs fn in a transaction. It commits when fn returns nil and rolls
// back otherwise.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, fn)
}
