-- AddSessionModeChange in server/internal/db/session_mode_changes.go inserts ModeChangeSet,
-- ModeChangeRestartDone, ModeChangeRestartFailed or ModeChangeRestartDropped, all defined there.
-- recordModeSet in server/internal/devices/mode_changes.go records the authenticated actor for a mode pick
-- or plan answer. modesActor in server/internal/hub/devices_calls.go constructs 'device', 'hub' or 'extension'.
-- AssistantModeActor in server/internal/devicewire/sharing.go constructs 'assistant'.
-- onModeRestart in server/internal/devices/mode_changes.go leaves ActorKind empty, matching the SQL default.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE session_mode_changes
    DROP CONSTRAINT IF EXISTS session_mode_changes_kind_check,
    DROP CONSTRAINT IF EXISTS session_mode_changes_actor_kind_check,
    ADD CONSTRAINT session_mode_changes_kind_check
        CHECK (kind IN ('set', 'restart_done', 'restart_failed', 'restart_dropped')) NOT VALID,
    ADD CONSTRAINT session_mode_changes_actor_kind_check
        CHECK (actor_kind IN ('', 'device', 'hub', 'extension', 'assistant')) NOT VALID;
