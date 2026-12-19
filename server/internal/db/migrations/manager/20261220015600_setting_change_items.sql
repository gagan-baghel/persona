-- Per-item ledger for assistant/owner setting changes. Before/after are immutable
-- JSON images; restore_json is only present for an exactly restorable manager key.
-- Source sessions intentionally have no foreign key: deleting a conversation must
-- not delete its setting-change history.
CREATE TABLE IF NOT EXISTS setting_change_items (
    id                  TEXT PRIMARY KEY,
    batch_id            TEXT NOT NULL DEFAULT '',
    interaction_id      TEXT NOT NULL DEFAULT '',
    proposal_id         TEXT NOT NULL DEFAULT '',
    machine_id          TEXT NOT NULL DEFAULT '',
    source_session_id   TEXT NOT NULL DEFAULT '',
    actor_device        TEXT NOT NULL DEFAULT '',
    actor               TEXT NOT NULL,
    scope               TEXT NOT NULL DEFAULT 'manager',
    key                 TEXT NOT NULL,
    title               TEXT NOT NULL DEFAULT '',
    before_json         JSONB,
    after_json          JSONB,
    restore_json        JSONB,
    expected_revision   BIGINT,
    status              TEXT NOT NULL,
    revertible          BOOLEAN NOT NULL DEFAULT FALSE,
    reverted_at         TIMESTAMPTZ,
    reverted_by         TEXT NOT NULL DEFAULT '',
    revert_of_id        TEXT NOT NULL DEFAULT '',
    revert_claimed_at   TIMESTAMPTZ,
    error               TEXT,
    created_at          TIMESTAMPTZ NOT NULL,
    applied_at          TIMESTAMPTZ,
    CONSTRAINT setting_change_items_actor_check
        CHECK (actor IN ('user', 'assistant', 'autonomous')),
    CONSTRAINT setting_change_items_status_check
        CHECK (status IN ('applied', 'failed', 'reverted'))
);

CREATE INDEX IF NOT EXISTS setting_change_items_created
    ON setting_change_items (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS setting_change_items_batch
    ON setting_change_items (batch_id, created_at, id);
CREATE INDEX IF NOT EXISTS setting_change_items_interaction
    ON setting_change_items (interaction_id);
CREATE INDEX IF NOT EXISTS setting_change_items_revert_of
    ON setting_change_items (revert_of_id)
    WHERE revert_of_id <> '';
