//go:build integration

package db_test

import (
	"context"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/internal/testinfra"
)

func TestMigrateIntegration(t *testing.T) {
	ctx := context.Background()
	url := testinfra.Postgres(t)
	t.Setenv(db.EnvURL, url)
	pool, err := db.ConnectFromEnv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Ready(pool)(ctx); err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{
		"migrations/0001_things.sql": {Data: []byte("CREATE TABLE things (id int PRIMARY KEY); INSERT INTO things VALUES (1);")},
		"migrations/0002_more.sql":   {Data: []byte("INSERT INTO things VALUES (2);")},
	}
	shared := db.Migration{Name: "shared/0001.sql", SQL: "CREATE TABLE shared_t (x int);"}

	// Several replicas starting at once: the advisory lock serializes them
	// and each migration runs once.
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = db.Migrate(ctx, pool, fsys, "migrations", shared)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM things").Scan(&n); err != nil || n != 2 {
		t.Fatalf("things = %d, %v", n, err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+db.TrackingTable).Scan(&n); err != nil || n != 3 {
		t.Fatalf("tracked = %d, %v", n, err)
	}

	// A new migration is applied; a failing one rolls back and is not
	// recorded.
	fsys["migrations/0003_bad.sql"] = &fstest.MapFile{Data: []byte("INSERT INTO things VALUES (3); SELECT nope;")}
	if err := db.Migrate(ctx, pool, fsys, "migrations", shared); err == nil {
		t.Fatal("bad migration should fail")
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM things").Scan(&n); err != nil || n != 2 {
		t.Fatalf("bad migration was not rolled back: things = %d, %v", n, err)
	}
	fsys["migrations/0003_bad.sql"] = &fstest.MapFile{Data: []byte("INSERT INTO things VALUES (3);")}
	if err := db.Migrate(ctx, pool, fsys, "migrations", shared); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM things").Scan(&n); err != nil || n != 3 {
		t.Fatalf("things = %d, %v", n, err)
	}
}
