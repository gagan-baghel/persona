-- Incremental chat search indexing and online staged rebuilds (#6282, docs/design/proposals/assistant-search.md
-- "Keeping it current"). Each indexed row carries a content fingerprint and a rolling prefix hash over its
-- conversation's rows in (seq, item_id) order, so a history-token change verifies the existing prefix against the
-- source transcript and only rewrites from the first diverged seq. A full rebuild (search-reindex / an incompatible
-- reset) writes a staged generation beside the live index and swaps atomically once caught up, so searches keep
-- serving the live generation while it builds. Deletions remove a conversation from both generations immediately.
ALTER TABLE assistant_search_items
    ADD COLUMN IF NOT EXISTS checksum text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS prefix_hash text NOT NULL DEFAULT '';
ALTER TABLE assistant_search_cursors
    ADD COLUMN IF NOT EXISTS prefix_hash text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS assistant_search_stage_items (
    machine_id  text NOT NULL,
    session_id  text NOT NULL,
    seq         integer NOT NULL,
    item_id     text NOT NULL,
    role        text NOT NULL,
    ts          timestamptz,
    body        text NOT NULL,
    folded      text NOT NULL,
    checksum    text NOT NULL DEFAULT '',
    prefix_hash text NOT NULL DEFAULT '',
    PRIMARY KEY (machine_id, session_id, seq, item_id)
);
ALTER TABLE assistant_search_stage_items
    DROP CONSTRAINT IF EXISTS assistant_search_stage_items_role_check,
    ADD CONSTRAINT assistant_search_stage_items_role_check
        CHECK (role IN ('user', 'assistant')) NOT VALID;

CREATE TABLE IF NOT EXISTS assistant_search_stage_cursors (
    machine_id  text NOT NULL,
    session_id  text NOT NULL,
    history     text NOT NULL DEFAULT '',
    after_seq   integer NOT NULL DEFAULT 0,
    indexed_at  timestamptz NOT NULL DEFAULT now(),
    prefix_hash text NOT NULL DEFAULT '',
    PRIMARY KEY (machine_id, session_id)
);

-- The one requested/in-progress staged rebuild. A running manager sees target_reset and generation, resumes the
-- staged cursors from the same generation, and removes this row in the transaction that swaps the stage into live.
CREATE TABLE IF NOT EXISTS assistant_search_rebuild (
    id           boolean PRIMARY KEY DEFAULT true CHECK (id),
    generation   text NOT NULL,
    target_reset bigint NOT NULL,
    started_at   timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz
);

-- Fingerprints for rows written before this migration. The formula matches db.SearchRowChecksum and
-- db.SearchPrefixHash (fields separated by ASCII unit separator 0x1f, lower-case hex sha256).
DO $$
DECLARE
    r RECORD;
    chk text;
    prev text := '';
    prev_machine text := NULL;
    prev_session text := NULL;
    cursor_row RECORD;
    last_prefix text;
BEGIN
    FOR r IN
        SELECT machine_id, session_id, seq, item_id, role, body, folded
        FROM assistant_search_items
        ORDER BY machine_id, session_id, seq, item_id
    LOOP
        IF prev_machine IS DISTINCT FROM r.machine_id OR prev_session IS DISTINCT FROM r.session_id THEN
            prev := '';
            prev_machine := r.machine_id;
            prev_session := r.session_id;
        END IF;
        chk := encode(sha256(convert_to(
            r.seq::text || chr(31) || r.item_id || chr(31) || r.role || chr(31) || r.body || chr(31) || r.folded,
            'UTF8')), 'hex');
        prev := encode(sha256(convert_to(prev || chr(31) || chk, 'UTF8')), 'hex');
        UPDATE assistant_search_items
           SET checksum = chk, prefix_hash = prev
         WHERE machine_id = r.machine_id AND session_id = r.session_id
           AND seq = r.seq AND item_id = r.item_id;
    END LOOP;
    FOR cursor_row IN SELECT machine_id, session_id FROM assistant_search_cursors LOOP
        SELECT i.prefix_hash INTO last_prefix
          FROM assistant_search_items i
         WHERE i.machine_id = cursor_row.machine_id AND i.session_id = cursor_row.session_id
         ORDER BY i.seq DESC, i.item_id DESC
         LIMIT 1;
        UPDATE assistant_search_cursors
           SET prefix_hash = COALESCE(last_prefix, '')
         WHERE machine_id = cursor_row.machine_id AND session_id = cursor_row.session_id;
    END LOOP;
END
$$;
