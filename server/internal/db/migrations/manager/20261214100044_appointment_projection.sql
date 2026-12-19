-- Phase A: the expected reminder ID survives ON DELETE SET NULL on todo_id.
-- An empty ID means explicitly standalone. NULL means the writer predates this marker.
ALTER TABLE todo_appointments ADD COLUMN IF NOT EXISTS projected_todo_id text;
