-- Older managers leave this NULL. A later default cannot identify the node that received a start.
ALTER TABLE assistant_start_ops ADD COLUMN IF NOT EXISTS target_machine_id text;
