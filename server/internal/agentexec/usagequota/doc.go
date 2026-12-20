// Package usagequota holds the machine-local quota-window collection state machine shared by the
// node's agent launchers: the window time math (reset/staleness/ordering), the provider wire
// parsers for Claude Code, Codex and the generic local usage files, the account aggregation and
// deduplication rules, the refresh/probe debounce decisions and the quota-scope keys.
//
// It is a pure library: it reads only the strong proto value types and standard-library data and
// performs no process, filesystem, network or clock effect. The node root owns the *Node-coupled
// orchestration, the locks and the persistence and delegates every decision here. The Antigravity
// wire parsing lives in the sibling agentexec/agy/quota package; this package keeps the cross-source
// account reconciliation that state machine needs.
//
//persona:layer library
package usagequota
