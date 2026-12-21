-- Checkpoint worktree fork candidates (Labs: workspace_checkpoint_rewind): one row per forked candidate relating its
-- source session and turn to the candidate session, managed worktree path and branch, optional parent to-do and
-- closed lifecycle state. The record document keeps the candidate whole; the key columns make lookups and sibling
-- cleanup deterministic across Manager restarts. New table only: no existing column changes.
CREATE TABLE IF NOT EXISTS checkpoint_forks (
    id                   text PRIMARY KEY CHECK (id <> '' AND octet_length(id) <= 200),
    machine_id           text NOT NULL CHECK (machine_id <> '' AND octet_length(machine_id) <= 200),
    source_session_id    text NOT NULL CHECK (source_session_id <> '' AND octet_length(source_session_id) <= 512),
    source_turn          bigint NOT NULL CHECK (source_turn > 0),
    candidate_session_id text NOT NULL CHECK (candidate_session_id <> '' AND octet_length(candidate_session_id) <= 512),
    state                text NOT NULL CHECK (state IN ('active', 'adopted', 'discarded')),
    parent_todo_id       text NOT NULL DEFAULT '',
    idempotency_key      text NOT NULL DEFAULT '',
    record               jsonb NOT NULL, -- opaque: the manager's versioned CheckpointFork document; validated by the manager, the database keeps it as one object
    revision             bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_at           timestamptz NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS checkpoint_forks_candidate ON checkpoint_forks (machine_id, candidate_session_id);
CREATE UNIQUE INDEX IF NOT EXISTS checkpoint_forks_idempotency ON checkpoint_forks (machine_id, idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS checkpoint_forks_source ON checkpoint_forks (machine_id, source_session_id, source_turn);
