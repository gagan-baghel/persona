-- PR 2 additions to hub-owned snapshot reviews: quote anchor fields, invite attribution & links, and comment digest tracking.
ALTER TABLE review_comments
    ADD COLUMN IF NOT EXISTS quote_text text NOT NULL DEFAULT '' CHECK (octet_length(quote_text) <= 4096),
    ADD COLUMN IF NOT EXISTS quote_prefix text NOT NULL DEFAULT '' CHECK (octet_length(quote_prefix) <= 1024),
    ADD COLUMN IF NOT EXISTS quote_suffix text NOT NULL DEFAULT '' CHECK (octet_length(quote_suffix) <= 1024),
    ADD COLUMN IF NOT EXISTS quote_start integer,
    ADD COLUMN IF NOT EXISTS quote_end integer,
    ADD COLUMN IF NOT EXISTS invite_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS invite_label text NOT NULL DEFAULT '' CHECK (length(invite_label) <= 40),
    ADD COLUMN IF NOT EXISTS digested_at timestamptz;

CREATE INDEX IF NOT EXISTS review_comments_undigested
    ON review_comments (snapshot_id, created_at ASC, id ASC)
    WHERE digested_at IS NULL;

CREATE TABLE IF NOT EXISTS review_snapshot_invites (
    id text PRIMARY KEY,
    snapshot_id text NOT NULL REFERENCES review_snapshots(id) ON DELETE CASCADE,
    reviewer_label text NOT NULL CHECK (length(reviewer_label) BETWEEN 1 AND 40),
    bypass_passcode boolean NOT NULL DEFAULT true,
    expires_at timestamptz,
    revoked_at timestamptz,
    last_used_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS review_snapshot_invites_snapshot
    ON review_snapshot_invites (snapshot_id, created_at DESC, id DESC);
