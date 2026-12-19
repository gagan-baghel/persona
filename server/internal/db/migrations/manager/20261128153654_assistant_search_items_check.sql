-- PutSearchItems in server/internal/db/assistant_search.go upserts rows built by searchRows in
-- server/internal/assistant/search_index.go, including initial indexing and transcript replays.
-- searchRows copies the role only if IndexText in server/internal/chatsearch/text.go accepts
-- the item. IndexText accepts only 'user' and 'assistant' text messages.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE assistant_search_items
    DROP CONSTRAINT IF EXISTS assistant_search_items_role_check,
    ADD CONSTRAINT assistant_search_items_role_check
        CHECK (role IN ('user', 'assistant')) NOT VALID;
