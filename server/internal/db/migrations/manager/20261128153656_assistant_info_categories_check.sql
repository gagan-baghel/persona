-- AddInfoCategories and RemoveInfoCategories in server/internal/db/info_categories.go use kind in the row key.
-- The same file defines InfoCategoryConversation and InfoCategoryCapture. tagConversation and keepTurnTags in
-- server/internal/assistant/info_tag.go and conversationCategoriesSet in server/internal/assistant/extension_trust.go
-- use InfoCategoryConversation. keepCaptureTags in server/internal/assistant/capture_sort.go uses InfoCategoryCapture.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE assistant_info_categories
    DROP CONSTRAINT IF EXISTS assistant_info_categories_kind_check,
    ADD CONSTRAINT assistant_info_categories_kind_check
        CHECK (kind IN ('conversation', 'capture')) NOT VALID;
