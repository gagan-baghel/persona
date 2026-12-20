-- Expand prepared_approvals lifecycle for async composing reservations, explicit
-- same-origin withdrawal, and same-origin pending-only message_send coalescing.
-- Valid state values correspond to db.PreparedApproval* constants.
ALTER TABLE prepared_approvals
    DROP CONSTRAINT IF EXISTS prepared_approvals_state_check,
    ADD CONSTRAINT prepared_approvals_state_check CHECK (
        state IN (
            'composing', 'pending', 'executing',
            'completed', 'denied', 'cancelled', 'withdrawn', 'expired', 'failed'
        )
    );

ALTER TABLE prepared_approvals
    ADD COLUMN IF NOT EXISTS logical_machine TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS logical_session TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS target_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS draft_payload_hash TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS outbound_event_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS send_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS withdraw_reason TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS prepared_approvals_composing
    ON prepared_approvals (updated_at)
    WHERE state = 'composing';

CREATE INDEX IF NOT EXISTS prepared_approvals_origin_active
    ON prepared_approvals (logical_machine, logical_session, created_at DESC)
    WHERE family = 'assistant.message_send' AND state IN ('composing', 'pending');

CREATE INDEX IF NOT EXISTS prepared_approvals_coalesce
    ON prepared_approvals (logical_machine, logical_session, target_key, draft_payload_hash)
    WHERE family = 'assistant.message_send' AND state IN ('composing', 'pending') AND draft_payload_hash <> '';

CREATE INDEX IF NOT EXISTS prepared_approvals_send_id
    ON prepared_approvals (logical_machine, logical_session, send_id)
    WHERE family = 'assistant.message_send' AND send_id <> '';
