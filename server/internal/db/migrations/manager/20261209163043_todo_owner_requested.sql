-- Hub-verified owner-request provenance and explicit priority-override guard (#26979).
-- Existing rows default to false for full backward compatibility.
ALTER TABLE todos ADD COLUMN IF NOT EXISTS owner_requested boolean NOT NULL DEFAULT false;
ALTER TABLE todos ADD COLUMN IF NOT EXISTS owner_priority_override boolean NOT NULL DEFAULT false;
