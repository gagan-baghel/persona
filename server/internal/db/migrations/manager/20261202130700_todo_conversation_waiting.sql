-- Additive originating conversation link (1:N, supporting cross-direction rooms) and structured waiting-on
-- metadata on todos (#21058). Decoupled from origin, direction_id, supervision, todo_agents, and
-- execution_wait_actor. Existing rows default to '' and remain readable by older binaries.
ALTER TABLE todos
    ADD COLUMN IF NOT EXISTS conversation_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS waiting_kind text NOT NULL DEFAULT ''
        CONSTRAINT todos_waiting_kind_valid CHECK (waiting_kind IN ('', 'owner_decision', 'owner_action', 'external')),
    ADD COLUMN IF NOT EXISTS waiting_on text NOT NULL DEFAULT ''
        CONSTRAINT todos_waiting_on_valid CHECK (char_length(waiting_on) <= 500 AND (waiting_kind <> '' OR waiting_on = ''));

CREATE INDEX IF NOT EXISTS todos_conversation_id_idx
    ON todos (conversation_id)
    WHERE conversation_id <> '';
