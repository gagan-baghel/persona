-- Incremental lightweight navigation projection for durable conversation history.
-- Each conversation item is summarized once when PutConversationPage stores it (or by bounded
-- lazy backfill of older rows), so navigation reads (user inputs, previews, highlights and
-- lightweight item metadata) never deserialize full message bodies. Additive only: new table
-- and nullable/defaulted state columns on conversation_histories.
ALTER TABLE conversation_histories
    ADD COLUMN IF NOT EXISTS nav_history text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS nav_coverage jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS nav_clear_floor integer,
    ADD COLUMN IF NOT EXISTS nav_backfill_seq integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS nav_backfill_position integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS nav_backfill_item text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS nav_backfill_done boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN conversation_histories.nav_coverage IS 'opaque: projected sequence ranges JSON [{"from":int,"through":int}], same shape as conversation_histories.coverage';

CREATE TABLE IF NOT EXISTS conversation_navigation_items (
    machine_id         text NOT NULL,
    session_id         text NOT NULL,
    history            text NOT NULL,
    item_id            text NOT NULL CHECK (octet_length(item_id) BETWEEN 1 AND 512),
    seq                integer NOT NULL CHECK (seq > 0),
    position           integer NOT NULL CHECK (position >= 0),
    role               text NOT NULL DEFAULT '' CHECK (octet_length(role) <= 64),
    kind               text NOT NULL DEFAULT '' CHECK (octet_length(kind) <= 64),
    ts                 timestamptz,
    source_fingerprint text NOT NULL DEFAULT '',
    user_input         boolean NOT NULL DEFAULT false,
    turn_marker        text NOT NULL DEFAULT '',
    preview            text NOT NULL DEFAULT '',
    reply_excerpt      text NOT NULL DEFAULT '',
    compact            boolean NOT NULL DEFAULT false,
    before_compact     boolean NOT NULL DEFAULT false,
    safe_plain         boolean NOT NULL DEFAULT true,
    safe_highlight     boolean NOT NULL DEFAULT true,
    highlight          jsonb NOT NULL DEFAULT '{}'::jsonb, -- opaque: compact per-item highlight classification metadata computed at write time; read only by the transcript navigation projection
    meta               jsonb NOT NULL DEFAULT '{}'::jsonb, -- opaque: compact per-item input-block and reply-excerpt projection metadata computed at write time; read only by the transcript navigation projection
    PRIMARY KEY (machine_id, session_id, history, item_id),
    FOREIGN KEY (machine_id, session_id) REFERENCES conversation_histories ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS conversation_navigation_items_sequence
    ON conversation_navigation_items (machine_id, session_id, history, seq, position, item_id);
