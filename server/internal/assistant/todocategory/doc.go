// Package todocategory owns the deterministic rule classification engine for to-do categories: compiled
// keyword/pattern/project/repository/origin rules, their rank order and the signal matching. It is a pure
// library extracted from the assistant root package (PR-D2 Orca B1 line ratchet); the root keeps type aliases
// and thin wrappers so the category book, routes and tests keep their names.
//
//persona:layer library
package todocategory
