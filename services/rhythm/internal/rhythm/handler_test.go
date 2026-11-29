package rhythm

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

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1/rhythmv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
)

// These tests run the real handler stack without a database: every case
// stops in the interceptors or in an RPC that does not touch the database.

func testClient(t *testing.T) (rhythmv1connect.RhythmServiceClient, string) {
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
	return rhythmv1connect.NewRhythmServiceClient(srv.Client(), srv.URL), tok
}

func signed[T any](tok string, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if tok != "" {
		req.Header().Set("Cookie", auth.AccessCookie+"="+tok)
	}
	return req
}

func validCreate() *rhythmv1.CreateRhythmRequest {
	return &rhythmv1.CreateRhythmRequest{
		RequestId: "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d",
		Name:      "Running",
		Icon:      "running",
		Kind:      personal,
		Tempo:     runningTempo(),
	}
}

func TestHandlerNeedsSession(t *testing.T) {
	c, _ := testClient(t)
	ctx := context.Background()
	if _, err := c.ListRhythms(ctx, signed("", &rhythmv1.ListRhythmsRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("ListRhythms without a session: %v", err)
	}
	if _, err := c.CreateRhythm(ctx, signed("junk", validCreate())); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("CreateRhythm with a bad token: %v", err)
	}
	// ResolveInvite is "Anyone": it gets past the session check.
	if _, err := c.ResolveInvite(ctx, signed("", &rhythmv1.ResolveInviteRequest{Code: "k7Qm2xPa"})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("anonymous ResolveInvite: %v, want Unimplemented", err)
	}
}

func TestHandlerValidates(t *testing.T) {
	c, tok := testClient(t)
	ctx := context.Background()
	cases := map[string]func(*rhythmv1.CreateRhythmRequest){
		"no request id":            func(r *rhythmv1.CreateRhythmRequest) { r.RequestId = "" },
		"empty name":               func(r *rhythmv1.CreateRhythmRequest) { r.Name = "" },
		"blank name":               func(r *rhythmv1.CreateRhythmRequest) { r.Name = "   " },
		"name too long":            func(r *rhythmv1.CreateRhythmRequest) { r.Name = strings.Repeat("a", 41) },
		"no kind":                  func(r *rhythmv1.CreateRhythmRequest) { r.Kind = 0 },
		"no tempo":                 func(r *rhythmv1.CreateRhythmRequest) { r.Tempo = nil },
		"sizes do not increase":    func(r *rhythmv1.CreateRhythmRequest) { r.Tempo.StrongAmount = 1 },
		"amounts without a unit":   func(r *rhythmv1.CreateRhythmRequest) { r.Tempo.Unit = "" },
		"no rest days":             func(r *rhythmv1.CreateRhythmRequest) { r.Tempo.RestDays = nil },
		"three rest days per week": func(r *rhythmv1.CreateRhythmRequest) { r.Tempo.RestDays.PerWeek = 3 },
		"six picks": func(r *rhythmv1.CreateRhythmRequest) {
			r.Tempo.Picks = append(r.Tempo.Picks, "Sixth")
		},
		"link on a personal rhythm": func(r *rhythmv1.CreateRhythmRequest) {
			r.LinkPersonalRhythmId = "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d"
		},
		"shared without keep rule": func(r *rhythmv1.CreateRhythmRequest) { r.Kind = shared },
	}
	for name, mutate := range cases {
		req := validCreate()
		mutate(req)
		if _, err := c.CreateRhythm(ctx, signed(tok, req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want InvalidArgument", name, err)
		}
	}
	if _, err := c.ListRhythms(ctx, signed(tok, &rhythmv1.ListRhythmsRequest{PageSize: 101})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("page size 101: %v", err)
	}
	if _, err := c.ListRhythms(ctx, signed(tok, &rhythmv1.ListRhythmsRequest{PageToken: "nope"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad page token: %v", err)
	}
	if _, err := c.GetRhythm(ctx, signed(tok, &rhythmv1.GetRhythmRequest{RhythmId: "abc"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("GetRhythm with a non-UUID: %v", err)
	}
}

func TestSharingRPCsAreUnimplemented(t *testing.T) {
	c, tok := testClient(t)
	ctx := context.Background()
	id := "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d"
	calls := map[string]func() error{
		"CreateInvite": func() error {
			_, err := c.CreateInvite(ctx, signed(tok, &rhythmv1.CreateInviteRequest{RequestId: id, RhythmId: id}))
			return err
		},
		"DisableInvite": func() error {
			_, err := c.DisableInvite(ctx, signed(tok, &rhythmv1.DisableInviteRequest{RequestId: id, Code: "k7Qm2xPa"}))
			return err
		},
		"JoinRhythm": func() error {
			_, err := c.JoinRhythm(ctx, signed(tok, &rhythmv1.JoinRhythmRequest{RequestId: id, InviteCode: "k7Qm2xPa", Sharing: &rhythmv1.Sharing{}}))
			return err
		},
		"LeaveRhythm": func() error {
			_, err := c.LeaveRhythm(ctx, signed(tok, &rhythmv1.LeaveRhythmRequest{RequestId: id, RhythmId: id}))
			return err
		},
		"TakeOverTempo": func() error {
			_, err := c.TakeOverTempo(ctx, signed(tok, &rhythmv1.TakeOverTempoRequest{RequestId: id, RhythmId: id}))
			return err
		},
		"EndRhythm": func() error {
			_, err := c.EndRhythm(ctx, signed(tok, &rhythmv1.EndRhythmRequest{RequestId: id, RhythmId: id}))
			return err
		},
	}
	for name, call := range calls {
		if err := call(); connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Errorf("%s: %v, want Unimplemented", name, err)
		}
	}
}
