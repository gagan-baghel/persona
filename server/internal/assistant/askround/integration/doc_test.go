// Package integration holds the asker-close tests that import the assistant package (#18759). They live here, not in
// askround or the assistant root, so the root's test binary does not grow: the assistant root package only shrinks, and
// the behavior is end-to-end (a tool call closes a question to-do, the snapshot marks it, the asking conversation is or
// is not told), which is exactly what the exported Service API drives.
//
//persona:layer testkit
package integration
