-- Optional organization metadata, separate from the authoritative to-do ledger.
CREATE TABLE todo_category_assignments (
    todo_id text PRIMARY KEY REFERENCES todos (id) ON DELETE CASCADE,
    category_id text,
    category_source text NOT NULL CHECK (category_source IN ('auto_rule', 'auto_ai', 'manual')),
    ai_attempt text,
    CHECK (category_id IS NOT NULL OR category_source = 'manual' OR ai_attempt IS NOT NULL),
    CHECK (ai_attempt IS NULL OR (category_id IS NULL AND category_source = 'auto_ai'))
);
