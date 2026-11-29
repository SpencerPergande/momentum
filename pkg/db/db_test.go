package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadSortsSQLFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"migrations/0002_b.sql":   {Data: []byte("B")},
		"migrations/0001_a.sql":   {Data: []byte("A")},
		"migrations/README.md":    {Data: []byte("x")},
		"migrations/0010_c.sql":   {Data: []byte("C")},
		"migrations/sub/0003.sql": {Data: []byte("no")},
	}
	got, err := Load(fsys, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range got {
		names = append(names, m.Name+"="+m.SQL)
	}
	if strings.Join(names, ",") != "0001_a.sql=A,0002_b.sql=B,0010_c.sql=C" {
		t.Fatalf("Load = %v", names)
	}
	if _, err := Load(fsys, "missing"); err == nil {
		t.Fatal("missing dir should fail")
	}
}

func TestApplyRejectsBadNames(t *testing.T) {
	if err := Apply(context.Background(), nil, []Migration{{Name: "a"}, {Name: "a"}}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate: %v", err)
	}
	if err := Apply(context.Background(), nil, []Migration{{Name: ""}}); err == nil {
		t.Fatal("empty name should fail")
	}
}

type pinger struct{ err error }

func (p pinger) Ping(context.Context) error { return p.err }

func TestReady(t *testing.T) {
	if err := Ready(pinger{})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := Ready(pinger{errors.New("down")})(context.Background()); err == nil {
		t.Fatal("failing ping should fail")
	}
}

func TestConnectDoesNotLeakURL(t *testing.T) {
	_, err := Connect(context.Background(), "postgres://user:s3cret@%zz/db")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv(EnvURL, "")
	if _, err := ConnectFromEnv(context.Background()); err == nil {
		t.Fatal("missing DATABASE_URL should fail")
	}
}
