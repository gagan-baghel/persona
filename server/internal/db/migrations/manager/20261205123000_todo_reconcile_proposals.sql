-- Durable, owner-visible reconciliation proposals. Evidence identity is scoped to one todo so a dismissed or
-- confirmed fingerprint can never be applied again by a later sweep, including after reopen. Additive only;
-- todos.close_reason and its CHECK constraint are deliberately untouched.
CREATE TABLE todo_reconcile_proposals (
    id text PRIMARY KEY CHECK (id <> ''),
    todo_id text NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
    evidence_fingerprint text NOT NULL CHECK (evidence_fingerprint ~ '^[0-9a-f]{64}$'),
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    state text NOT NULL DEFAULT 'proposed' CHECK (state IN ('proposed', 'dismissed', 'confirmed')),
    created_at timestamptz NOT NULL,
    decided_at timestamptz,
    UNIQUE (todo_id, evidence_fingerprint),
    CHECK ((state = 'proposed' AND decided_at IS NULL) OR
           (state IN ('dismissed', 'confirmed') AND decided_at IS NOT NULL))
);

CREATE INDEX todo_reconcile_proposals_todo_proposed_idx
    ON todo_reconcile_proposals (todo_id, created_at, id)
    WHERE state = 'proposed';

-- Manual rollback for a scratch database (the migration runner is forward-only):
-- DROP TABLE todo_reconcile_proposals;
