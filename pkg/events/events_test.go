package events

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
)

func TestSubjectAndConsumerName(t *testing.T) {
	e := &identityv1.UserCreated{}
	if got := Subject(e); got != "momentum.identity.v1.UserCreated" {
		t.Fatalf("Subject = %q", got)
	}
	if got := ConsumerName("rhythm", e); got != "rhythm-UserCreated" {
		t.Fatalf("ConsumerName = %q", got)
	}
}

func TestEventIDs(t *testing.T) {
	e := &identityv1.UserCreated{}
	if _, err := EventID(e); err == nil {
		t.Fatal("empty event_id should fail")
	}
	id, err := EnsureEventID(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uuid.Parse(id); err != nil || e.GetEventId() != id {
		t.Fatalf("EnsureEventID = %q, message has %q", id, e.GetEventId())
	}
	if again, _ := EnsureEventID(e); again != id {
		t.Fatal("EnsureEventID must keep an existing ID")
	}
	if _, err := EnsureEventID(timestamppb.Now()); err == nil {
		t.Fatal("a message without event_id should fail")
	}
	e.EventId = "nope"
	if _, err := EventID(e); err == nil {
		t.Fatal("non-UUID event_id should fail")
	}
}

func TestNewMsg(t *testing.T) {
	e := &identityv1.UserCreated{EventId: uuid.NewString(), UserId: "u1", OccurredAt: timestamppb.Now()}
	msg, err := NewMsg(e)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Subject != "momentum.identity.v1.UserCreated" ||
		msg.Header.Get("Nats-Msg-Id") != e.EventId ||
		msg.Header.Get(HeaderType) != "momentum.identity.v1.UserCreated" {
		t.Fatalf("msg = %+v", msg)
	}
	var back identityv1.UserCreated
	if err := proto.Unmarshal(msg.Data, &back); err != nil || !proto.Equal(&back, e) {
		t.Fatalf("payload round trip: %v", err)
	}
	if _, err := NewMsg(timestamppb.Now()); err == nil || !strings.Contains(err.Error(), "momentum.<service>.v1") {
		t.Fatalf("non-Momentum message: err = %v", err)
	}
}

func TestBackoff(t *testing.T) {
	cases := []struct {
		attempt uint64
		want    time.Duration
	}{{0, time.Second}, {1, time.Second}, {2, 2 * time.Second}, {3, 4 * time.Second}, {7, time.Minute}, {1000, time.Minute}}
	for _, c := range cases {
		if got := Backoff(c.attempt, time.Second, time.Minute); got != c.want {
			t.Errorf("Backoff(%d) = %v, want %v", c.attempt, got, c.want)
		}
	}
}

func TestSubscribeRejectsNonEvents(t *testing.T) {
	_, err := Subscribe(context.Background(), nil, "x", func(context.Context, *timestamppb.Timestamp) error { return nil })
	if err == nil {
		t.Fatal("Subscribe to a non-Momentum type should fail")
	}
}

func TestOnceRejectsBadID(t *testing.T) {
	if _, err := Once(context.Background(), nil, "not-a-uuid"); err == nil {
		t.Fatal("Once with a non-UUID should fail")
	}
}

func TestSubscribeOptionDefaults(t *testing.T) {
	o := SubscribeOptions{MinBackoff: 10 * time.Second, MaxBackoff: time.Second}
	o.defaults()
	if o.MaxBackoff != o.MinBackoff || o.AckWait != 30*time.Second || o.MaxAckPending != 64 || o.Logger == nil {
		t.Fatalf("defaults = %+v", o)
	}
}
