package sample

// The sample component's test hooks: what only the root's integration tests take of the component's state, because
// those tests still run it through the whole Service. A hook is a debt of the move, not part of the component's
// surface: each one goes when the last root test that uses it moves into this package (docs/server/architecture.md "The
// assistant root package").
//
// Archguard's componentHooks row counts what this file declares and only lets the count fall, so set the row to the
// hooks written here as they are written, and lower it as they go. A hook's name is the component's own: a name
// production code could use by accident can never be deleted.
