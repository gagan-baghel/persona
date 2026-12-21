-- Task-scoped Markdown/text report artifacts attached to decision and acceptance cards.
-- Bytes are copied at admission time so the card never depends on the original local file
-- surviving. The table is private to one task and removed with the task (todo FK cascade).
CREATE TABLE todo_reports (
    todo_id    text NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
    id         text NOT NULL,
    name       text NOT NULL DEFAULT '',
    mime       text NOT NULL,
    data       bytea NOT NULL,
    size       integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (todo_id, id),
    CHECK (octet_length(data) > 0),
    CHECK (size > 0)
);

CREATE INDEX todo_reports_todo_created ON todo_reports (todo_id, created_at);
