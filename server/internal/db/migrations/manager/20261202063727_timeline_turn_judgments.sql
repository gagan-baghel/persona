-- Cached background model importance judgments for chat timeline highlights (#18813).
-- Keyed by public (machine_id, session_id, history, item_id) with no logical_conversations FK
-- so both Assistant conversations and future Agent sessions share one cache table, and rewind
-- (new history token) or in-place edits (new item_id / content_hash) invalidate naturally.
CREATE TABLE IF NOT EXISTS timeline_turn_judgments (
    machine_id     text NOT NULL,
    session_id     text NOT NULL,
    history        text NOT NULL,
    item_id        text NOT NULL CHECK (octet_length(item_id) BETWEEN 1 AND 512),
    seq            integer NOT NULL CHECK (seq > 0),
    content_hash   text NOT NULL,
    prompt_version smallint NOT NULL CHECK (prompt_version > 0),
    model_fp       text NOT NULL DEFAULT '',
    marks          text[] NOT NULL DEFAULT '{}',
    reason         text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 200),
    judged_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (machine_id, session_id, history, item_id)
);

CREATE INDEX IF NOT EXISTS timeline_turn_judgments_session
    ON timeline_turn_judgments (machine_id, session_id, history, seq);

CREATE INDEX IF NOT EXISTS timeline_turn_judgments_judged_at
    ON timeline_turn_judgments (judged_at);
