package devicewire

import (
	"encoding/json"
	"regexp"
	"sync"
)

// ShareCreationLog emits local diagnostic outcomes, not a wire DTO or a durable
// acknowledgement. Callers supply static step/result codes, never error text.
func ShareCreationLog(logf func(string, ...any), session, step, result string) {
	ShareCreationLogWithReason(logf, session, step, result, "")
}

// ShareCreationLogWithReason emits ShareCreationLog with an optional static
// failure reason from creationFailureReasons (#21106). Arbitrary error strings
// are rejected so private text never enters local logs.
func ShareCreationLogWithReason(logf func(string, ...any), session, step, result, reason string) {
	if logf == nil || !creationLogCodes[step][result] {
		return
	}
	if session == "" {
		session = "pending"
	} else if !creationLogSession().MatchString(session) {
		session = "invalid"
	}
	if reason != "" && !creationFailureReasons[reason] {
		reason = ""
	}
	raw, _ := json.Marshal(struct {
		Session string `json:"session_id"`
		Step    string `json:"step"`
		Result  string `json:"result"`
		Reason  string `json:"reason,omitempty"`
	}{session, step, result, reason})
	logf("share_creation %s", raw)
}

// ClassifyCreationFailureCode maps an RPC error code and transport outcome flags
// onto a static allowlisted creation-log reason. Unlisted codes fall back to
// static categories so raw text is never echoed into diagnostic logs.
func ClassifyCreationFailureCode(code string, timedOut, canceled, closed bool) string {
	switch code {
	case "cancelled":
		return "rpc_cancelled"
	case "timeout":
		return "rpc_timeout"
	}
	if code != "" {
		if creationFailureReasons[code] {
			return code
		}
		return "runtime_error"
	}
	switch {
	case timedOut:
		return "rpc_timeout"
	case canceled:
		return "rpc_cancelled"
	case closed:
		return "runtime_away"
	default:
		return "start_error"
	}
}

var creationFailureReasons = map[string]bool{
	"agy_pool_full":             true,
	"agy_upgrading":             true,
	"agy_cold_start_timeout":    true,
	"agy_start_timeout":         true,
	"agy_incompatible":          true,
	"agy_mcp_unavailable":       true,
	"agy_companion_offline":     true,
	"rpc_timeout":               true,
	"rpc_cancelled":             true,
	"runtime_away":              true,
	"runtime_error":             true,
	"engine_missing":            true,
	"launcher_missing":          true,
	"launcher_incompatible":     true,
	"launcher_kind_missing":     true,
	"readonly_unsupported":      true,
	"open_elsewhere":            true,
	"directory_untypable":       true,
	"shell_waiting":             true,
	"start_line_rejected":       true,
	"agent_start_stalled":       true,
	"codex_not_logged_in":       true,
	"claude_not_logged_in":      true,
	"bad_request":               true,
	"workspace_busy":            true,
	"workspace_start_in_flight": true,
	"workspace_session_active":  true,
	"start_error":               true,
}

// Production session IDs are bare UUIDs or runtime-prefixed UUIDs (for example desktop-agy-<uuid>, agy-<uuid>,
// codex-<uuid>). Synthetic IDs are useful to isolated tests. Other identifiers are deliberately not copied into
// diagnostic logs. Compiled on first use, not whenever a program that links the contract starts (a hook, #5239).
// A contract depends on the standard library only, so not internal/lazyre.
var creationLogSession = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^(?:(?:(?:desktop-)?(?:agy|codex|claude|traex|opencode|pi|t3code)-)?[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}|synthetic-[a-z0-9_-]{1,64})$`)
})

var creationLogCodes = map[string]map[string]bool{
	"manager_prepare": {
		"intent_created": true, "store_unavailable": true, "caller_unbound": true, "caller_not_device": true,
		"authority_missing": true, "authority_stale": true, "resume_skipped": true,
		"capability_missing": true, "prepare_error": true,
	},
	"node_reply":      {"receipt_match": true, "receipt_mismatch": true, "receipt_missing": true, "receipt_not_requested": true, "start_failed": true},
	"node_receipt":    {"state_updated": true, "start_failed": true, "resume_skipped": true, "receipt_not_requested": true, "identity_missing": true, "identity_conflict": true, "persist_unavailable": true},
	"node_notify":     {"sent_unacknowledged": true, "peer_unavailable": true, "send_error": true},
	"manager_persist": {"received_with_receipt": true, "received_without_receipt": true, "committed_with_receipt": true, "committed_without_receipt": true, "store_error": true, "store_unavailable": true, "invalid_state": true},
}
