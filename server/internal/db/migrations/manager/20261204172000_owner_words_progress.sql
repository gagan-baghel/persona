-- What the progress conversation writes (docs/assistant/owner-utterances.md "Progress", #22923; the design is
-- docs/design/proposals/owner-utterances.md, sections 6.2, 6.3 and 8): per line of the owner's words, what an Agent did
-- with it as a progress run's model read it (utterance_responses, the core's); per task, its rolling progress
-- (task_workspace_tasks, the Task Workspace's, #22829). A new table, new columns with defaults, and one column that
-- may now be empty: no existing value changes, and a fresh database gets no rows.

-- One response per line: the latest run's. It goes with its line (the queue's retention, a deleted conversation).
CREATE TABLE IF NOT EXISTS utterance_responses (
    utterance_id bigint PRIMARY KEY REFERENCES owner_utterances (id) ON DELETE CASCADE,
    summary      text NOT NULL CHECK (summary <> '' AND char_length(summary) <= 600),
    -- the model's word for where the line stands, used only to order what the owner is shown
    kind         text NOT NULL
        CONSTRAINT utterance_responses_kind_check CHECK (kind IN ('waiting_on_you', 'working', 'answered', 'no_answer', 'settled')),
    -- what the run read for it: the sessions and how far
    basis        jsonb NOT NULL DEFAULT '{}'::jsonb
        CONSTRAINT utterance_responses_basis_object CHECK (jsonb_typeof(basis) = 'object'),
    run_id       text NOT NULL CHECK (run_id <> '' AND octet_length(run_id) <= 100),
    model        text NOT NULL DEFAULT '' CHECK (char_length(model) <= 200),
    updated_at   timestamptz NOT NULL
);

-- A task the triage only attached lines to gets a progress row too, so a row no longer means the triage opened it:
-- opened_by_words_at is empty for such a row. The triage's own writes and reads are unchanged.
ALTER TABLE task_workspace_tasks ALTER COLUMN opened_by_words_at DROP NOT NULL;

-- The task's rolling progress as the latest run's model wrote it: a summary, its state ('' for none yet), what it is
-- stuck on or waits for, when, and which run.
ALTER TABLE task_workspace_tasks
    ADD COLUMN IF NOT EXISTS progress_summary text NOT NULL DEFAULT '' CHECK (char_length(progress_summary) <= 1000),
    ADD COLUMN IF NOT EXISTS progress_state   text NOT NULL DEFAULT ''
        CONSTRAINT task_workspace_tasks_progress_state_check CHECK (progress_state IN ('', 'working', 'waiting_on_you', 'done_for_review', 'stuck')),
    ADD COLUMN IF NOT EXISTS progress_on      text NOT NULL DEFAULT '' CHECK (char_length(progress_on) <= 300),
    ADD COLUMN IF NOT EXISTS progress_at      timestamptz,
    ADD COLUMN IF NOT EXISTS progress_run     text NOT NULL DEFAULT '' CHECK (octet_length(progress_run) <= 100);

ALTER TABLE task_workspace_tasks ADD CONSTRAINT task_workspace_tasks_progress_whole
    CHECK ((progress_state = '') = (progress_at IS NULL) AND (progress_state = '') = (progress_summary = ''));
