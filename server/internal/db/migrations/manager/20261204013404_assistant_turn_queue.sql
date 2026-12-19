CREATE TABLE assistant_turn_queue (
    id uuid PRIMARY KEY,
    device_id text NOT NULL,
    digest text NOT NULL,
    target_key text NOT NULL,
    input jsonb,
    result jsonb,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'recording', 'done', 'failed', 'unknown')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX assistant_turn_queue_ready ON assistant_turn_queue (created_at)
    WHERE state IN ('queued', 'recording');

CREATE INDEX assistant_turn_queue_order ON assistant_turn_queue (target_key, created_at, id)
    WHERE state IN ('queued', 'running') AND result IS NULL AND target_key <> '';
