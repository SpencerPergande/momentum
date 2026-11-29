package momentum

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	momentumv1 "github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1/momentumv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
)

// These tests run the real handler stack without a database: every case
// stops in the interceptors or in an RPC that does not touch the database.

func testClient(t *testing.T) (momentumv1connect.MomentumServiceClient, string) {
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
	return momentumv1connect.NewMomentumServiceClient(srv.Client(), srv.URL), tok
}

func signed[T any](tok string, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if tok != "" {
		req.Header().Set("Cookie", auth.AccessCookie+"="+tok)
	}
	return req
}

func TestEveryRPCNeedsASession(t *testing.T) {
	c, _ := testClient(t)
	ctx := context.Background()
	const id = "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d"
	_, err := c.GetMomentumMap(ctx, signed("", &momentumv1.GetMomentumMapRequest{}))
	check(t, "GetMomentumMap", err, connect.CodeUnauthenticated)
	_, err = c.GetRhythmDetail(ctx, signed("", &momentumv1.GetRhythmDetailRequest{RhythmId: id}))
	check(t, "GetRhythmDetail", err, connect.CodeUnauthenticated)
	_, err = c.GetGroupToday(ctx, signed("", &momentumv1.GetGroupTodayRequest{RhythmId: id}))
	check(t, "GetGroupToday", err, connect.CodeUnauthenticated)
	_, err = c.GetRecap(ctx, signed("", &momentumv1.GetRecapRequest{RhythmId: id}))
	check(t, "GetRecap", err, connect.CodeUnauthenticated)
}

func TestPhase4aRPCsAreUnimplemented(t *testing.T) {
	c, tok := testClient(t)
	ctx := context.Background()
	const id = "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d"
	_, err := c.GetGroupToday(ctx, signed(tok, &momentumv1.GetGroupTodayRequest{RhythmId: id}))
	check(t, "GetGroupToday", err, connect.CodeUnimplemented)
	_, err = c.GetRecap(ctx, signed(tok, &momentumv1.GetRecapRequest{RhythmId: id}))
	check(t, "GetRecap", err, connect.CodeUnimplemented)
}

func TestBadRhythmIDIsInvalid(t *testing.T) {
	c, tok := testClient(t)
	_, err := c.GetRhythmDetail(context.Background(), signed(tok, &momentumv1.GetRhythmDetailRequest{RhythmId: "nope"}))
	check(t, "GetRhythmDetail", err, connect.CodeInvalidArgument)
}

func check(t *testing.T, rpc string, err error, want connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != want {
		t.Fatalf("%s: err = %v, want code %v", rpc, err, want)
	}
}
