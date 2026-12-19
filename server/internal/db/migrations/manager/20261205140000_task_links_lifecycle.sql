-- Governed lifecycle state, provenance, confidence, and rejection tombstones on task_links (RFC #23350).
-- Expand-only: existing rows and N-1 binaries default to confirmed/manual with NULL rejected_at.
ALTER TABLE task_links
    ADD COLUMN state TEXT NOT NULL DEFAULT 'confirmed'
        CHECK (state IN ('suggested', 'confirmed', 'rejected')),
    ADD COLUMN source_kind TEXT NOT NULL DEFAULT 'manual'
        CHECK (source_kind IN ('manual', 'url', 'judge', 'forward', 'handoff', 'plan', 'binding')),
    ADD COLUMN confidence TEXT NOT NULL DEFAULT ''
        CHECK (confidence IN ('', 'high', 'medium', 'low')),
    ADD COLUMN rejected_at TIMESTAMPTZ NULL,
    ADD CONSTRAINT task_links_rejected_at_state_check
        CHECK ((state = 'rejected') = (rejected_at IS NOT NULL));

-- Partial indexes accelerate active Inbox-item associations and rejection tombstone lookups.
CREATE INDEX IF NOT EXISTS idx_task_links_inbox_active
    ON task_links ((meta_json->>'inbox_item_id'), task_id)
    WHERE jsonb_typeof(meta_json->'inbox_item_id') = 'string' AND state <> 'rejected';

CREATE INDEX IF NOT EXISTS idx_task_links_inbox_rejected
    ON task_links ((meta_json->>'inbox_item_id'), task_id)
    WHERE jsonb_typeof(meta_json->'inbox_item_id') = 'string' AND state = 'rejected';
