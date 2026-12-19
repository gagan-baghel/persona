-- InsertHealthTell in server/internal/db/health_tell.go uses the existing 'received' default.
-- The delivery worker in server/internal/assistant/health_tell.go calls SetHealthTellResult with
-- assistantwire.HealthTellReceived (retry), HealthTellDelivered (confirmed), or HealthTellFailed
-- (expired, exhausted or an uncertain start). The constants are in server/internal/assistantwire/health_tell.go.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE health_tells
    DROP CONSTRAINT IF EXISTS health_tells_status_check,
    ADD CONSTRAINT health_tells_status_check
        CHECK (status IN ('received', 'delivered', 'failed')) NOT VALID;
