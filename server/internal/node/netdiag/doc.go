// Package netdiag converges the Node network and machine-diagnostics domain
// under Plan X+ (tracking issue #33387, W8-1c). It holds the low-coupling,
// read-only and pure logic that used to live as flat node-root files or in the
// one-off node/machdiag and node/tailcatnode micro-packages:
//
//   - local port inventory, listener/proc parsing and platform port readers;
//   - system/shell proxy resolution, URL/no-proxy validation and dead-proxy
//     pruning;
//   - exposed-port persistence and normalization;
//   - loopback tunnel state and the tailcat endpoint reader;
//   - machine health snapshots, health-deny rules and change rendering;
//   - the read-only doctor check library and generated-config checks;
//   - the bounded machine diagnosis / cache-cleanup catalog.
//
// The parsers and rules are plain functions over injected readers and are
// tested on every OS; the *Node-coupled watchers, RPC and launch wiring stay in
// the node root and call this package through its exported API. This is a
// pure move: wire structs and behavior are unchanged.
//
//persona:layer library
package netdiag
