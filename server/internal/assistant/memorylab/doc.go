// Package memorylab computes deterministic, read-only memory quality reports
// from local replay bundles for Agent operators and repository maintainers.
// Replay inputs carry byte counts and effect labels rather than memory text.
// The package performs no network or model calls.
//
// Label coverage is labeled injections divided by all injections. Hit, unused,
// and pollution rates use labeled injections as their denominator, so unlabeled
// entries never count as unused. Pollution combines wrong and contradictory
// entries. Bytes per useful divides all injected bytes by useful entries and is
// zero when there are none. Outcome proxy reports task acceptance separately;
// it is never a memory hit rate.
//
//persona:layer library
package memorylab
