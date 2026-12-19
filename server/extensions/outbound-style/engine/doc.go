// Package engine contains the migrated, dependency-free outbound style
// composition pipeline: deterministic preparation, audience eligibility,
// the in-process circuit breaker, prompt rendering, model completion through
// an injected Completer, integrity guards, group-review heuristics, dialect
// residual checks and bounded anonymous telemetry.
//
// The package is pure logic plus its own Completer seam. It imports only the
// Go standard library; the extension root package supplies the hub-backed
// model completion and the wire adaptation.
//
//persona:layer library
package engine
