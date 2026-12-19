-- Add ModeChangeRuntimeObserved to session_mode_changes_kind_check: the node reports a runtime's observed effective
-- mode when it differs from the requested mode (server/internal/devices/mode_changes.go). No actor asked for that
-- change, so actor_kind stays empty. NOT VALID keeps existing historical rows unchecked, as before.
ALTER TABLE session_mode_changes
    DROP CONSTRAINT IF EXISTS session_mode_changes_kind_check,
    ADD CONSTRAINT session_mode_changes_kind_check
        CHECK (kind IN ('set', 'restart_done', 'restart_failed', 'restart_dropped', 'runtime_observed')) NOT VALID;
