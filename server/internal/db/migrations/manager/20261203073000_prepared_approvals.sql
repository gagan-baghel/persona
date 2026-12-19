-- Durable descriptors and execution state for manager-owned prepared approval cards (#21461).
CREATE TABLE prepared_approvals (
    interaction_id    TEXT PRIMARY KEY,
    created_at        TIMESTAMPTZ NOT NULL,
    expires_at        TIMESTAMPTZ NOT NULL,
    family            TEXT NOT NULL CHECK (length(family) BETWEEN 1 AND 128),
    tool_name         TEXT NOT NULL CHECK (length(tool_name) BETWEEN 1 AND 128),
    machine_id        TEXT NOT NULL DEFAULT '',
    session_id        TEXT NOT NULL DEFAULT '',
    idempotency_token TEXT NOT NULL UNIQUE CHECK (length(idempotency_token) BETWEEN 1 AND 256),
    state             TEXT NOT NULL CHECK (state IN ('pending', 'executing', 'completed', 'denied', 'cancelled', 'expired', 'failed')),
    envelope          JSONB NOT NULL CHECK (jsonb_typeof(envelope) = 'object'),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX prepared_approvals_pending ON prepared_approvals (expires_at) WHERE state = 'pending';
CREATE INDEX prepared_approvals_executing ON prepared_approvals (updated_at) WHERE state = 'executing';
