package step

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/type/date"

	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/step/v1/stepv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
)

// These tests run the real handler stack without a database: every case
// stops in the interceptors, before the handler touches the pool.

const (
	rid   = "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d"
	other = "3b6c8d9e-1f2a-4b3c-8d4e-5f6a7b8c9d0e"
)

func testClient(t *testing.T) (stepv1connect.StepServiceClient, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	path, h, err := NewHandler(New(nil, clk, nil), auth.NewVerifier(pub, clk))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tok, _, err := auth.NewSigner(priv, clk).Issue(auth.User{ID: "6f1c2d3e-4b5a-4c6d-8e7f-0a1b2c3d4e5f", TimeZone: "Europe/Berlin"})
	if err != nil {
		t.Fatal(err)
	}
	return stepv1connect.NewStepServiceClient(srv.Client(), srv.URL), tok
}

func signed[T any](tok string, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if tok != "" {
		req.Header().Set("Cookie", auth.AccessCookie+"="+tok)
	}
	return req
}

func day(y, m, d int32) *date.Date { return &date.Date{Year: y, Month: m, Day: d} }

func validTake() *stepv1.TakeStepRequest {
	return &stepv1.TakeStepRequest{
		RequestId: rid, RhythmId: other, LocalDate: day(2026, 11, 28),
		Size: &stepv1.TakeStepRequest_Amount{Amount: 1},
	}
}

func TestHandlerNeedsSession(t *testing.T) {
	c, _ := testClient(t)
	ctx := context.Background()
	calls := map[string]func() error{
		"TakeStep": func() error { _, err := c.TakeStep(ctx, signed("", validTake())); return err },
		"UpdateStep": func() error {
			_, err := c.UpdateStep(ctx, signed("", &stepv1.UpdateStepRequest{RequestId: rid, StepId: other, Size: &stepv1.UpdateStepRequest_Amount{Amount: 1}}))
			return err
		},
		"RemoveStep": func() error {
			_, err := c.RemoveStep(ctx, signed("", &stepv1.RemoveStepRequest{RequestId: rid, StepId: other}))
			return err
		},
		"ListSteps": func() error {
			_, err := c.ListSteps(ctx, signed("", &stepv1.ListStepsRequest{RhythmId: rid, StartDate: day(2026, 11, 1), EndDate: day(2026, 11, 28)}))
			return err
		},
		"TakeRestDay": func() error {
			_, err := c.TakeRestDay(ctx, signed("", &stepv1.TakeRestDayRequest{RequestId: rid, RhythmId: other, LocalDate: day(2026, 11, 28)}))
			return err
		},
		"CancelRestDay": func() error {
			_, err := c.CancelRestDay(ctx, signed("", &stepv1.CancelRestDayRequest{RequestId: rid, RhythmId: other, LocalDate: day(2026, 11, 28)}))
			return err
		},
	}
	for name, call := range calls {
		if err := call(); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("%s without a session: %v, want Unauthenticated", name, err)
		}
	}
	if _, err := c.TakeStep(ctx, signed("junk", validTake())); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("TakeStep with a bad token: %v", err)
	}
}

func TestHandlerValidates(t *testing.T) {
	c, tok := testClient(t)
	ctx := context.Background()
	takes := map[string]func(*stepv1.TakeStepRequest){
		"no request id":       func(r *stepv1.TakeStepRequest) { r.RequestId = "" },
		"request id not uuid": func(r *stepv1.TakeStepRequest) { r.RequestId = "abc" },
		"rhythm id not uuid":  func(r *stepv1.TakeStepRequest) { r.RhythmId = "abc" },
		"no date":             func(r *stepv1.TakeStepRequest) { r.LocalDate = nil },
		"February 30":         func(r *stepv1.TakeStepRequest) { r.LocalDate = day(2026, 2, 30) },
		"no size":             func(r *stepv1.TakeStepRequest) { r.Size = nil },
		"zero amount":         func(r *stepv1.TakeStepRequest) { r.Size = &stepv1.TakeStepRequest_Amount{Amount: 0} },
		"amount too big":      func(r *stepv1.TakeStepRequest) { r.Size = &stepv1.TakeStepRequest_Amount{Amount: 100001} },
		"unspecified size": func(r *stepv1.TakeStepRequest) {
			r.Size = &stepv1.TakeStepRequest_ChosenSize{ChosenSize: stepv1.StepSize_STEP_SIZE_UNSPECIFIED}
		},
		"unknown start":  func(r *stepv1.TakeStepRequest) { r.Start = 9 },
		"six picks":      func(r *stepv1.TakeStepRequest) { r.Picks = []string{"a", "b", "c", "d", "e", "f"} },
		"repeated picks": func(r *stepv1.TakeStepRequest) { r.Picks = []string{"a", "a"} },
		"long pick":      func(r *stepv1.TakeStepRequest) { r.Picks = []string{strings.Repeat("a", 25)} },
		"voice not uuid": func(r *stepv1.TakeStepRequest) { r.VoiceNoteId = "abc" },
	}
	for name, mutate := range takes {
		req := validTake()
		mutate(req)
		if _, err := c.TakeStep(ctx, signed(tok, req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("TakeStep %s: err = %v, want InvalidArgument", name, err)
		}
	}
	if _, err := c.RemoveStep(ctx, signed(tok, &stepv1.RemoveStepRequest{RequestId: rid, StepId: "abc"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("RemoveStep with a non-UUID: %v", err)
	}
	if _, err := c.UpdateStep(ctx, signed(tok, &stepv1.UpdateStepRequest{RequestId: rid, StepId: other})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("UpdateStep with no size: %v", err)
	}
	if _, err := c.TakeRestDay(ctx, signed(tok, &stepv1.TakeRestDayRequest{RequestId: rid, RhythmId: other})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("TakeRestDay with no date: %v", err)
	}
	if _, err := c.CancelRestDay(ctx, signed(tok, &stepv1.CancelRestDayRequest{RhythmId: other, LocalDate: day(2026, 11, 28)})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("CancelRestDay with no request id: %v", err)
	}
	list := func(mutate func(*stepv1.ListStepsRequest)) error {
		req := &stepv1.ListStepsRequest{RhythmId: other, StartDate: day(2026, 11, 1), EndDate: day(2026, 11, 28)}
		mutate(req)
		_, err := c.ListSteps(ctx, signed(tok, req))
		return err
	}
	for name, mutate := range map[string]func(*stepv1.ListStepsRequest){
		"start after end": func(r *stepv1.ListStepsRequest) { r.StartDate = day(2026, 11, 29) },
		"page size 201":   func(r *stepv1.ListStepsRequest) { r.PageSize = 201 },
		"bad user id":     func(r *stepv1.ListStepsRequest) { r.UserId = "abc" },
		"no end date":     func(r *stepv1.ListStepsRequest) { r.EndDate = nil },
	} {
		if err := list(mutate); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("ListSteps %s: %v, want InvalidArgument", name, err)
		}
	}
}
