ALTER TABLE review_snapshot_unlocks
    ADD COLUMN IF NOT EXISTS invite_id text REFERENCES review_snapshot_invites(id) ON DELETE CASCADE;

CREATE INDEX IF NOT EXISTS review_snapshot_unlocks_invite_idx
    ON review_snapshot_unlocks (snapshot_id, invite_id)
    WHERE invite_id IS NOT NULL;
