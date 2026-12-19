// Package attentionmetrics is the read-only owner-attention projection for the Overview.
// It combines existing confirmation outcomes, todo closures and decisions, acceptance asks,
// reopen work events and reconcile proposals from the manager store. Push delivery stays in the hub;
// the web independently merges GET /api/v1/push/stats/daily into this manager projection.
// It performs no writes, imports neither the assistant root nor the hub, and returns partial
// data with explicit source coverage when an optional or unavailable store cannot be read.
//
//persona:layer application
package attentionmetrics
