// Package integration drives the W2-S3 task rounds route through the real assistant.Service public surface with an
// in-memory todo store. It lives in a subpackage on purpose: the assistant root package's file/line ratchet counts
// only its own directory, so these end-to-end HTTP cases add no root test lines.
//
//persona:layer testkit
package integration
