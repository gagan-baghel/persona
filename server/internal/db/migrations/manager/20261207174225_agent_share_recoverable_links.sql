-- Store share capability tokens encrypted at rest for owner-only link recovery,
-- and allow legacy hash-only shares to issue an additional copyable token while
-- keeping their original link valid until expiry or revocation.
ALTER TABLE agent_shares
 ADD COLUMN IF NOT EXISTS token_sealed text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS secondary_token_hash text UNIQUE CHECK (secondary_token_hash IS NULL OR length(secondary_token_hash) = 64);
