// Package outboundhook is the bounded, fail-open dispatcher for the neutral
// outbound hook contract defined in internal/outboundhookwire.
//
// Core asks independent providers (registered through the wire Provider
// interface) to prepare outbound text and to observe delivery. This package
// owns the orchestration around those calls: registration, per-provider
// budgets, worker isolation, panic recovery and sanitized fault logging. The
// DTOs, enumerations and Provider interface themselves live in
// outboundhookwire (contract layer) so Core and extensions can depend on them
// without pulling in goroutines, timers or logging.
//
// Invariants:
//
//   - A hook never blocks a send. Every provider call runs under an independent
//     bounded timeout and any timeout, error or panic is logged (as a fixed
//     classification only) and bypassed.
//   - Prepare returns candidates only. The caller decides whether a candidate
//     is adopted through the existing visible-write validation; this package
//     never writes, sends or mutates anything itself.
//   - Observe is best effort and asynchronous. A failing observer never affects
//     the caller or another provider.
//
// The provider identity is resolved once at registration and cached; failure
// and timeout paths never re-enter provider code to read it. Fault logs carry
// only the cached provider id and a bounded type classification, never the
// untrusted error or panic text, which can echo outbound content.
//
//persona:layer application
package outboundhook
