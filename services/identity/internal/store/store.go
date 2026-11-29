// Package store is identity's Postgres storage: users, refresh-token
// families and request IDs. Every change that other services must hear
// about writes its event to the outbox in the same transaction.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/pkg/outbox"
)

var (
	// ErrNotFound means the user does not exist (for example, it was
	// deleted while its access token was still valid).
	ErrNotFound = errors.New("store: user not found")
	// ErrRequestReused means a request ID came back with a different
	// operation or different arguments.
	ErrRequestReused = errors.New("store: request_id was already used for a different request")
	// ErrInvalidRefresh means the refresh token is unknown, expired or
	// revoked.
	ErrInvalidRefresh = errors.New("store: invalid refresh token")
	// ErrRefreshReused means an already rotated refresh token came back;
	// its family is now revoked.
	ErrRefreshReused = errors.New("store: refresh token reused; session revoked")
)

// User is an account.
type User struct {
	ID        uuid.UUID
	Email     string
	Name      string
	AvatarURL string
	TimeZone  string
	CreatedAt time.Time
}

// Provider is how a person signs in.
type Provider string

const (
	// ProviderGoogle is Google sign-in; the subject is Google's "sub".
	ProviderGoogle Provider = "google"
	// ProviderDev is the dev-only test sign-in; the subject is the test
	// user's name.
	ProviderDev Provider = "dev"
)

func (p Provider) column() (string, error) {
	switch p {
	case ProviderGoogle:
		return "google_sub", nil
	case ProviderDev:
		return "dev_name", nil
	}
	return "", fmt.Errorf("store: unknown provider %q", p)
}

// Login is a verified identity from a sign-in provider.
type Login struct {
	Provider  Provider
	Subject   string
	Email     string
	Name      string
	AvatarURL string
}

// NewRefresh is a refresh token to store. Only its hash is kept.
type NewRefresh struct {
	Hash      []byte
	ExpiresAt time.Time
}

// SignInParams are the inputs of SignIn.
type SignInParams struct {
	RequestID uuid.UUID
	Login     Login
	// TimeZone is saved only when the account is new.
	TimeZone string
	Now      time.Time
	// Refresh starts a new token family for the session.
	Refresh NewRefresh
}

// SignInResult is the outcome of SignIn.
type SignInResult struct {
	User  User
	IsNew bool
}

// ProfileChange is the input of UpdateProfile. Nil fields stay unchanged.
type ProfileChange struct {
	RequestID uuid.UUID
	UserID    uuid.UUID
	Name      *string
	TimeZone  *string
	Now       time.Time
}

// Postgres is the store on identity's own database.
type Postgres struct {
	pool *pgxpool.Pool
}

// New returns a store on pool. The migrations must have run.
func New(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

const userColumns = "id, email, name, avatar_url, timezone, created_at"

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.TimeZone, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// claimed is a request row that was already there.
type claimed struct {
	userID *uuid.UUID
	isNew  bool
}

// claim records requestID for operation and fingerprint inside tx. It
// returns fresh=true the first time. A concurrent claim of the same ID
// waits for the first transaction, then sees its row. A row with another
// operation or fingerprint is ErrRequestReused.
func claim(ctx context.Context, tx pgx.Tx, requestID uuid.UUID, operation, fingerprint string, now time.Time) (bool, claimed, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO requests (request_id, operation, fingerprint, created_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT (request_id) DO NOTHING`,
		requestID, operation, fingerprint, now)
	if err != nil {
		return false, claimed{}, fmt.Errorf("store: claim request: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return true, claimed{}, nil
	}
	var op, fp string
	var c claimed
	if err := tx.QueryRow(ctx, `SELECT operation, fingerprint, user_id, is_new_user FROM requests WHERE request_id = $1`,
		requestID).Scan(&op, &fp, &c.userID, &c.isNew); err != nil {
		return false, claimed{}, fmt.Errorf("store: read request: %w", err)
	}
	if op != operation || fp != fingerprint {
		return false, claimed{}, ErrRequestReused
	}
	return false, c, nil
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

func insertRefresh(ctx context.Context, tx pgx.Tx, family, userID uuid.UUID, r NewRefresh, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO refresh_tokens (token_hash, family_id, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)`, r.Hash, family, userID, now, r.ExpiresAt)
	if err != nil {
		return fmt.Errorf("store: insert refresh token: %w", err)
	}
	return nil
}

// SignIn finds or creates the user for p.Login and starts a refresh-token
// family for the new session. A new user publishes UserCreated. A retry
// with the same request ID signs in the same user again and reports the
// same IsNew. For an existing Google user, a changed email or photo is
// saved and publishes UserUpdated.
func (s *Postgres) SignIn(ctx context.Context, p SignInParams) (SignInResult, error) {
	col, err := p.Login.Provider.column()
	if err != nil {
		return SignInResult{}, err
	}
	var res SignInResult
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		fresh, prev, err := claim(ctx, tx, p.RequestID, "sign_in", string(p.Login.Provider)+":"+p.Login.Subject, p.Now)
		if err != nil {
			return err
		}
		if !fresh && prev.userID != nil {
			u, err := scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", *prev.userID))
			if err != nil {
				return err
			}
			res = SignInResult{User: u, IsNew: prev.isNew}
		} else {
			res, err = findOrCreate(ctx, tx, col, p)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE requests SET user_id = $2, is_new_user = $3 WHERE request_id = $1",
				p.RequestID, res.User.ID, res.IsNew); err != nil {
				return fmt.Errorf("store: record request: %w", err)
			}
		}
		return insertRefresh(ctx, tx, uuid.New(), res.User.ID, p.Refresh, p.Now)
	})
	return res, err
}

func findOrCreate(ctx context.Context, tx pgx.Tx, col string, p SignInParams) (SignInResult, error) {
	l := p.Login
	u, err := scanUser(tx.QueryRow(ctx, `INSERT INTO users (id, `+col+`, email, name, avatar_url, timezone, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT DO NOTHING
		RETURNING `+userColumns,
		uuid.New(), l.Subject, l.Email, l.Name, l.AvatarURL, p.TimeZone, p.Now))
	if err == nil {
		ev := &identityv1.UserCreated{
			OccurredAt: ts(p.Now),
			UserId:     u.ID.String(),
			Name:       u.Name,
			AvatarUrl:  u.AvatarURL,
			Timezone:   u.TimeZone,
		}
		if err := outbox.Add(ctx, tx, ev); err != nil {
			return SignInResult{}, err
		}
		return SignInResult{User: u, IsNew: true}, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return SignInResult{}, fmt.Errorf("store: create user: %w", err)
	}
	// The user exists. ON CONFLICT waited for any concurrent creator, so
	// this read sees it.
	u, err = scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE "+col+" = $1 FOR UPDATE", l.Subject))
	if err != nil {
		return SignInResult{}, fmt.Errorf("store: find user: %w", err)
	}
	if l.Provider == ProviderGoogle && (u.Email != l.Email || u.AvatarURL != l.AvatarURL) {
		u.Email, u.AvatarURL = l.Email, l.AvatarURL
		if _, err := tx.Exec(ctx, "UPDATE users SET email = $2, avatar_url = $3, updated_at = $4 WHERE id = $1",
			u.ID, u.Email, u.AvatarURL, p.Now); err != nil {
			return SignInResult{}, fmt.Errorf("store: update user: %w", err)
		}
		if err := outbox.Add(ctx, tx, userUpdated(u, p.Now)); err != nil {
			return SignInResult{}, err
		}
	}
	return SignInResult{User: u}, nil
}

func userUpdated(u User, now time.Time) *identityv1.UserUpdated {
	return &identityv1.UserUpdated{
		OccurredAt: ts(now),
		UserId:     u.ID.String(),
		Name:       u.Name,
		AvatarUrl:  u.AvatarURL,
		Timezone:   u.TimeZone,
	}
}

// GetUser returns the user with id, or ErrNotFound.
func (s *Postgres) GetUser(ctx context.Context, id uuid.UUID) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", id))
}

// UpdateProfile applies c and publishes UserUpdated when something
// changed. A retry with the same request ID changes nothing and returns
// the current user.
func (s *Postgres) UpdateProfile(ctx context.Context, c ProfileChange) (User, error) {
	var u User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		fresh, _, err := claim(ctx, tx, c.RequestID, "update_profile", c.UserID.String(), c.Now)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE requests SET user_id = $2 WHERE request_id = $1", c.RequestID, c.UserID); err != nil {
			return fmt.Errorf("store: record request: %w", err)
		}
		u, err = scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1 FOR UPDATE", c.UserID))
		if err != nil || !fresh {
			return err
		}
		changed := false
		if c.Name != nil && *c.Name != u.Name {
			u.Name, changed = *c.Name, true
		}
		if c.TimeZone != nil && *c.TimeZone != u.TimeZone {
			u.TimeZone, changed = *c.TimeZone, true
		}
		if !changed {
			return nil
		}
		if _, err := tx.Exec(ctx, "UPDATE users SET name = $2, timezone = $3, updated_at = $4 WHERE id = $1",
			u.ID, u.Name, u.TimeZone, c.Now); err != nil {
			return fmt.Errorf("store: update profile: %w", err)
		}
		return outbox.Add(ctx, tx, userUpdated(u, c.Now))
	})
	return u, err
}

// DeleteUser deletes the user, its sessions and its request records, and
// publishes UserDeleted. It reports whether a user was deleted; deleting a
// user that is already gone (or retrying the same request ID) is not an
// error.
func (s *Postgres) DeleteUser(ctx context.Context, requestID, userID uuid.UUID, now time.Time) (bool, error) {
	deleted := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		fresh, _, err := claim(ctx, tx, requestID, "delete_account", userID.String(), now)
		if err != nil || !fresh {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", userID)
		if err != nil {
			return fmt.Errorf("store: delete user: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		deleted = true
		if _, err := tx.Exec(ctx, "DELETE FROM requests WHERE user_id = $1", userID); err != nil {
			return fmt.Errorf("store: delete requests: %w", err)
		}
		return outbox.Add(ctx, tx, &identityv1.UserDeleted{OccurredAt: ts(now), UserId: userID.String()})
	})
	return deleted, err
}

// Refresh trades the refresh token with hash oldHash for next, in the same
// family, and returns the session's user. See DecideRefresh for the rules.
// On reuse it revokes the family (and commits that) before returning
// ErrRefreshReused.
func (s *Postgres) Refresh(ctx context.Context, oldHash []byte, next NewRefresh, now time.Time, grace time.Duration) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var family, userID uuid.UUID
	var st RefreshState
	err = tx.QueryRow(ctx, `SELECT family_id, user_id, expires_at, rotated_at, revoked_at
		FROM refresh_tokens WHERE token_hash = $1 FOR UPDATE`, oldHash).
		Scan(&family, &userID, &st.ExpiresAt, &st.RotatedAt, &st.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrInvalidRefresh
	}
	if err != nil {
		return User{}, fmt.Errorf("store: read refresh token: %w", err)
	}

	switch DecideRefresh(st, now, grace) {
	case RefreshReject:
		return User{}, ErrInvalidRefresh
	case RefreshReuse:
		if _, err := tx.Exec(ctx, "UPDATE refresh_tokens SET revoked_at = $2 WHERE family_id = $1 AND revoked_at IS NULL",
			family, now); err != nil {
			return User{}, fmt.Errorf("store: revoke family: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return User{}, fmt.Errorf("store: commit revoke: %w", err)
		}
		return User{}, ErrRefreshReused
	case RefreshRotate:
		if _, err := tx.Exec(ctx, "UPDATE refresh_tokens SET rotated_at = $2 WHERE token_hash = $1", oldHash, now); err != nil {
			return User{}, fmt.Errorf("store: rotate: %w", err)
		}
	case RefreshSibling:
	}
	if err := insertRefresh(ctx, tx, family, userID, next, now); err != nil {
		return User{}, err
	}
	u, err := scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", userID))
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("store: commit: %w", err)
	}
	return u, nil
}

// RevokeFamily revokes the token family that the token with hash belongs
// to. An unknown token is not an error.
func (s *Postgres) RevokeFamily(ctx context.Context, hash []byte, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = $2
		WHERE family_id = (SELECT family_id FROM refresh_tokens WHERE token_hash = $1) AND revoked_at IS NULL`,
		hash, now)
	if err != nil {
		return fmt.Errorf("store: revoke: %w", err)
	}
	return nil
}
