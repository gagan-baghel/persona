-- 0514_assistant_search_strong.sql may rewind a cursor's after_seq while its later rows remain stored for re-reading.
-- The 20261216101009 backfill set prefix_hash from the conversation's newest stored row; a cursor rewound that way must
-- instead carry the rolling prefix hash through the last indexed row at or before its after_seq, which incremental
-- indexing continues from (and the empty prefix when no row was indexed at or before it).
UPDATE assistant_search_cursors c
SET prefix_hash = COALESCE((
    SELECT i.prefix_hash
    FROM assistant_search_items i
    WHERE i.machine_id = c.machine_id AND i.session_id = c.session_id AND i.seq <= c.after_seq
    ORDER BY i.seq DESC, i.item_id DESC
    LIMIT 1
), '');
