package skillimport

// The skill import's test hooks (#7891): what only the root's tests take of the component, because those tests still
// run the tool through the whole Service (its tools, its cards and the fake hub's node). Each goes when the last root
// test that uses it moves into this package (docs/server/architecture.md "The assistant root package"). The
// component's own code and tests keep its unexported names; a hook production code could name by accident can never be
// deleted.

// ImportInput is the tool's arguments (and POST /api/v1/skills/import's body), which a root test sends.
type ImportInput = skillImportInput

// ImportOutput is the tool's answer (and the route's), which a root test reads.
type ImportOutput = skillImportOutput
