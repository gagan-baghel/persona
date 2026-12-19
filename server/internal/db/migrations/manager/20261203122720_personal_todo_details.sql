ALTER TABLE pt_items
    ADD COLUMN section text NOT NULL DEFAULT '',
    ADD COLUMN checklist jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN handoffs jsonb NOT NULL DEFAULT '[]'::jsonb;

-- Keep operation receipts after they leave the five-entry display history. A pending receipt binds retries to the
-- original destination even if the main conversation changes after delivery but before the manager records it.
CREATE TABLE pt_handoff_receipts (
    todo_id text NOT NULL REFERENCES todos (id) ON DELETE CASCADE,
    op uuid NOT NULL,
    machine_id text NOT NULL,
    session_id text NOT NULL,
    kind text NOT NULL,
    title text NOT NULL,
    recorded_at timestamptz,
    PRIMARY KEY (todo_id, op)
);
