-- Ordering by stream sequence (events.Seq), and the first day stored once.

ALTER TABLE tempo_versions ADD COLUMN seq bigint NOT NULL DEFAULT 0;
ALTER TABLE steps ADD COLUMN seq bigint NOT NULL DEFAULT -1;
ALTER TABLE rest_days ADD COLUMN seq bigint NOT NULL DEFAULT -1;

-- first_day is the local date of the joining event in the user's zone at
-- that moment. Rows made before this column take the UTC date.
ALTER TABLE members ADD COLUMN first_day date;
UPDATE members SET first_day = (joined_at AT TIME ZONE 'UTC')::date;
ALTER TABLE members ALTER COLUMN first_day SET NOT NULL;
