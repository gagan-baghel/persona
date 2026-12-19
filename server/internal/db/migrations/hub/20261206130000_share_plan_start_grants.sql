-- One-time, short-lived plan-card Start grants issued by the center hub when an
-- enrolled owner device personally taps Start on a task plan card (Step 2).
CREATE TABLE IF NOT EXISTS share_plan_start_grants (
    token_hash text PRIMARY KEY,
    manager_id text NOT NULL,
    plan_id text NOT NULL,
    task_index integer NOT NULL CHECK (task_index >= 0),
    todo_id text NOT NULL,
    issuer text NOT NULL,
    credential_id text NOT NULL,
    owner_subject uuid NOT NULL,
    binding_revision bigint NOT NULL,
    admission_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    consumed_machine_id text,
    UNIQUE (manager_id, plan_id, task_index, todo_id)
);

CREATE INDEX IF NOT EXISTS share_plan_start_grants_expires_idx
    ON share_plan_start_grants (expires_at);
