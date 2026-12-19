-- Review Center foundation: persisted section labels, owner replies, resolution lifecycle,
-- comment activity/fix ledger events, and snapshot revision lineage.
ALTER TABLE review_snapshots
    ADD COLUMN IF NOT EXISTS supersedes_snapshot_id text REFERENCES review_snapshots(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS review_snapshots_supersedes
    ON review_snapshots (supersedes_snapshot_id)
    WHERE supersedes_snapshot_id IS NOT NULL;

ALTER TABLE review_comments
    ALTER COLUMN reviewer_id DROP NOT NULL;

ALTER TABLE review_comments
    ADD COLUMN IF NOT EXISTS author_role text NOT NULL DEFAULT 'reviewer' CHECK (author_role IN ('reviewer', 'owner')),
    ADD COLUMN IF NOT EXISTS visibility text NOT NULL DEFAULT 'public' CHECK (visibility IN ('public', 'internal')),
    ADD COLUMN IF NOT EXISTS section_label text NOT NULL DEFAULT '' CHECK (length(section_label) <= 256),
    ADD COLUMN IF NOT EXISTS resolution_status text NOT NULL DEFAULT 'open' CHECK (resolution_status IN ('open', 'in_progress', 'resolved', 'wontfix')),
    ADD COLUMN IF NOT EXISTS resolution_note text NOT NULL DEFAULT '' CHECK (length(resolution_note) <= 4000),
    ADD COLUMN IF NOT EXISTS resolved_by text NOT NULL DEFAULT '' CHECK (length(resolved_by) <= 80),
    ADD COLUMN IF NOT EXISTS resolved_at timestamptz,
    ADD COLUMN IF NOT EXISTS resolved_in_snapshot_id text REFERENCES review_snapshots(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();

CREATE INDEX IF NOT EXISTS review_comments_resolution_lookup
    ON review_comments (snapshot_id, resolution_status, created_at ASC)
    WHERE parent_id IS NULL AND author_role = 'reviewer';

CREATE TABLE IF NOT EXISTS review_comment_events (
    id text PRIMARY KEY,
    snapshot_id text NOT NULL REFERENCES review_snapshots(id) ON DELETE CASCADE,
    comment_id text NOT NULL,
    actor_role text NOT NULL CHECK (actor_role IN ('owner', 'reviewer', 'assistant', 'system')),
    actor_name text NOT NULL DEFAULT '' CHECK (length(actor_name) <= 80),
    event_kind text NOT NULL CHECK (event_kind IN ('status_change', 'resolution_note', 'linked_snapshot', 'handoff_session', 'reply')),
    from_status text NOT NULL DEFAULT '',
    to_status text NOT NULL DEFAULT '',
    note text NOT NULL DEFAULT '' CHECK (length(note) <= 4000),
    ref_snapshot_id text REFERENCES review_snapshots(id) ON DELETE SET NULL,
    ref_session_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (snapshot_id, comment_id) REFERENCES review_comments(snapshot_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS review_comment_events_snapshot_order
    ON review_comment_events (snapshot_id, comment_id, created_at ASC, id ASC);
