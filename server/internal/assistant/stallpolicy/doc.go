// Package stallpolicy holds the pure rules that decide when a supervised task's
// stall/stuck watch may speak: the bounded quiet window an Agent declares, the
// per-round cumulative cap on renewals, and the round-anchored deadline used for
// a deadline the hub derived from an estimate.
//
// The package is free of the assistant root package's types; the root maps its
// Todo/Supervision/Plan values into the small inputs here.
//
//persona:layer library
package stallpolicy
