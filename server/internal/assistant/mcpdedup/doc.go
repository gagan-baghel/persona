// Package mcpdedup provides persistent, concurrency-safe deduplication for node
// mcp.call operations keyed by (machine, session, op_id). It coordinates local
// single-flight execution, durable claim/finish/forget persistence, post-restart
// late-finish waiting across hub/manager slot switches, and TTL expiration.
//
//persona:layer library
package mcpdedup
