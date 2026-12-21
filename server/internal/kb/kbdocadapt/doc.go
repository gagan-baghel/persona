// Package kbdocadapt is the thin Core-side adapter that binds the internal kb
// KBDoc use cases to the coarse-grained kbdoc contract in sdk/go/kbdoc.
//
// It forwards the six use cases one-for-one to *kb.KBDoc and owns no
// transaction, lock, journal or recovery logic: those stay in internal/kb (the
// recMu -> meetMu -> recFilesMu -> metaMu order, the undo journal and crash
// recovery). It is a side-effect-free forwarding binding over the legacy,
// not-yet-declared internal/kb package, so it is classified library (the same
// slot as assistant/kbgraph and assistant/inboxcontext); the formal adapter
// layer is reserved for declared cores and its adapter-no-application rule
// cannot accept the undeclared kb.
//
// The adapter depends only on the public sdk/go/kbdoc contract and internal/kb.
// Its method set satisfies the matching store surface of any optional feature
// structurally; such a feature's composition root keeps the compile-time
// interface assertion, so Core never imports a feature package.
//
//persona:layer library
package kbdocadapt
