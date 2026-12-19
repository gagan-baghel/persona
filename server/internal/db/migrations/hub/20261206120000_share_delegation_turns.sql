-- Hub-issued short-lived turn tokens for verified enrolled-device human turns
-- in assistant conversations. Used to record pending-claim sharing candidates
-- for newly delegated sessions without ever granting direct ownership.
CREATE TABLE IF NOT EXISTS share_delegation_turns (
 token_hash text PRIMARY KEY CHECK (length(token_hash) = 64),
 manager_id text NOT NULL,
 conversation_machine_id text NOT NULL,
 conversation_session_id text NOT NULL,
 client_msg_id text NOT NULL,
 issuer text NOT NULL,
 credential_id text NOT NULL,
 owner_subject uuid NOT NULL,
 binding_revision bigint NOT NULL CHECK (binding_revision > 0),
 admission_id text NOT NULL,
 claim_count integer NOT NULL DEFAULT 0 CHECK (claim_count >= 0),
 max_claims integer NOT NULL DEFAULT 16 CHECK (max_claims > 0),
 expires_at timestamptz NOT NULL,
 revoked_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS share_delegation_turns_expires ON share_delegation_turns (expires_at);
