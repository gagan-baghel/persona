ALTER TABLE todo_context_handoffs ADD COLUMN IF NOT EXISTS metadata jsonb NOT NULL DEFAULT '{}';
