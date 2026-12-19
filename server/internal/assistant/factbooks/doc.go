// Package factbooks owns the owner-set managed factbook configuration and its write policy for the assistant root
// package's entries RPC: validating and normalizing the assistant.factbooks setting and deciding whether an
// authenticated extension may self-write a book. It is pure policy with no IO, clock or model access; the atomic
// ledger transaction lives in server/internal/db and the RPC wiring stays in package assistant.
//
// The hub treats factbook contents as a generic mirror envelope: this package validates the book configuration and
// the writer policy only. It defines no fact ontology, slot semantics, validity interpretation or settlement rules.
//
//persona:layer library
package factbooks
