-- rhythm's own tables. The outbox and processed_events tables come from
-- pkg/outbox and pkg/events.

-- users mirrors identity's UserCreated, UserUpdated and UserDeleted events:
-- names and photos for members, the time zone for "today".
CREATE TABLE users (
	id         uuid PRIMARY KEY,
	name       text NOT NULL DEFAULT '',
	avatar_url text NOT NULL DEFAULT '',
	timezone   text NOT NULL DEFAULT '',
	deleted    boolean NOT NULL DEFAULT false,
	-- occurred_at of the newest event applied, so an older event that
	-- arrives late does not overwrite a newer one.
	updated_at timestamptz NOT NULL
);

CREATE TABLE rhythms (
	id          uuid PRIMARY KEY,
	-- momentum.rhythm.v1.RhythmKind: 1 personal, 2 shared.
	kind        smallint NOT NULL CHECK (kind IN (1, 2)),
	name        text NOT NULL,
	icon        text NOT NULL,
	created_by  uuid NOT NULL,
	created_at  timestamptz NOT NULL,
	-- momentum.rhythm.v1.Tempo, protobuf binary.
	tempo       bytea NOT NULL,
	-- momentum.rhythm.v1.RhythmState: 1 active, 2 ended.
	state       smallint NOT NULL DEFAULT 1 CHECK (state IN (1, 2)),
	ended_on    date,
	-- Tempo owner of a shared rhythm (NULL for personal rhythms).
	-- owner_state is momentum.rhythm.v1.TempoOwnerState.
	starter_user_id          uuid,
	owner_state              smallint,
	previous_starter_user_id uuid,
	owner_changed_at         timestamptz
);

-- members holds every membership, current and former. A personal rhythm has
-- exactly one row: its owner.
CREATE TABLE members (
	rhythm_id   uuid NOT NULL REFERENCES rhythms (id) ON DELETE CASCADE,
	user_id     uuid NOT NULL,
	-- momentum.rhythm.v1.MemberRole.
	role        smallint NOT NULL,
	joined_at   timestamptz NOT NULL,
	left_at     timestamptz,
	share_picks boolean NOT NULL DEFAULT false,
	share_voice boolean NOT NULL DEFAULT false,
	PRIMARY KEY (rhythm_id, user_id)
);

CREATE INDEX members_user_idx ON members (user_id) WHERE left_at IS NULL;

-- links joins one person's personal rhythm to a shared rhythm, so one step
-- counts in both.
CREATE TABLE links (
	personal_rhythm_id uuid NOT NULL REFERENCES rhythms (id) ON DELETE CASCADE,
	shared_rhythm_id   uuid NOT NULL REFERENCES rhythms (id) ON DELETE CASCADE,
	user_id            uuid NOT NULL,
	created_at         timestamptz NOT NULL,
	PRIMARY KEY (personal_rhythm_id, shared_rhythm_id)
);

CREATE INDEX links_user_idx ON links (user_id);
CREATE INDEX links_shared_idx ON links (shared_rhythm_id);

-- requests makes write RPCs idempotent: a retry with the same request_id
-- (per caller) does the work once.
CREATE TABLE requests (
	user_id    uuid NOT NULL,
	request_id uuid NOT NULL,
	rpc        text NOT NULL,
	rhythm_id  uuid NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (user_id, request_id)
);
