-- A hub that starts marks the client operations left pending unknown (RecoverClientOps): their executor went away.
-- Behind the hub edge the executor may still be running in the slot being switched away from, and finish after the
-- next slot started; recovered_at marks the receipts the start made unknown, so that slot can still write the result
-- it got (FinishClientOp) instead of the operation staying unknown for good. Expand-only: a nullable column an older
-- hub neither reads nor writes.
ALTER TABLE client_ops ADD COLUMN IF NOT EXISTS recovered_at timestamptz;
