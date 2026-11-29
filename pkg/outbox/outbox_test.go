package outbox

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestAddRejectsNonEvents(t *testing.T) {
	if err := Add(context.Background(), nil, timestamppb.Now()); err == nil {
		t.Fatal("Add of a message without event_id should fail")
	}
}

func TestSQLAndMigration(t *testing.T) {
	if Migration.SQL != SQL || Migration.Name == "" {
		t.Fatal("Migration must carry SQL")
	}
	for _, want := range []string{"CREATE TABLE IF NOT EXISTS outbox", "pg_notify('" + Channel + "'", "sent_at"} {
		if !strings.Contains(SQL, want) {
			t.Errorf("SQL lacks %q", want)
		}
	}
}

func TestPublisherDefaults(t *testing.T) {
	p := NewPublisher(nil, nil)
	if p.o.PollInterval != time.Second || p.o.BatchSize != 100 || p.o.Retention != 24*time.Hour || p.o.Logger == nil {
		t.Fatalf("defaults = %+v", p.o)
	}
}
