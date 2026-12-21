CREATE TABLE IF NOT EXISTS supervised_jobs (
    id                   text PRIMARY KEY,
    supervisor_id        text NOT NULL,
    todo_id              text NOT NULL DEFAULT '',
    title                text NOT NULL,
    probe_kind           text NOT NULL
                         CHECK (probe_kind IN ('builtin', 'extension_rpc', 'extension_read_tool')),
    probe_target         text NOT NULL,
    probe_spec           jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(probe_spec) = 'object'),
    poll_interval_sec    int NOT NULL DEFAULT 60
                         CHECK (poll_interval_sec BETWEEN 30 AND 900),
    step_timeout_sec     int NOT NULL DEFAULT 900
                         CHECK (step_timeout_sec BETWEEN 60 AND 86400),
    max_rest_sec         int NOT NULL DEFAULT 86400
                         CHECK (max_rest_sec BETWEEN 300 AND 604800),
    escalate_after_sec   int NOT NULL DEFAULT 1800
                         CHECK (escalate_after_sec BETWEEN 300 AND 86400),
    require_cursor_move  boolean NOT NULL DEFAULT true,
    enabled              boolean NOT NULL DEFAULT true,
    dedup_key text NOT NULL CHECK (dedup_key <> ''),
    shadow boolean NOT NULL DEFAULT false,
    incident_seq int NOT NULL DEFAULT 0,
    revision bigint NOT NULL DEFAULT 1,
    idle_ticks int NOT NULL DEFAULT 0,
    approved_at timestamptz,
    action_hint text NOT NULL DEFAULT '',
    observed_state       text NOT NULL DEFAULT 'unknown'
                         CHECK (observed_state IN (
                             'unknown', 'unavailable', 'running', 'resting', 'waiting_confirmation',
                             'paused', 'failed', 'completed', 'probe_error'
                         )),
    alert_state          text NOT NULL DEFAULT 'healthy'
                         CHECK (alert_state IN (
                             'healthy', 'stalled', 'waiting_confirmation', 'paused',
                             'failed', 'resting_overdue', 'probe_error', 'completed'
                         )),
    reason_code          text NOT NULL DEFAULT '',
    summary              text NOT NULL DEFAULT '',
    last_progress_at     timestamptz,
    last_cursor          text NOT NULL DEFAULT '',
    cursor_changed_at    timestamptz,
    resume_at            timestamptz,
    last_polled_at       timestamptz,
    next_poll_at         timestamptz NOT NULL DEFAULT now(),
    consecutive_probe_err int NOT NULL DEFAULT 0,
    incident_key         text NOT NULL DEFAULT '',
    incident_opened_at   timestamptz,
    last_notified_at     timestamptz,
    notify_count         int NOT NULL DEFAULT 0,
    acked_at             timestamptz,
    ack_until            timestamptz,
    ack_note             text NOT NULL DEFAULT '',
    escalated_at         timestamptz,
    completed_notified_at timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_supervised_jobs_dedup
    ON supervised_jobs(dedup_key) WHERE enabled AND observed_state <> 'completed';
CREATE INDEX IF NOT EXISTS idx_supervised_jobs_due
    ON supervised_jobs(next_poll_at) WHERE enabled AND (observed_state <> 'completed' OR completed_notified_at IS NULL);
CREATE INDEX IF NOT EXISTS idx_supervised_jobs_todo
    ON supervised_jobs(todo_id) WHERE enabled AND todo_id <> '';
