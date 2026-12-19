ALTER TABLE assistant_external_watches
    ADD COLUMN ack_text text NOT NULL DEFAULT '';

CREATE TABLE assistant_external_watch_acks (
    thread_key text PRIMARY KEY CHECK (thread_key <> ''),
    watch_id text NOT NULL CHECK (watch_id <> ''),
    acked_at timestamptz NOT NULL
);

CREATE INDEX assistant_external_watch_acks_recent
    ON assistant_external_watch_acks (watch_id, acked_at);

CREATE INDEX assistant_external_watch_acks_expiry
    ON assistant_external_watch_acks (acked_at);
