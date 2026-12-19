// Package cardburst detects repeated permission and ask interaction storms within the same task or session,
// coalesces redundant user notifications and supervisor wakes, and trips a short-window fail-closed circuit
// breaker when a repeated pattern crosses its burst threshold.
//
// Coalescing and circuit breaking never auto-allow permissions or weaken any security gate: a tripped breaker
// denies permission or plan requests fail-closed with a clear summary so the agent stops looping and the user
// or supervisor can resolve the root cause. A permission or plan card only the owner may allow (ownercard.Approval) is
// never refused on their behalf: past the breaker threshold it stays coalesced and shown.
//
//persona:layer application
package cardburst
