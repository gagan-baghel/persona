-- Where a live card is pinned in its conversation (#23000, schema/extension/view.schema.json AssistantViewPin): none,
-- or top, a bar under the conversation's header. A new column with a default and an index: no existing value changes.
ALTER TABLE assistant_views ADD COLUMN IF NOT EXISTS pin text NOT NULL DEFAULT ''
    CONSTRAINT assistant_views_pin_check CHECK (pin IN ('', 'top'));

-- One pinned card a conversation: a newer one takes the pin from the one before, in the same transaction.
CREATE UNIQUE INDEX IF NOT EXISTS assistant_views_one_pin ON assistant_views (conversation) WHERE pin <> '';
