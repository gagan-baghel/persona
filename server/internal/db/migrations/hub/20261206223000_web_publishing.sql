-- Web publishing (Phase 1): content-addressed multi-file static sites,
-- version history, pre-publish drafts and previews, and admin audit log.
-- Expand-only ordinary migration: creates only new tables and indexes.

CREATE TABLE IF NOT EXISTS published_artifact_blobs (
    sha256             TEXT PRIMARY KEY,
    size_bytes         BIGINT NOT NULL CHECK (size_bytes >= 0),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_referenced_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS published_artifacts (
    artifact_id             TEXT PRIMARY KEY,
    issuer                  TEXT NOT NULL,
    owner_subject           TEXT NOT NULL,
    token_hash              TEXT NOT NULL UNIQUE,
    token_sealed            TEXT NOT NULL,
    title                   TEXT NOT NULL,
    summary                 TEXT NOT NULL DEFAULT '',
    status                  TEXT NOT NULL CHECK (status IN ('active', 'revoked')),
    current_version         INT NOT NULL DEFAULT 1,
    revision                BIGINT NOT NULL DEFAULT 1,
    network_level           TEXT NOT NULL CHECK (network_level IN ('offline', 'standard', 'open')),
    allow_downloads         BOOLEAN NOT NULL DEFAULT FALSE,
    entry_path              TEXT NOT NULL DEFAULT 'index.html',
    manifest_json           JSONB NOT NULL,
    content_sha256          TEXT NOT NULL,
    total_bytes             BIGINT NOT NULL DEFAULT 0 CHECK (total_bytes >= 0),
    file_count              INT NOT NULL DEFAULT 0 CHECK (file_count >= 0),
    auto_update_enabled     BOOLEAN NOT NULL DEFAULT FALSE,
    auto_update_manager     TEXT NOT NULL DEFAULT '',
    auto_update_machine     TEXT NOT NULL DEFAULT '',
    auto_update_conversation TEXT NOT NULL DEFAULT '',
    expires_at              TIMESTAMPTZ,
    expiry_reminder_muted   BOOLEAN NOT NULL DEFAULT FALSE,
    view_count              BIGINT NOT NULL DEFAULT 0,
    last_viewed_at          TIMESTAMPTZ,
    revoked_at              TIMESTAMPTZ,
    revoked_by_kind         TEXT NOT NULL DEFAULT '',
    revoked_reason          TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_published_artifacts_owner
    ON published_artifacts (issuer, owner_subject, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_published_artifacts_status
    ON published_artifacts (issuer, status, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_published_artifacts_expires
    ON published_artifacts (expires_at)
    WHERE status = 'active' AND expires_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS published_artifact_versions (
    artifact_id     TEXT NOT NULL REFERENCES published_artifacts(artifact_id) ON DELETE CASCADE,
    version         INT NOT NULL,
    title           TEXT NOT NULL,
    network_level   TEXT NOT NULL CHECK (network_level IN ('offline', 'standard', 'open')),
    allow_downloads BOOLEAN NOT NULL DEFAULT FALSE,
    entry_path      TEXT NOT NULL DEFAULT 'index.html',
    manifest_json   JSONB NOT NULL,
    content_sha256  TEXT NOT NULL,
    total_bytes     BIGINT NOT NULL DEFAULT 0 CHECK (total_bytes >= 0),
    file_count      INT NOT NULL DEFAULT 0 CHECK (file_count >= 0),
    by_kind         TEXT NOT NULL DEFAULT 'owner',
    by_actor        TEXT NOT NULL DEFAULT '',
    note            TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (artifact_id, version)
);

CREATE TABLE IF NOT EXISTS published_artifact_drafts (
    draft_id                 TEXT PRIMARY KEY,
    issuer                   TEXT NOT NULL,
    owner_subject            TEXT NOT NULL,
    source_kind              TEXT NOT NULL,
    source_manager           TEXT NOT NULL DEFAULT '',
    source_machine           TEXT NOT NULL DEFAULT '',
    source_conversation      TEXT NOT NULL DEFAULT '',
    allow_auto_update_opt_in BOOLEAN NOT NULL DEFAULT TRUE,
    target_artifact_id       TEXT NOT NULL DEFAULT '',
    status                   TEXT NOT NULL CHECK (status IN ('pending', 'published', 'declined', 'withdrawn', 'expired')),
    title                    TEXT NOT NULL,
    summary                  TEXT NOT NULL DEFAULT '',
    network_level            TEXT NOT NULL CHECK (network_level IN ('offline', 'standard', 'open')),
    allow_downloads          BOOLEAN NOT NULL DEFAULT FALSE,
    entry_path               TEXT NOT NULL DEFAULT 'index.html',
    manifest_json            JSONB NOT NULL,
    content_sha256           TEXT NOT NULL,
    total_bytes              BIGINT NOT NULL DEFAULT 0 CHECK (total_bytes >= 0),
    file_count               INT NOT NULL DEFAULT 0 CHECK (file_count >= 0),
    warnings_json            JSONB NOT NULL DEFAULT '[]'::jsonb,
    suggested_expiry_days    INT NOT NULL DEFAULT 7,
    fallback_reason          TEXT NOT NULL DEFAULT '',
    revision                 BIGINT NOT NULL DEFAULT 1,
    published_artifact_id    TEXT NOT NULL DEFAULT '',
    published_version        INT NOT NULL DEFAULT 0,
    interaction_id           TEXT NOT NULL DEFAULT '',
    interaction_binding_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    expires_at               TIMESTAMPTZ NOT NULL,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_published_artifact_drafts_owner
    ON published_artifact_drafts (issuer, owner_subject, status, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_published_artifact_drafts_interaction
    ON published_artifact_drafts (issuer, interaction_id)
    WHERE interaction_id <> '' AND status = 'pending';

CREATE TABLE IF NOT EXISTS published_artifact_previews (
    token_hash      TEXT PRIMARY KEY,
    issuer          TEXT NOT NULL,
    owner_subject   TEXT NOT NULL,
    target_kind     TEXT NOT NULL CHECK (target_kind IN ('draft', 'artifact')),
    target_id       TEXT NOT NULL,
    target_revision BIGINT NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_published_artifact_previews_target
    ON published_artifact_previews (target_kind, target_id);

CREATE TABLE IF NOT EXISTS published_artifact_audit (
    id            BIGSERIAL PRIMARY KEY,
    issuer        TEXT NOT NULL,
    artifact_id   TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL,
    administrator TEXT NOT NULL,
    reason        TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_published_artifact_audit_issuer
    ON published_artifact_audit (issuer, created_at DESC);
