-- Web publishing page storage (phase 1, #26565): per-page cloud storage for published pages,
-- owner browser sessions on the publishing origin, and temporary storage for pre-publish previews.
-- Expand-only ordinary migration: adds one column with a default, new tables and indexes.

-- Optional read-only lock the owner can turn on for a page's stored data.
ALTER TABLE published_artifacts
    ADD COLUMN IF NOT EXISTS owner_state_locked BOOLEAN NOT NULL DEFAULT FALSE;

-- Stored data follows the stable artifact_id, never the link token, so a republished link keeps it.
CREATE TABLE IF NOT EXISTS published_artifact_state (
    artifact_id TEXT NOT NULL REFERENCES published_artifacts(artifact_id) ON DELETE CASCADE,
    scope       TEXT NOT NULL CHECK (scope IN ('mine', 'public-read')),
    state_key   TEXT NOT NULL CHECK (octet_length(state_key) BETWEEN 1 AND 128),
    -- opaque: any JSON value a published page stores, kept as written (JSON, not JSONB, so object key order survives);
    -- size_bytes and the configured quotas bound it
    value_json  JSON NOT NULL,
    size_bytes  INT NOT NULL CHECK (size_bytes >= 0),
    revision    BIGINT NOT NULL DEFAULT 1 CHECK (revision >= 1),
    updated_by  TEXT NOT NULL CHECK (updated_by IN ('owner_page', 'owner_app', 'assistant')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (artifact_id, scope, state_key)
);
CREATE INDEX IF NOT EXISTS idx_published_artifact_state_prefix
    ON published_artifact_state (artifact_id, scope, state_key text_pattern_ops);

-- Per-page usage totals, so quota checks are O(1).
CREATE TABLE IF NOT EXISTS published_artifact_state_meta (
    artifact_id       TEXT PRIMARY KEY REFERENCES published_artifacts(artifact_id) ON DELETE CASCADE,
    mine_bytes        BIGINT NOT NULL DEFAULT 0 CHECK (mine_bytes >= 0),
    mine_keys         INT    NOT NULL DEFAULT 0 CHECK (mine_keys >= 0),
    public_read_bytes BIGINT NOT NULL DEFAULT 0 CHECK (public_read_bytes >= 0),
    public_read_keys  INT    NOT NULL DEFAULT 0 CHECK (public_read_keys >= 0),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The owner's browser sessions on the publishing origin: created as a one-time claim code, activated on claim.
CREATE TABLE IF NOT EXISTS published_artifact_owner_sessions (
    session_id       TEXT PRIMARY KEY,
    issuer           TEXT NOT NULL,
    owner_subject    TEXT NOT NULL,
    credential_id    TEXT NOT NULL,              -- the issuing device; removing it ends the session
    claim_code_hash  TEXT NOT NULL UNIQUE,
    claim_expires_at TIMESTAMPTZ NOT NULL,       -- 60 seconds after creation
    return_to        TEXT NOT NULL,
    cookie_sid_hash  TEXT UNIQUE,                -- written on claim
    activated_at     TIMESTAMPTZ,
    expires_at       TIMESTAMPTZ,                -- 30 days after activation, sliding
    last_seen_at     TIMESTAMPTZ,
    revoked_at       TIMESTAMPTZ,
    user_agent       TEXT NOT NULL DEFAULT '',   -- truncated to 200 characters
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((activated_at IS NULL) = (cookie_sid_hash IS NULL))
);
CREATE INDEX IF NOT EXISTS idx_artifact_owner_sessions_owner
    ON published_artifact_owner_sessions (issuer, owner_subject) WHERE revoked_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_artifact_owner_sessions_cleanup
    ON published_artifact_owner_sessions (claim_expires_at, expires_at);

-- Temporary data for pre-publish previews: removed with the preview.
CREATE TABLE IF NOT EXISTS published_artifact_preview_state (
    preview_token_hash TEXT NOT NULL REFERENCES published_artifact_previews(token_hash) ON DELETE CASCADE,
    scope              TEXT NOT NULL CHECK (scope IN ('mine', 'public-read')),
    state_key          TEXT NOT NULL CHECK (octet_length(state_key) BETWEEN 1 AND 128),
    -- opaque: any JSON value a preview stores, kept as written; size_bytes and the preview quota bound it
    value_json         JSON NOT NULL,
    size_bytes         INT NOT NULL CHECK (size_bytes >= 0),
    revision           BIGINT NOT NULL DEFAULT 1 CHECK (revision >= 1),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (preview_token_hash, scope, state_key)
);
