-- Expand-only execution ledger for foreground owner turns whose runtime disappeared.
-- Old binaries ignore both tables. The control row is deliberately separate from
-- conversation_inputs: direct sends bypass that queue after acceptance, and its
-- payload is erased once delivery is settled.

CREATE TABLE conversation_turn_controls (
    logical_machine text NOT NULL,
    logical_session text NOT NULL,
    owner_generation bigint NOT NULL DEFAULT 0 CHECK (owner_generation >= 0),
    latest_owner_input text NOT NULL DEFAULT '',
    stop_generation bigint NOT NULL DEFAULT 0 CHECK (stop_generation >= 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (logical_machine, logical_session),
    FOREIGN KEY (logical_machine, logical_session)
        REFERENCES logical_conversations(machine_id, session_id) ON DELETE CASCADE
);

CREATE TABLE conversation_turn_executions (
    logical_machine text NOT NULL,
    logical_session text NOT NULL,
    client_msg_id text NOT NULL CHECK (length(client_msg_id) BETWEEN 1 AND 512),
    epoch bigint NOT NULL CHECK (epoch > 0),
    segment_id text NOT NULL DEFAULT '',
    segment_machine text NOT NULL DEFAULT '',
    segment_session text NOT NULL DEFAULT '',
    owner_generation bigint NOT NULL CHECK (owner_generation > 0),
    owner_text_hash bytea NOT NULL DEFAULT '' CHECK (octet_length(owner_text_hash) IN (0, 32)),
    stop_generation bigint NOT NULL DEFAULT 0 CHECK (stop_generation >= 0),
    input_seq bigint NOT NULL DEFAULT 0 CHECK (input_seq >= 0),
    checkpoint_seq bigint NOT NULL DEFAULT 0 CHECK (checkpoint_seq >= 0),
    checkpoint_ref text NOT NULL DEFAULT '',
    config_fingerprint bytea NOT NULL DEFAULT '' CHECK (octet_length(config_fingerprint) <= 32),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN (
        'pending', 'running', 'recoverable', 'resuming', 'done', 'needs_manual', 'cancelled'
    )),
    reason text NOT NULL DEFAULT '' CHECK (length(reason) <= 512),
    attempt integer NOT NULL DEFAULT 0 CHECK (attempt >= 0),
    auto_resume_count integer NOT NULL DEFAULT 0 CHECK (auto_resume_count BETWEEN 0 AND 1),
    claim_token text NOT NULL DEFAULT '',
    claim_expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    dispatched_at timestamptz,
    finished_at timestamptz,
    PRIMARY KEY (logical_machine, logical_session, client_msg_id),
    FOREIGN KEY (logical_machine, logical_session)
        REFERENCES logical_conversations(machine_id, session_id) ON DELETE CASCADE
);

CREATE INDEX conversation_turn_active
    ON conversation_turn_executions (logical_machine, logical_session, updated_at)
    WHERE state IN ('pending', 'running', 'recoverable', 'resuming');

CREATE INDEX conversation_turn_recovery_scan
    ON conversation_turn_executions (state, updated_at)
    WHERE state IN ('pending', 'recoverable', 'resuming');
