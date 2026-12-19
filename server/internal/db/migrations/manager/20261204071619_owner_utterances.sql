-- The owner's own words as a queue (docs/assistant/owner-utterances.md, #22402; the design is
-- docs/design/proposals/owner-utterances.md, section 6.1): one row for each line the owner wrote, judged theirs by code
-- when it arrived, waiting for a triage that sorts it into a task. (machine_id, session_id, item_id) is where the line
-- is and keeps each one once. A new table only: no existing table changes and a fresh database gets no rows.
CREATE TABLE IF NOT EXISTS owner_utterances (
    id                    bigserial PRIMARY KEY,
    at                    timestamptz NOT NULL,
    channel               text NOT NULL
        CONSTRAINT owner_utterances_channel_check CHECK (channel IN ('persona', 'terminal')),
    machine_id            text NOT NULL CHECK (machine_id <> ''),
    session_id            text NOT NULL CHECK (session_id <> ''),
    item_id               text NOT NULL CHECK (octet_length(item_id) BETWEEN 1 AND 512),
    tab_title             text NOT NULL DEFAULT '' CHECK (char_length(tab_title) <= 200),
    directory             text NOT NULL DEFAULT '' CHECK (char_length(directory) <= 1000),
    conversation_title    text NOT NULL DEFAULT '' CHECK (char_length(conversation_title) <= 200),
    text                  text NOT NULL CHECK (text <> '' AND char_length(text) <= 8000),
    source                text NOT NULL
        CONSTRAINT owner_utterances_source_check CHECK (source IN ('owner_app', 'owner_typed')),
    evidence              jsonb NOT NULL DEFAULT '{}'::jsonb
        CONSTRAINT owner_utterances_evidence_object CHECK (jsonb_typeof(evidence) = 'object'),
    triage_state          text NOT NULL DEFAULT 'pending'
        CONSTRAINT owner_utterances_triage_state_check CHECK (triage_state IN ('pending', 'sorted', 'not_owner')),
    -- what the triage made of it: task:<id>, new:<id>, not_task or unsure; empty while pending and for not_owner
    triage                text NOT NULL DEFAULT ''
        CONSTRAINT owner_utterances_triage_shape CHECK (triage ~ '^(task:.+|new:.+|not_task|unsure)?$'),
    triage_reason         text NOT NULL DEFAULT '' CHECK (char_length(triage_reason) <= 1000),
    triage_model          text NOT NULL DEFAULT '' CHECK (char_length(triage_model) <= 200),
    triage_prompt_version integer NOT NULL DEFAULT 0 CHECK (triage_prompt_version >= 0),
    triaged_at            timestamptz,
    -- the owner's own correction, in the triage's form, and when they made it; it wins over any later triage
    corrected             text NOT NULL DEFAULT ''
        CONSTRAINT owner_utterances_corrected_shape CHECK (corrected ~ '^(task:.+|new:.+|not_task|unsure)?$'),
    corrected_at          timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT owner_utterances_place UNIQUE (machine_id, session_id, item_id),
    CONSTRAINT owner_utterances_sorted_has_triage CHECK ((triage_state = 'sorted') = (triage <> '')),
    CONSTRAINT owner_utterances_triaged_has_time CHECK ((triage_state = 'pending') = (triaged_at IS NULL)),
    CONSTRAINT owner_utterances_triaged_has_judge CHECK (
        triage_state = 'pending' OR (triage_reason <> '' AND triage_model <> '' AND triage_prompt_version > 0)),
    CONSTRAINT owner_utterances_corrected_has_time CHECK ((corrected = '') = (corrected_at IS NULL))
);

-- Reading a window in order, and the pruning of rows older than the retention.
CREATE INDEX IF NOT EXISTS owner_utterances_at ON owner_utterances (at, id);
