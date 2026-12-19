-- Web publishing page storage: the opt-in guest-append scope. When the owner turns it on for a page, anyone with the
-- page's link can add entries (server-chosen keys, never edited); everyone reads them, the owner deletes them.
-- Expand-only ordinary migration: one column with a default, widened checks (NOT VALID) and two counters.

-- Off for every page until the owner turns it on.
ALTER TABLE published_artifacts
    ADD COLUMN IF NOT EXISTS guest_append_enabled BOOLEAN NOT NULL DEFAULT FALSE;

-- published_artifact_state.scope (db.ArtifactStateMine, ArtifactStatePublicRead, ArtifactStateGuestAppend):
-- 'mine', 'public-read', 'guest-append'.
ALTER TABLE published_artifact_state
    DROP CONSTRAINT IF EXISTS published_artifact_state_scope_check,
    ADD CONSTRAINT published_artifact_state_scope_check
        CHECK (scope IN ('mine', 'public-read', 'guest-append')) NOT VALID;

-- published_artifact_state.updated_by (db.ArtifactStateByOwnerPage, ByOwnerApp, ByAssistant, ByGuest):
-- 'owner_page', 'owner_app', 'assistant', 'guest'.
ALTER TABLE published_artifact_state
    DROP CONSTRAINT IF EXISTS published_artifact_state_updated_by_check,
    ADD CONSTRAINT published_artifact_state_updated_by_check
        CHECK (updated_by IN ('owner_page', 'owner_app', 'assistant', 'guest')) NOT VALID;

-- Guest entries have their own per-page caps, apart from the owner's page quota.
ALTER TABLE published_artifact_state_meta
    ADD COLUMN IF NOT EXISTS guest_append_bytes BIGINT NOT NULL DEFAULT 0 CHECK (guest_append_bytes >= 0),
    ADD COLUMN IF NOT EXISTS guest_append_keys  INT    NOT NULL DEFAULT 0 CHECK (guest_append_keys >= 0);

-- A preview tries the scope on its own temporary data: 'mine', 'public-read', 'guest-append'.
ALTER TABLE published_artifact_preview_state
    DROP CONSTRAINT IF EXISTS published_artifact_preview_state_scope_check,
    ADD CONSTRAINT published_artifact_preview_state_scope_check
        CHECK (scope IN ('mine', 'public-read', 'guest-append')) NOT VALID;
