-- When the current abnormal stop or unavailable interval began. This is
-- display/timer evidence; incident_opened_at remains the real notification
-- episode start used for escalation timing.
ALTER TABLE supervised_jobs ADD COLUMN stopped_at timestamptz;
