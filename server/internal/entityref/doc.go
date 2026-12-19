// Package entityref implements Persona Core's dual-channel entity presentation and two-layer
// sub-agent handoff primitives.
//
// Every referenced entity separates its human-facing display channel (verified display name and
// clickable URL) from its machine channel (exact tool identifier, ID role, and provenance).
// Identifiers carry an explicit id_role distinguishing opaque internal_key values from
// human_reference values such as PR numbers or issue keys:
//   - Human-facing projections render verified names and clickable links first and never append
//     opaque internal_key values when a human name or link exists.
//   - When both display name and URL are absent for an internal_key, ProjectHuman emits the
//     explicit anti-hallucination form "unnamed <kind>, id <id>" so callers and models never
//     fabricate a name.
//
// Sub-agent handoffs use HandoffPayload to keep human_summary prose separate from structured
// refs[], allowing human-facing aggregators to render display-first links while worker and
// verification agents consume exact machine identifiers and provenance.
//
// This package imports only the Go standard library. Its closed sets (IDRole, EntityKind,
// ProvenanceSource) are comparable struct values with unexported fields, and its data types
// (Ref, HandoffPayload) are constructed through validating constructors and read through
// methods, keeping domain-layer exported-record and named-primitive counts at zero.
//
//persona:layer library
package entityref
