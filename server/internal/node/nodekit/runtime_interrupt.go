package nodekit

// InterruptParams are the parameters the node sends a runtime for session.interrupt. A person's Stop
// (interactive) may be acknowledged before the turn ends; programmatic callers omit the field and keep
// the runtime's full settle wait, as older runtimes read the field's absence.
func InterruptParams(sessionID string, interactive bool) map[string]any {
	params := map[string]any{"session_id": sessionID}
	if interactive {
		params["interactive"] = true
	}
	return params
}

// InterruptAnswer is the node's answer to a runtime's session.interrupt: the runtime's error, a settled
// turn, or an acknowledged cancel that is still unwinding.
func InterruptAnswer(err error, settled bool) any {
	if err != nil {
		return nil
	}
	if settled {
		return map[string]any{"ok": true, "settled": true}
	}
	return map[string]any{"ok": true, "state": "cancelling"}
}

// CancelledTurnEnds reports whether a companion status ends a turn whose cancel was acknowledged.
// A working status still belongs to the unwinding turn; any other status says the turn is gone.
func CancelledTurnEnds(cancelled, workingOrBlocked bool) bool {
	return cancelled && !workingOrBlocked
}
