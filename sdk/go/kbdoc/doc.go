// Package kbdoc defines the domain-neutral document and bounded-asset shapes
// shared by a knowledge-base commit port, its Core implementation and any
// extension that calls it in process.
//
// It holds only value types, closed string enumerations, size and count bounds
// and stateless validation. It declares no interfaces and no host paths: a
// logical asset id is the only handle callers ever see. The commit, lock order,
// undo journal and persistence stay in the Core; the values here describe the
// request and receipt, not where bytes live.
//
// Error code literals match the wire KB error codes (sdk/go/wire KBErrorCode*);
// the adapter maps kbdoc codes to them directly, so this package stays
// standard-library only.
//
//persona:layer contract
package kbdoc
