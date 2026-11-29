-- A tempo version is ordered by (from_at, seq): seq is the JetStream sequence
-- of its event, so two versions with the same instant (frozen dev clock) never
-- overwrite each other and the later event wins.
ALTER TABLE rhythm_tempos ADD COLUMN seq bigint NOT NULL DEFAULT 0;
ALTER TABLE rhythm_tempos DROP CONSTRAINT rhythm_tempos_pkey;
ALTER TABLE rhythm_tempos ADD PRIMARY KEY (rhythm_id, from_at, seq);
