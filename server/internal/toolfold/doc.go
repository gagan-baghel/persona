// Package toolfold decides which Persona MCP tools a conversation keeps direct and which it reaches through the
// folding meta-tools (tracked in issue #23568).
//
// It is a pure, standard-library decision library: callers (the assistant manager today, the MCP server in later
// stages) supply the ordered tool names and per-tool sizes and apply the returned marks. The package imports no
// contract, assistant or effectful package, so the manager and personad mcp can share one policy.
//
// The legacy loading tables and the withToolLoading special cases moved here verbatim from
// server/internal/assistant/tool_loading.go: with the assistant.tool_folding switch off (the default) Decide
// reproduces that rule mark for mark, which the table-driven golden tests pin. The scene core tables are the
// folding cores; their byte budgets and the high-sensitivity exclusion table are pinned by tests in this package.
//
// The domain ratchets give a newly declared library zero room for exported records or named primitive types, so the
// closed sets (Scene, Sensitivity) are struct values with an unexported field and the data carriers (Input, Plan,
// Entry) are built through constructors and read through methods. The behavior and the wire-facing names are the
// ones the design specifies.
//
//persona:layer library
package toolfold
