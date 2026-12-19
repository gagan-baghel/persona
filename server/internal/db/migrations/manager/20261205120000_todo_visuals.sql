-- One model/Agent-authored UI v14 view per to-do. This side table never changes the
-- to-do's business revision or close_reason; older binaries can keep writing todos.
CREATE TABLE todo_visuals (
    todo_id text PRIMARY KEY REFERENCES todos(id) ON DELETE CASCADE,
    view jsonb NOT NULL
        CHECK (jsonb_typeof(view) = 'object')
        CHECK (octet_length(view::text) <= 32768),
    summary text NOT NULL CHECK (length(btrim(summary)) > 0),
    source_rev timestamptz NOT NULL,
    source_conversation_id text NULL,
    generated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

-- Reverse-order rollback for operators (the migration framework applies forward files only):
-- DROP TABLE todo_visuals;
