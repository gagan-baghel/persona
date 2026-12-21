// Package remotedriver adapts one hello'd runtime.sock connection into the
// agentexec capability contracts. One Driver serves one connection: the node
// injects a Conn backed by its runtimeConn, and W7-2c registers the Driver's
// capability tables in the process agentexec.Registry after hello and removes
// them on disconnect.
//
// The package never imports internal/node, so it stays unit-testable and the
// dependency points inward at the agentexec contracts plus proto types.
//
//persona:layer library
package remotedriver
