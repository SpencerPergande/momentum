-- momentum's own tables. The outbox and processed_events tables come from
-- pkg/outbox and pkg/events. Everything here is built from events.

-- users: the time zone for "today" and day close.
CREATE TABLE users (
	id         uuid PRIMARY KEY,
	timezone   text NOT NULL DEFAULT '',
	deleted    boolean NOT NULL DEFAULT false,
	updated_at timestamptz NOT NULL
);

-- rhythms is filled by RhythmCreated, RhythmRemoved and RhythmEnded, which
-- can arrive in any order. kind 0 means only a tombstone has arrived so far.
CREATE TABLE rhythms (
	id         uuid PRIMARY KEY,
	-- momentum.rhythm.v1.RhythmKind.
	kind       smallint NOT NULL DEFAULT 0,
	created_by uuid,
	created_at timestamptz,
	removed    boolean NOT NULL DEFAULT false,
	-- The rhythm's last local day, once it ended.
	ended_on   date
);

-- tempo_versions is the tempo history (momentumcalc.History): one row per
-- RhythmCreated or TempoChanged. tempo is momentum.rhythm.v1.Tempo.
CREATE TABLE tempo_versions (
	event_id  uuid PRIMARY KEY,
	rhythm_id uuid NOT NULL,
	from_at   timestamptz NOT NULL,
	tempo     bytea NOT NULL
);
CREATE INDEX tempo_versions_rhythm_idx ON tempo_versions (rhythm_id, from_at);

-- members: who is in which rhythm. joined_at gives the first local day.
CREATE TABLE members (
	rhythm_id uuid NOT NULL,
	user_id   uuid NOT NULL,
	joined_at timestamptz NOT NULL,
	left_at   timestamptz,
	PRIMARY KEY (rhythm_id, user_id)
);
CREATE INDEX members_user_idx ON members (user_id) WHERE left_at IS NULL;

-- steps holds one row per step, kept after StepRemoved as a tombstone so a
-- StepTaken that arrives late does not bring the step back.
CREATE TABLE steps (
	step_id    uuid PRIMARY KEY,
	user_id    uuid NOT NULL,
	removed    boolean NOT NULL DEFAULT false,
	-- occurred_at of the newest StepTaken or StepUpdated applied.
	updated_at timestamptz NOT NULL,
	-- occurred_at of StepTaken, when it has arrived.
	taken_at   timestamptz
);

-- step_counts is how a step counts in each rhythm.
CREATE TABLE step_counts (
	step_id    uuid NOT NULL REFERENCES steps (step_id) ON DELETE CASCADE,
	rhythm_id  uuid NOT NULL,
	user_id    uuid NOT NULL,
	local_date date NOT NULL,
	amount     double precision,
	-- momentum.step.v1.StepSize.
	size       smallint NOT NULL,
	PRIMARY KEY (step_id, rhythm_id)
);
CREATE INDEX step_counts_day_idx ON step_counts (user_id, rhythm_id, local_date);

-- rest_days holds tapped rest days. active turns false on RestDayCancelled;
-- the newest event wins.
CREATE TABLE rest_days (
	user_id    uuid NOT NULL,
	rhythm_id  uuid NOT NULL,
	local_date date NOT NULL,
	active     boolean NOT NULL,
	updated_at timestamptz NOT NULL,
	PRIMARY KEY (user_id, rhythm_id, local_date)
);

-- closed_days is the final state of each closed local day. A row never
-- changes.
CREATE TABLE closed_days (
	user_id      uuid NOT NULL,
	rhythm_id    uuid NOT NULL,
	local_date   date NOT NULL,
	-- momentum.momentum.v1.DayOutcome.
	outcome      smallint NOT NULL,
	momentum     double precision NOT NULL,
	gain         double precision NOT NULL,
	chain        integer NOT NULL,
	streak       integer NOT NULL,
	days_off     integer NOT NULL,
	day_amount   double precision NOT NULL,
	-- momentum.step.v1.StepSize, 0 with no step.
	largest_size smallint NOT NULL,
	closed_at    timestamptz NOT NULL,
	PRIMARY KEY (user_id, rhythm_id, local_date)
);
