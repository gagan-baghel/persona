-- Base schema for Persona assistant conversation sharing and audited admin
-- share revocation across both Agent-session and assistant shares.
-- Target kind values match db.ShareTargetAgent ('agent') and db.ShareTargetAssistant ('assistant').
ALTER TABLE agent_shares
 ADD COLUMN IF NOT EXISTS target_kind text NOT NULL DEFAULT 'agent' CHECK (target_kind IN ('agent', 'assistant'));

CREATE INDEX IF NOT EXISTS agent_shares_conversation_active
 ON agent_shares (machine, session_id)
 WHERE active;

CREATE TABLE IF NOT EXISTS assistant_share_receipts (
 machine_id text NOT NULL,
 session_id text NOT NULL,
 client_msg_id text NOT NULL,
 item_id text NOT NULL DEFAULT '',
 owner_typed_text text NOT NULL CHECK (octet_length(owner_typed_text) <= 65536),
 content_digest text NOT NULL CHECK (length(content_digest) = 64),
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (machine_id, session_id, client_msg_id)
);

CREATE INDEX IF NOT EXISTS assistant_share_receipts_item
 ON assistant_share_receipts (machine_id, session_id, item_id)
 WHERE item_id <> '';

-- Target kind values match db.ShareTargetAgent ('agent') and db.ShareTargetAssistant ('assistant').
CREATE TABLE IF NOT EXISTS share_revocation_audit (
 audit_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 issuer text NOT NULL,
 share_id text NOT NULL REFERENCES agent_shares(id),
 target_kind text NOT NULL CHECK (target_kind IN ('agent', 'assistant')),
 owner_subject uuid NOT NULL,
 revision bigint NOT NULL CHECK (revision > 0),
 administrator text NOT NULL,
 reason text NOT NULL CHECK (length(trim(reason)) BETWEEN 1 AND 1000),
 created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS share_revocation_audit_share
 ON share_revocation_audit (issuer, share_id, created_at DESC);
