-- Add supporting indexes for recurring manager rollups, pruning, outbox trimming,
-- work-event queries, and per-machine echo recovery (#33012).
CREATE INDEX IF NOT EXISTS machine_usage_rolled ON machine_usage (ts) WHERE step = 600;
CREATE INDEX IF NOT EXISTS machine_metrics_ts ON machine_metrics (ts);
CREATE INDEX IF NOT EXISTS manager_outbox_kind_seq ON manager_outbox (kind, seq DESC);
CREATE INDEX IF NOT EXISTS session_work_events_kind_at_id ON session_work_events (kind, at, id);
CREATE INDEX IF NOT EXISTS sent_messages_machine_echo_created ON sent_messages (machine_id, created_at) WHERE echo IS NOT NULL;
