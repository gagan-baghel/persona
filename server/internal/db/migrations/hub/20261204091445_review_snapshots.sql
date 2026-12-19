-- Hub-owned static snapshot external document reviews, frozen assets, anonymous reviewer identities, and threaded comments.
CREATE TABLE IF NOT EXISTS review_snapshots (
    id text PRIMARY KEY,
    token_hash text NOT NULL UNIQUE CHECK (length(token_hash) = 64),
    token_preview text NOT NULL DEFAULT '' CHECK (length(token_preview) <= 32),
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    markdown text NOT NULL CHECK (octet_length(markdown) <= 4194304),
    source_machine text NOT NULL DEFAULT '',
    source_session text NOT NULL DEFAULT '',
    source_item_id text NOT NULL DEFAULT '',
    owner_credential_id text NOT NULL DEFAULT '',
    passcode_hash text NOT NULL DEFAULT '',
    passcode_version integer NOT NULL DEFAULT 0 CHECK (passcode_version >= 0),
    locked boolean NOT NULL DEFAULT false,
    expires_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS review_snapshots_created ON review_snapshots (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS review_snapshots_source ON review_snapshots (source_machine, source_session, created_at DESC)
    WHERE source_machine <> '' OR source_session <> '';

CREATE TABLE IF NOT EXISTS review_snapshot_assets (
    id text NOT NULL,
    snapshot_id text NOT NULL REFERENCES review_snapshots(id) ON DELETE CASCADE,
    original_ref text NOT NULL,
    filename text NOT NULL DEFAULT '',
    mime_type text NOT NULL CHECK (mime_type IN ('image/png','image/jpeg','image/gif','image/webp','image/svg+xml')),
    size_bytes integer NOT NULL CHECK (size_bytes >= 0 AND size_bytes <= 8388608),
    sha256 text NOT NULL CHECK (length(sha256) = 64),
    data bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_id, id)
);

CREATE TABLE IF NOT EXISTS review_reviewer_identities (
    id text PRIMARY KEY,
    cookie_hash text NOT NULL UNIQUE CHECK (length(cookie_hash) = 64),
    display_name text NOT NULL DEFAULT '' CHECK (length(display_name) <= 40),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS review_snapshot_unlocks (
    snapshot_id text NOT NULL REFERENCES review_snapshots(id) ON DELETE CASCADE,
    reviewer_id text NOT NULL REFERENCES review_reviewer_identities(id) ON DELETE CASCADE,
    passcode_version integer NOT NULL DEFAULT 0,
    unlocked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_id, reviewer_id)
);

CREATE TABLE IF NOT EXISTS review_comments (
    id text PRIMARY KEY,
    snapshot_id text NOT NULL REFERENCES review_snapshots(id) ON DELETE CASCADE,
    reviewer_id text NOT NULL REFERENCES review_reviewer_identities(id) ON DELETE CASCADE,
    parent_id text,
    section_key text NOT NULL CHECK (length(section_key) BETWEEN 1 AND 128),
    author_name text NOT NULL CHECK (length(author_name) BETWEEN 1 AND 40),
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
    ip_hash text NOT NULL DEFAULT '' CHECK (length(ip_hash) <= 64),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (snapshot_id, id),
    FOREIGN KEY (snapshot_id, parent_id) REFERENCES review_comments(snapshot_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS review_comments_snapshot_order ON review_comments (snapshot_id, created_at ASC, id ASC);
