-- The Task Workspace's side of the triage of the owner's words (docs/assistant/owner-utterances.md "Triage", #22829;
-- the design is docs/design/proposals/owner-utterances.md, sections 6.3 and 7): which task each line of
-- owner_utterances is attached to, and the tasks the triage opened. Both are keyed by the Task Kernel's task id (the
-- todos id) as agreed in #19908. New tables and two partial indexes only: no existing column changes, and a fresh
-- database gets no rows.

-- One task per line. The line's row going (the queue's retention, a deleted conversation) takes the link along, so the
-- owner's words never outlive the queue's rules here; a task deleted through the Task Kernel is not held up by it, and
-- the triage prunes links to tasks that are gone.
CREATE TABLE IF NOT EXISTS task_workspace_utterances (
    utterance_id bigint PRIMARY KEY REFERENCES owner_utterances (id) ON DELETE CASCADE,
    task_id      text NOT NULL CHECK (task_id <> '' AND octet_length(task_id) <= 200),
    -- who attached it: the triage, or the owner's own correction (which a later triage never overwrites)
    attached_by  text NOT NULL
        CONSTRAINT task_workspace_utterances_by_check CHECK (attached_by IN ('triage', 'owner')),
    -- the line opened the task (a new task the triage created for it)
    opened       boolean NOT NULL DEFAULT false,
    at           timestamptz NOT NULL
);

-- The lines of one task, newest first.
CREATE INDEX IF NOT EXISTS task_workspace_utterances_task ON task_workspace_utterances (task_id, at);

-- One row per task the triage opened: new until the owner has seen it, and the lane (an Agent's session) it was opened
-- in, empty when none. The progress conversation (step 5 of #22393) adds its rolling progress here.
CREATE TABLE IF NOT EXISTS task_workspace_tasks (
    task_id            text PRIMARY KEY CHECK (task_id <> '' AND octet_length(task_id) <= 200),
    opened_by_words_at timestamptz NOT NULL,
    seen_at            timestamptz,
    lane_machine_id    text NOT NULL DEFAULT '',
    lane_session_id    text NOT NULL DEFAULT '',
    CONSTRAINT task_workspace_tasks_lane_whole CHECK ((lane_machine_id = '') = (lane_session_id = ''))
);

-- The triage reads the pending lines newest first, and the owner's latest corrections.
CREATE INDEX IF NOT EXISTS owner_utterances_pending ON owner_utterances (at DESC, id DESC) WHERE triage_state = 'pending';
CREATE INDEX IF NOT EXISTS owner_utterances_corrected ON owner_utterances (corrected_at DESC) WHERE corrected <> '';
