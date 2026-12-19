CREATE TABLE todo_source_keys (
    scope TEXT NOT NULL,
    source TEXT NOT NULL,
    source_key TEXT NOT NULL,
    todo_id TEXT NOT NULL,
    PRIMARY KEY (scope, source, source_key)
);
