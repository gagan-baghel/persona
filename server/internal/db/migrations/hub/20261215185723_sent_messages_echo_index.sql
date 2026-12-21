-- Add partial index for per-machine sent_messages echo recovery (#33012).
CREATE INDEX IF NOT EXISTS sent_messages_machine_echo_created ON sent_messages (machine_id, created_at) WHERE echo IS NOT NULL;
