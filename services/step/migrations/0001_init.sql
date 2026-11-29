-- step's own tables. The outbox and processed_events tables come from
-- pkg/outbox and pkg/events.

-- users mirrors identity's events: the time zone for "today".
CREATE TABLE users (
	id         uuid PRIMARY KEY,
	timezone   text NOT NULL DEFAULT '',
	deleted    boolean NOT NULL DEFAULT false,
	-- occurred_at of the newest event applied, so an older event that
	-- arrives late does not overwrite a newer one.
	updated_at timestamptz NOT NULL
);

-- rhythms mirrors what step needs of rhythm's events. removed and ended
-- stay on the row (it is not deleted), so a late TempoChanged still finds it.
CREATE TABLE rhythms (
	id         uuid PRIMARY KEY,
	-- momentum.rhythm.v1.RhythmKind: 1 personal, 2 shared.
	kind       smallint NOT NULL CHECK (kind IN (1, 2)),
	created_by uuid NOT NULL,
	created_at timestamptz NOT NULL,
	ended      boolean NOT NULL DEFAULT false,
	removed    boolean NOT NULL DEFAULT false
);

-- rhythm_tempos is the tempo history: a version starts at the occurred_at of
-- RhythmCreated or TempoChanged. tempo is momentum.rhythm.v1.Tempo, protobuf.
CREATE TABLE rhythm_tempos (
	rhythm_id uuid NOT NULL REFERENCES rhythms (id) ON DELETE CASCADE,
	from_at   timestamptz NOT NULL,
	tempo     bytea NOT NULL,
	PRIMARY KEY (rhythm_id, from_at)
);

-- members holds every membership, current and former. A personal rhythm has
-- one row: its owner.
CREATE TABLE members (
	rhythm_id   uuid NOT NULL REFERENCES rhythms (id) ON DELETE CASCADE,
	user_id     uuid NOT NULL,
	-- The person's first local day in the rhythm.
	first_day   date NOT NULL,
	joined_at   timestamptz NOT NULL,
	left_at     timestamptz,
	share_picks boolean NOT NULL DEFAULT false,
	share_voice boolean NOT NULL DEFAULT false,
	PRIMARY KEY (rhythm_id, user_id)
);

CREATE INDEX members_user_idx ON members (user_id);

-- links joins a personal rhythm to a shared rhythm, so one step counts in
-- both (phase 4a fills it from MemberJoined).
CREATE TABLE links (
	personal_rhythm_id uuid NOT NULL,
	shared_rhythm_id   uuid NOT NULL REFERENCES rhythms (id) ON DELETE CASCADE,
	user_id            uuid NOT NULL,
	PRIMARY KEY (personal_rhythm_id, shared_rhythm_id)
);

-- steps holds each step once. rhythm_id is the rhythm it was taken in; its
-- grading in every rhythm it counts in is in step_counts.
CREATE TABLE steps (
	id            uuid PRIMARY KEY,
	user_id       uuid NOT NULL,
	rhythm_id     uuid NOT NULL,
	local_date    date NOT NULL,
	taken_at      timestamptz NOT NULL,
	amount        double precision,
	-- momentum.step.v1.StepSize the person chose; 0 for a rhythm with a unit.
	chosen_size   smallint NOT NULL DEFAULT 0,
	-- momentum.step.v1.StartDifficulty.
	start         smallint NOT NULL DEFAULT 0,
	picks         text[] NOT NULL DEFAULT '{}',
	voice_note_id uuid
);

CREATE INDEX steps_user_day_idx ON steps (user_id, local_date);
CREATE INDEX steps_user_taken_idx ON steps (user_id, taken_at DESC, id DESC);

-- step_counts is how a step grades in one rhythm, at the moment it was
-- taken (a tempo change never regrades it). The day's gain is computed
-- from the steps and not stored, so it always matches momentumcalc.
CREATE TABLE step_counts (
	step_id   uuid NOT NULL REFERENCES steps (id) ON DELETE CASCADE,
	rhythm_id uuid NOT NULL,
	-- momentum.step.v1.StepSize.
	size      smallint NOT NULL,
	keeps     boolean NOT NULL,
	PRIMARY KEY (step_id, rhythm_id)
);

CREATE INDEX step_counts_rhythm_idx ON step_counts (rhythm_id);

-- rest_days holds the rest days taken with a tap.
CREATE TABLE rest_days (
	user_id    uuid NOT NULL,
	rhythm_id  uuid NOT NULL,
	local_date date NOT NULL,
	taken_at   timestamptz NOT NULL,
	PRIMARY KEY (user_id, rhythm_id, local_date)
);

-- requests makes write RPCs idempotent: a retry with the same request_id
-- (per caller) does the work once. result_id is the step a TakeStep made;
-- local_date answers a retried TakeRestDay.
CREATE TABLE requests (
	user_id    uuid NOT NULL,
	request_id uuid NOT NULL,
	rpc        text NOT NULL,
	target_id  uuid NOT NULL,
	result_id  uuid,
	local_date date,
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (user_id, request_id)
);
