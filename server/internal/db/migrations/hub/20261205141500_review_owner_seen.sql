-- Track when the owner last viewed external review comments on a snapshot for unread counts.
ALTER TABLE review_snapshots
    ADD COLUMN IF NOT EXISTS owner_seen_at timestamptz;
