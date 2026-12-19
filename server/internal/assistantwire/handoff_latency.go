package assistantwire

// The daily hand-off latency read (#22427, #22428; docs/assistant/assistant.md "Hand-off latency"): counts and seconds
// only, so a read-only session may have it (hub/readonly_sessions.go). The manager answers it (assistant/handoffstats);
// the hub relays it.
const RouteHandoffLatency = "GET /api/v1/assistant/handoff-latency"

func init() { Routes = append(Routes, RouteHandoffLatency) }
