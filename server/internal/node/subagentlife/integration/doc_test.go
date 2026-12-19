// Package integration holds end-to-end subagent lifecycle tests that import
// internal/node. Keeping them here avoids growing internal/node's root test
// footprint while exercising the full Node RPC and headless Claude process seam.
//
//persona:layer testkit
package integration
