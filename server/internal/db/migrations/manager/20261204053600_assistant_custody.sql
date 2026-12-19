-- One custody record per dispatched agent session: the party that started it and answers for it. A
-- new table only: the in-memory subagent index and to-do supervision keep working as before and are
-- read as fallbacks for agents started before this table existed.
CREATE TABLE assistant_custody (
    child_machine text NOT NULL,
    child_session text NOT NULL,
    parent_kind text NOT NULL CHECK (parent_kind IN ('conversation', 'agent')),
    parent_machine text NOT NULL DEFAULT '',
    parent_session text NOT NULL CHECK (parent_session <> ''),
    origin text NOT NULL DEFAULT '',
    a2a_task_id text NOT NULL DEFAULT '',
    todo_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (child_machine, child_session),
    CHECK (child_machine <> '' AND child_session <> '')
);

CREATE INDEX assistant_custody_parent ON assistant_custody (parent_session, parent_machine);
