// Package outboundcompose holds the domain-neutral outbound composition
// contracts Core keeps after the vertical engines moved to extensions: the
// closed mode/operation/enum sets, the privacy-filtered ContextPack,
// eligibility and purpose predicates shared by the hook screens, the
// authoritative document-brief airlock validation and adoption, the neutral
// write-ledger record, and the anonymous hash/model-id helpers.
//
// Tracking #34534 removed both legacy Core vertical engines: the IM style
// engine (model composer, source-diff dialect detector, group-review
// evaluator, IM telemetry records and the Chinese n-gram table) moved to the
// official outbound-style extension, and the proposal Decision Brief engine
// (generator, circuit breaker, disk telemetry sink and Core prompts/goldens)
// moved to the official proposal-brief extension. Both reach Core only
// through the neutral outbound hook dispatcher; Core still owns dispatch,
// the visible-write authoritative airlock and the I6 anonymous account ledger.
//
// The package is a pure leaf library (stdlib + visiblewrite) with zero LLM SDK
// coupling, zero network RPCs, zero exported record fields, and zero hardcoded
// vendor or extension module names.
//
//persona:layer library
package outboundcompose
