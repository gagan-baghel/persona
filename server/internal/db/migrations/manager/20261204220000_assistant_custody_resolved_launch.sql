-- Persist the canonical launch.ResolvedLaunch snapshot on each custody record so child spawns,
-- continuations, and supervision inspect the exact resolved execution spec and authority.
ALTER TABLE assistant_custody
    ADD COLUMN IF NOT EXISTS resolved_launch jsonb;
