package identity

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/SpencerPergande/momentum/gen/go/momentum/dev/v1/devv1connect"
	"github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1/identityv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/services/identity/internal/store"
)

// fakeStore is an in-memory Store. It follows the same rules as
// store.Postgres closely enough for handler tests; the integration tests
// cover the real one.
type fakeStore struct {
	mu       sync.Mutex
	users    map[uuid.UUID]store.User
	logins   map[string]uuid.UUID // provider:subject -> user
	requests map[uuid.UUID]store.SignInResult
	tokens   map[string]*fakeToken
	events   []string
}

type fakeToken struct {
	family uuid.UUID
	user   uuid.UUID
	state  store.RefreshState
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		users:    map[uuid.UUID]store.User{},
		logins:   map[string]uuid.UUID{},
		requests: map[uuid.UUID]store.SignInResult{},
		tokens:   map[string]*fakeToken{},
	}
}

func (f *fakeStore) SignIn(_ context.Context, p store.SignInParams) (store.SignInResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	res, ok := f.requests[p.RequestID]
	if !ok {
		key := string(p.Login.Provider) + ":" + p.Login.Subject
		if id, found := f.logins[key]; found {
			res = store.SignInResult{User: f.users[id]}
		} else {
			u := store.User{ID: uuid.New(), Email: p.Login.Email, Name: p.Login.Name, AvatarURL: p.Login.AvatarURL, TimeZone: p.TimeZone, CreatedAt: p.Now}
			f.users[u.ID], f.logins[key] = u, u.ID
			f.events = append(f.events, "UserCreated")
			res = store.SignInResult{User: u, IsNew: true}
		}
		f.requests[p.RequestID] = res
	}
	f.tokens[string(p.Refresh.Hash)] = &fakeToken{family: uuid.New(), user: res.User.ID, state: store.RefreshState{ExpiresAt: p.Refresh.ExpiresAt}}
	return res, nil
}

func (f *fakeStore) GetUser(_ context.Context, id uuid.UUID) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) UpdateProfile(_ context.Context, c store.ProfileChange) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[c.UserID]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	if c.Name != nil {
		u.Name = *c.Name
	}
	if c.TimeZone != nil {
		u.TimeZone = *c.TimeZone
	}
	f.users[u.ID] = u
	f.events = append(f.events, "UserUpdated")
	return u, nil
}

func (f *fakeStore) DeleteUser(_ context.Context, _, userID uuid.UUID, _ time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[userID]; !ok {
		return false, nil
	}
	delete(f.users, userID)
	for k, id := range f.logins {
		if id == userID {
			delete(f.logins, k)
		}
	}
	for k, t := range f.tokens {
		if t.user == userID {
			delete(f.tokens, k)
		}
	}
	f.events = append(f.events, "UserDeleted")
	return true, nil
}

func (f *fakeStore) Refresh(_ context.Context, oldHash []byte, next store.NewRefresh, now time.Time, grace time.Duration) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tokens[string(oldHash)]
	if !ok {
		return store.User{}, store.ErrInvalidRefresh
	}
	switch store.DecideRefresh(t.state, now, grace) {
	case store.RefreshReject:
		return store.User{}, store.ErrInvalidRefresh
	case store.RefreshReuse:
		f.revoke(t.family, now)
		return store.User{}, store.ErrRefreshReused
	case store.RefreshRotate:
		t.state.RotatedAt = &now
	}
	f.tokens[string(next.Hash)] = &fakeToken{family: t.family, user: t.user, state: store.RefreshState{ExpiresAt: next.ExpiresAt}}
	u, ok := f.users[t.user]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) revoke(family uuid.UUID, now time.Time) {
	for _, t := range f.tokens {
		if t.family == family && t.state.RevokedAt == nil {
			t.state.RevokedAt = &now
		}
	}
}

func (f *fakeStore) RevokeFamily(_ context.Context, hash []byte, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tokens[string(hash)]; ok {
		f.revoke(t.family, now)
	}
	return nil
}

func (f *fakeStore) eventNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.events...)
}

// fakeKV is the part of jetstream.KeyValue that devmode's clock helpers
// use.
type fakeKV struct {
	jetstream.KeyValue
	mu   sync.Mutex
	vals map[string][]byte
}

type fakeEntry struct {
	jetstream.KeyValueEntry
	val []byte
}

func (e fakeEntry) Value() []byte                   { return e.val }
func (e fakeEntry) Operation() jetstream.KeyValueOp { return jetstream.KeyValuePut }

func (k *fakeKV) Get(_ context.Context, key string) (jetstream.KeyValueEntry, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.vals[key]
	if !ok {
		return nil, jetstream.ErrKeyNotFound
	}
	return fakeEntry{val: v}, nil
}

func (k *fakeKV) Put(_ context.Context, key string, value []byte) (uint64, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.vals == nil {
		k.vals = map[string][]byte{}
	}
	k.vals[key] = value
	return uint64(len(k.vals)), nil
}

// env is a running test server with a fake store and fake clock.
type env struct {
	store    *fakeStore
	clock    *clock.Fake
	svc      *Service
	kv       *fakeKV
	url      string
	pub      ed25519.PublicKey
	http     *http.Client
	jar      *cookiejar.Jar
	identity identityv1connect.IdentityServiceClient
	devAuth  devv1connect.DevAuthServiceClient
	clockSvc devv1connect.ClockServiceClient
}

var testStart = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func newEnv(t *testing.T) *env {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{store: newFakeStore(), clock: clock.NewFake(testStart), kv: &fakeKV{}, pub: pub}
	e.svc = &Service{
		Store:   e.store,
		Signer:  auth.NewSigner(priv, e.clock),
		Clock:   e.clock,
		Cookies: auth.Cookies{Secure: false},
	}
	anyone := append(append([]string(nil), AnyoneProcedures...),
		devv1connect.DevAuthServiceDevSignInProcedure, "/"+devv1connect.ClockServiceName+"/")
	opts := connect.WithInterceptors(auth.NewInterceptor(auth.NewVerifier(pub, e.clock), anyone...), ValidationInterceptor{})
	mux := http.NewServeMux()
	mux.Handle(identityv1connect.NewIdentityServiceHandler(e.svc, opts))
	mux.Handle(devv1connect.NewDevAuthServiceHandler(DevAuth{Service: e.svc}, opts))
	mux.Handle(devv1connect.NewClockServiceHandler(&Clock{KV: e.kv, Real: e.clock}, opts))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e.jar, _ = cookiejar.New(nil)
	e.http = &http.Client{Jar: e.jar}
	e.url = srv.URL
	e.identity = identityv1connect.NewIdentityServiceClient(e.http, srv.URL)
	e.devAuth = devv1connect.NewDevAuthServiceClient(e.http, srv.URL)
	e.clockSvc = devv1connect.NewClockServiceClient(e.http, srv.URL)
	return e
}
