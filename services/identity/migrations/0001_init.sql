-- Users. A user signs in with Google (google_sub) or, in dev only, as a
-- named test user (dev_name).
CREATE TABLE users (
	id         uuid PRIMARY KEY,
	google_sub text UNIQUE,
	dev_name   text UNIQUE,
	email      text NOT NULL,
	name       text NOT NULL,
	avatar_url text NOT NULL DEFAULT '',
	timezone   text NOT NULL,
	created_at timestamptz NOT NULL,
	updated_at timestamptz NOT NULL,
	CONSTRAINT users_has_login CHECK (google_sub IS NOT NULL OR dev_name IS NOT NULL)
);

-- Refresh tokens. Only the SHA-256 hash of each token is stored. A sign-in
-- starts a family; each RefreshSession rotates the token within its family.
-- Presenting an already rotated token (after a short grace period) revokes
-- the whole family.
CREATE TABLE refresh_tokens (
	token_hash bytea PRIMARY KEY,
	family_id  uuid NOT NULL,
	user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	created_at timestamptz NOT NULL,
	expires_at timestamptz NOT NULL,
	rotated_at timestamptz,
	revoked_at timestamptz
);

CREATE INDEX refresh_tokens_family_idx ON refresh_tokens (family_id);
CREATE INDEX refresh_tokens_user_idx ON refresh_tokens (user_id);

-- Client request IDs of write RPCs, so a retry does the work once.
CREATE TABLE requests (
	request_id  uuid PRIMARY KEY,
	operation   text NOT NULL,
	fingerprint text NOT NULL,
	user_id     uuid,
	is_new_user boolean NOT NULL DEFAULT false,
	created_at  timestamptz NOT NULL
);

CREATE INDEX requests_user_idx ON requests (user_id);
