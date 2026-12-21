-- A to-do's durable multi-role stage pipeline (Labs: collaboration_roles): the ordered stages, the stage now running,
-- its receipts (a commit head or artifact reference per stage) and the rework rounds. One JSON document per task, so a
-- Manager restart reads exactly the state it wrote. New table only: no existing column changes, and a fresh database
-- gets no rows.
CREATE TABLE IF NOT EXISTS todo_role_pipelines (
    todo_id    text PRIMARY KEY CHECK (todo_id <> '' AND octet_length(todo_id) <= 200),
    pipeline   jsonb NOT NULL, -- opaque: the manager's versioned RolePipeline whole document (stages, attempts, reworks and swaps); its nested shape evolves with the wire type and is validated by the manager, the database only keeps it as one object
    revision   bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);
