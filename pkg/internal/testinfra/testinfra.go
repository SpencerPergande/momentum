//go:build integration

// Package testinfra starts throwaway Postgres and NATS containers for the
// integration tests of pkg/ (make itest). It needs Docker.
package testinfra

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/testcontainers/testcontainers-go"
	tcnats "github.com/testcontainers/testcontainers-go/modules/nats"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Images close to the dev platform's versions (deploy/README.md).
const (
	PostgresImage = "postgres:17-alpine"
	NATSImage     = "nats:2.11-alpine"
)

// Postgres starts a Postgres container and returns its URL. The container
// is removed when the test ends.
func Postgres(t testing.TB) string {
	t.Helper()
	ctx := context.Background()
	c, err := tcpostgres.Run(ctx, PostgresImage,
		tcpostgres.WithDatabase("momentum"),
		tcpostgres.WithUsername("momentum"),
		tcpostgres.WithPassword("momentum"),
		tcpostgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	url, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	return url
}

// Pool starts Postgres and returns a pool to it.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), Postgres(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// NATS starts a NATS server with JetStream and returns a connection and
// its JetStream context.
func NATS(t testing.TB) (*nats.Conn, jetstream.JetStream) {
	t.Helper()
	ctx := context.Background()
	c, err := tcnats.Run(ctx, NATSImage)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start nats: %v", err)
	}
	url, err := c.ConnectionString(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nc, err := nats.Connect(url, nats.Timeout(10*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	return nc, js
}

// Eventually polls cond every 20ms until it is true or timeout passes.
func Eventually(t testing.TB, timeout time.Duration, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v: %s", timeout, msg)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
