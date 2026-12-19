CREATE TABLE todo_freshness_signals (
    todo_id text NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
    source_kind text NOT NULL CHECK (source_kind IN ('pr_status', 'external_run', 'blocker_resolved', 'machine_online')),
    source_ref text NOT NULL CHECK (source_ref <> ''),
    fingerprint text NOT NULL CHECK (fingerprint <> ''),
    summary text NOT NULL,
    observed_at timestamptz NOT NULL,
    material_changed_at timestamptz NOT NULL,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(payload) = 'object'),
    UNIQUE (todo_id, source_kind, source_ref)
);

CREATE INDEX todo_freshness_signals_latest
    ON todo_freshness_signals (todo_id, material_changed_at DESC, observed_at DESC, source_kind, source_ref);
