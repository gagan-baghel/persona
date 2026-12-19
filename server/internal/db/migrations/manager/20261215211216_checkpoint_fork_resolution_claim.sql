-- Checkpoint fork resolution claims (Labs: workspace_checkpoint_rewind): one resolution claims an active candidate
-- before stopping or deleting its session or worktree, so concurrent adopt and discard requests cannot destroy an
-- adopted candidate's work. New nullable/defaulted columns only: N-1 keeps reading and writing the table.
ALTER TABLE checkpoint_forks ADD COLUMN IF NOT EXISTS resolution_claim text NOT NULL DEFAULT '';
ALTER TABLE checkpoint_forks ADD COLUMN IF NOT EXISTS resolution_claimed_at timestamptz;
