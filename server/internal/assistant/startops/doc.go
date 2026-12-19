// Package startops provides durable, concurrency-safe deduplication for
// POST /api/v1/assistant/conversations requests carrying X-Persona-Op-Id.
// It coordinates local single-flight execution detached from transient bus
// disconnects, durable claim/finish/forget persistence, post-restart
// late-finish waiting across manager slot switches, and 30-day retention.
//
//persona:layer library
package startops
