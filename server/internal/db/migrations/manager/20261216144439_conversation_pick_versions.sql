-- One current choice per public conversation, including before adoption and after
-- a reset removes the original pick. No row means no proof of ownership.
CREATE TABLE conversation_pick_versions (
    machine_id text NOT NULL,
    session_id text NOT NULL,
    revision bigint NOT NULL DEFAULT 0,
    operation_id text NOT NULL DEFAULT '',
    switch_level text NOT NULL DEFAULT '' CHECK (switch_level IN ('', 'live', 'resume', 'handoff')),
    segment_id text NOT NULL DEFAULT '',
    epoch bigint NOT NULL DEFAULT 1,
    PRIMARY KEY (machine_id, session_id)
);

-- A return can wait for preparation across a restart. Older operations have no guard.
ALTER TABLE conversation_switches ADD COLUMN IF NOT EXISTS expected_pick_revision bigint;
