-- Expand-only: an agent may declare a bounded quiet window in report_to_supervisor
-- ("no output until <time>"); the stalled/stuck watch stays quiet inside it. The server
-- caps one declaration and the cumulative silence per work round. quiet_since records the
-- first declaration of the renewal chain so the cumulative cap survives a restart.
-- Nullable so N-1 managers continue reading and writing todo_supervision unchanged.
ALTER TABLE todo_supervision ADD COLUMN IF NOT EXISTS quiet_until timestamptz;
ALTER TABLE todo_supervision ADD COLUMN IF NOT EXISTS quiet_since timestamptz;
