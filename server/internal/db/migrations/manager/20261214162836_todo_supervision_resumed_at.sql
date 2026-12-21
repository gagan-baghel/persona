-- Expand-only: when a supervised task's agent started a new turn after its work was judged or reviewed (#10839).
-- Nullable so N-1 managers continue reading and writing todo_supervision unchanged.
ALTER TABLE todo_supervision ADD COLUMN IF NOT EXISTS resumed_at timestamptz;
