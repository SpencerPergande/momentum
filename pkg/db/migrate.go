package db

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Migration is one SQL script. Name identifies it in the tracking table, so
// it must never change once applied.
type Migration struct {
	Name string
	SQL  string
}

// migrationLockKey is the advisory lock that serializes migrations when
// several replicas start at once. Each service has its own database, so one
// key is enough.
const migrationLockKey int64 = 0x6d6f6d656e74756d // "momentum"

// TrackingTable records applied migrations.
const TrackingTable = "schema_migrations"

// Load reads the *.sql files in dir of fsys, sorted by name. A service
// embeds its migrations with
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
// and passes dir "migrations". Each migration is named by its file name,
// for example "0001_init.sql".
func Load(fsys fs.FS, dir string) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("db: read migrations: %w", err)
	}
	var out []Migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		b, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("db: read migration %s: %w", e.Name(), err)
		}
		out = append(out, Migration{Name: e.Name(), SQL: string(b)})
	}
	slices.SortFunc(out, func(a, b Migration) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Migrate applies the shared migrations (in the order given), then the
// service's *.sql files in dir of fsys (sorted by name). Each migration
// that is not yet in schema_migrations runs in its own transaction and is
// recorded there. A session advisory lock makes concurrent replicas wait
// for each other.
//
// Shared migrations come from the packages that own the tables, for
// example outbox.Migration and events.ProcessedEventsMigration:
//
//	db.Migrate(ctx, pool, migrations, "migrations",
//	    outbox.Migration, events.ProcessedEventsMigration)
func Migrate(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS, dir string, shared ...Migration) error {
	own, err := Load(fsys, dir)
	if err != nil {
		return err
	}
	return Apply(ctx, pool, append(slices.Clone(shared), own...))
}

// Apply applies migrations in the given order, skipping those already
// recorded. Migrate is the usual entry point.
func Apply(ctx context.Context, pool *pgxpool.Pool, migrations []Migration) error {
	seen := make(map[string]bool, len(migrations))
	for _, m := range migrations {
		if m.Name == "" {
			return fmt.Errorf("db: migration with empty name")
		}
		if seen[m.Name] {
			return fmt.Errorf("db: duplicate migration name %q", m.Name)
		}
		seen[m.Name] = true
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("db: acquire connection for migrations: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockKey); err != nil {
		return fmt.Errorf("db: migration lock: %w", err)
	}
	defer func() {
		// Use a fresh context so the unlock runs even when ctx is done.
		_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLockKey)
	}()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS `+TrackingTable+` (
		name       text PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("db: create %s: %w", TrackingTable, err)
	}

	rows, err := conn.Query(ctx, "SELECT name FROM "+TrackingTable)
	if err != nil {
		return fmt.Errorf("db: read %s: %w", TrackingTable, err)
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("db: read %s: %w", TrackingTable, err)
	}
	done := make(map[string]bool, len(applied))
	for _, n := range applied {
		done[n] = true
	}

	for _, m := range migrations {
		if done[m.Name] {
			continue
		}
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, m.SQL); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO "+TrackingTable+" (name) VALUES ($1)", m.Name)
			return err
		})
		if err != nil {
			return fmt.Errorf("db: migration %s: %w", m.Name, err)
		}
	}
	return nil
}
