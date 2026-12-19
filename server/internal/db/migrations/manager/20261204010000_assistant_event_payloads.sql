CREATE TABLE assistant_event_payloads (
    machine_id text NOT NULL,
    session_id text NOT NULL,
    id text NOT NULL,
    seq bigint GENERATED ALWAYS AS IDENTITY,
    expires_at timestamptz NOT NULL,
    payload bytea NOT NULL,
    payload_bytes integer GENERATED ALWAYS AS (octet_length(payload)) STORED,
    PRIMARY KEY (machine_id, id)
);

CREATE INDEX assistant_event_payloads_expiry ON assistant_event_payloads (expires_at);
