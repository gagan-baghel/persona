-- Orthogonal item review and hard-expiry clocks. due_at and someday_until keep their existing meanings;
-- lifecycle_state here is the review/observation state, not the todos FSM lifecycle column (which pairs with
-- close_reason and is untouched by this migration). Additive only: every new column is nullable or has a default, so an
-- older binary keeps reading and writing the table during a rolling upgrade.
ALTER TABLE todos ADD COLUMN review_at timestamptz NULL;
ALTER TABLE todos ADD COLUMN expires_at timestamptz NULL;
ALTER TABLE todos ADD COLUMN review_interval_sec integer NOT NULL DEFAULT 0 CHECK (review_interval_sec >= 0);
ALTER TABLE todos ADD COLUMN lifecycle_state text NOT NULL DEFAULT ''
  CHECK (lifecycle_state IN ('', 'active', 'needs_recheck', 'expired', 'recipient_invalid'));
ALTER TABLE todos ADD COLUMN last_reviewed_at timestamptz NULL;
ALTER TABLE todos ADD COLUMN review_count integer NOT NULL DEFAULT 0 CHECK (review_count >= 0);

-- Partial indexes back the sweep's predicates at the open-row subset. The review index is on review_at
-- NULLS FIRST over every open row: one index serves both the review_at IS NULL first-clock repair and the
-- review_at <= now due comparison (the old review_at IS NOT NULL predicate would have forced a seq scan for the
-- NULL branch every 60s). The sweep orders by the least of the two clocks.
CREATE INDEX todos_lifecycle_review_idx ON todos (review_at NULLS FIRST)
  WHERE done_at IS NULL;
CREATE INDEX todos_lifecycle_expires_idx ON todos (expires_at)
  WHERE done_at IS NULL AND expires_at IS NOT NULL;

-- Existing open rows get one first review. The updates are keyed on NULL, so rerunning the backfill never moves a
-- clock that the service has already claimed or renewed. Only question-to-do rows receive a hard-expiry estimate.
UPDATE todos SET review_at = now() + interval '24 hours'
  WHERE done_at IS NULL AND review_at IS NULL;
UPDATE todos SET expires_at = created_at + interval '14 days'
  WHERE done_at IS NULL AND id LIKE 'todo\_ask\_%' ESCAPE '\' AND expires_at IS NULL;

-- Reverse order rollback for operators (the migration framework applies forward files only; the db lifecycle test
-- exercises these statements on a scratch database):
-- DROP INDEX IF EXISTS todos_lifecycle_expires_idx;
-- DROP INDEX IF EXISTS todos_lifecycle_review_idx;
-- ALTER TABLE todos DROP COLUMN review_count, DROP COLUMN last_reviewed_at, DROP COLUMN lifecycle_state,
--   DROP COLUMN review_interval_sec, DROP COLUMN expires_at, DROP COLUMN review_at;
