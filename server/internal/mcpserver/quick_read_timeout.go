package mcpserver

import (
	"context"
	"time"
)

// DefaultQuickReadTimeout is the ceiling for read-only knowledge-base lookups. The
// general CallTimeout also covers hours-long human waits; a stalled indexed query
// should instead fail fast with a result the model can safely retry or narrow.
const DefaultQuickReadTimeout = 60 * time.Second

// quickReadTimeout is a variable so tests can expire the path without waiting a minute.
var quickReadTimeout = DefaultQuickReadTimeout

// quickKBReadTools contains only pure read-only query/status tools. kb_relations is
// deliberately absent: it mutates relation edges and sits behind the KBWrite guard.
// Writes, history plan controls, human interactions and long-running jobs also stay on CallTimeout.
var quickKBReadTools = map[string]struct{}{
	"kb_search":         {},
	"kb_get":            {},
	"kb_list":           {},
	"kb_graph":          {},
	"kb_agent_search":   {},
	"kb_agent_read":     {},
	"kb_folder_search":  {},
	"kb_folder_read":    {},
	"kb_history_status": {},
}

// withToolCallTimeout applies the short read-only ceiling only to the explicit KB
// query set. context.WithTimeout still honors an earlier parent deadline, so a
// client cancellation or a shorter outer deadline always wins.
func withToolCallTimeout(parent context.Context, name string) (context.Context, context.CancelFunc, bool) {
	if _, ok := quickKBReadTools[name]; ok {
		ctx, cancel := context.WithTimeout(parent, quickReadTimeout)
		return ctx, cancel, true
	}
	ctx, cancel := context.WithTimeout(parent, CallTimeout)
	return ctx, cancel, false
}

// quickKBTimeoutText is deliberately distinct from the node-unreachable message: the
// request may already have been sent, but a read-only query has no side effects to check.
func quickKBTimeoutText(name string) string {
	return "Persona knowledge lookup " + name + " timed out before returning. This is a read-only query timeout, " +
		"not the node-unreachable error; no result was received. Retrying is safe because the query does not change " +
		"state. Try a narrower search or check the knowledge service before treating the answer as absent."
}
