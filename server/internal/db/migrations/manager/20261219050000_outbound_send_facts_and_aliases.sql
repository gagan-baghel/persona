-- Expand-only outbound send fact sequence/event columns on sent_as_user and
-- scoped trusted target aliasing table outbound_target_aliases.
--
-- N-1 compatibility:
--   - sent_as_user receives ONLY nullable columns and non-unique partial indexes
--     (no NOT NULL, CHECK, UNIQUE, or TRIGGER on the existing table).
--   - outbound_target_aliases is a fresh table with strict closed-enum CHECKs,
--     thread-isolation CHECK, and canonical left < right ordering CHECK.
--
-- Go enum constants for outbound_target_aliases:
--   target_kind:     connectorwire.TargetKind (server/internal/connectorwire/send_facts.go)
--   status:          connectorwire.AliasStatus (server/internal/connectorwire/send_facts.go)
--   evidence_source: connectorwire.AliasEvidenceSource (server/internal/connectorwire/send_facts.go)

ALTER TABLE sent_as_user
    ADD COLUMN IF NOT EXISTS settled_seq bigint,
    ADD COLUMN IF NOT EXISTS outbound_event_id text;

CREATE INDEX IF NOT EXISTS sent_as_user_settled_seq
    ON sent_as_user (settled_seq)
    WHERE settled_seq IS NOT NULL;

CREATE INDEX IF NOT EXISTS sent_as_user_legacy_settled_id
    ON sent_as_user (id)
    WHERE settled_seq IS NULL AND COALESCE(let_through->>'outcome', '') <> 'pending';

CREATE INDEX IF NOT EXISTS sent_as_user_pending_id
    ON sent_as_user (id)
    WHERE let_through->>'outcome' = 'pending';

CREATE INDEX IF NOT EXISTS sent_as_user_outbound_event_id
    ON sent_as_user (outbound_event_id)
    WHERE outbound_event_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS outbound_target_aliases (
    account_scope    text NOT NULL CHECK (account_scope <> ''),
    target_kind      text NOT NULL CHECK (target_kind IN ('group', 'user_p2p', 'bot_p2p')),
    left_connector   text NOT NULL CHECK (left_connector <> ''),
    left_target_id   text NOT NULL CHECK (left_target_id <> ''),
    left_thread_id   text NOT NULL DEFAULT '',
    right_connector  text NOT NULL CHECK (right_connector <> ''),
    right_target_id  text NOT NULL CHECK (right_target_id <> ''),
    right_thread_id  text NOT NULL DEFAULT '',
    status           text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'conflicted')),
    evidence_source  text NOT NULL CHECK (evidence_source IN ('prepare_canonical', 'prepare_resolved', 'send_receipt', 'connector_asserted')),
    first_seen_at    timestamptz NOT NULL DEFAULT now(),
    last_verified_at timestamptz NOT NULL DEFAULT now(),
    conflict_reason  text NOT NULL DEFAULT '',
    PRIMARY KEY (
        account_scope,
        target_kind,
        left_connector,
        left_target_id,
        left_thread_id,
        right_connector,
        right_target_id,
        right_thread_id
    ),
    CHECK ((left_thread_id = '' AND right_thread_id = '') OR (left_thread_id <> '' AND right_thread_id <> '')),
    CHECK (
        left_connector COLLATE "C" < right_connector COLLATE "C"
        OR (left_connector = right_connector AND left_target_id COLLATE "C" < right_target_id COLLATE "C")
        OR (left_connector = right_connector AND left_target_id = right_target_id AND left_thread_id COLLATE "C" < right_thread_id COLLATE "C")
    )
);

CREATE INDEX IF NOT EXISTS outbound_target_aliases_left_active
    ON outbound_target_aliases (account_scope, target_kind, left_connector, left_target_id, left_thread_id)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS outbound_target_aliases_right_active
    ON outbound_target_aliases (account_scope, target_kind, right_connector, right_target_id, right_thread_id)
    WHERE status = 'active';
