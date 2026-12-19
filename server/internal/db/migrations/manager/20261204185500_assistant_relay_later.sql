-- Dedicated per-item storage for quiet relay queues (formerly relayState.Later) and
-- per-delivery carry reservations (formerly relayState.LaterSends), moving high-churn
-- quiet-message state out of the monolithic assistant.relay settings JSON row so
-- enqueue, reservation, consumption and expiry only touch the target rows.

CREATE TABLE IF NOT EXISTS assistant_relay_later (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id text NOT NULL CHECK (conversation_id <> ''),
    tool text NOT NULL DEFAULT '',
    once_id text NOT NULL DEFAULT '',
    deferred_wake boolean NOT NULL DEFAULT false,
    queued_at timestamptz NOT NULL,
    look_by timestamptz,
    look_by_told boolean NOT NULL DEFAULT false,
    legacy_key text CHECK (legacy_key IS NULL OR legacy_key <> ''),
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object')
);

CREATE INDEX IF NOT EXISTS assistant_relay_later_conversation_idx
    ON assistant_relay_later (conversation_id, id);

CREATE INDEX IF NOT EXISTS assistant_relay_later_queued_at_idx
    ON assistant_relay_later (queued_at);

CREATE INDEX IF NOT EXISTS assistant_relay_later_look_by_idx
    ON assistant_relay_later (look_by)
    WHERE NOT look_by_told AND look_by IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS assistant_relay_later_legacy_key_idx
    ON assistant_relay_later (legacy_key)
    WHERE legacy_key IS NOT NULL;

CREATE TABLE IF NOT EXISTS assistant_relay_later_sends (
    carry_key text PRIMARY KEY CHECK (carry_key <> ''),
    conversation_id text NOT NULL CHECK (conversation_id <> ''),
    owner_scoped boolean NOT NULL DEFAULT false,
    reserved_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object')
);

CREATE INDEX IF NOT EXISTS assistant_relay_later_sends_expires_at_idx
    ON assistant_relay_later_sends (expires_at);

CREATE INDEX IF NOT EXISTS assistant_relay_later_sends_conversation_idx
    ON assistant_relay_later_sends (conversation_id);
