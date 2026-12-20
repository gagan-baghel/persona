// Package localext converges the Node-local extension surface domain under
// Plan X+ (tracking issue #33387, W8-1b): the skill catalog/mention/import
// cores, the MCP discovery catalog and caller-cwd core, plugin identity and
// program validation, and the memory card/merge/dream pure cores. It absorbs
// the former one-off node/mcpcatalog and node/memoryselect micro-packages and
// the clearest-boundary pure/read-only logic that used to live as flat files in
// the node root.
//
// The package is a flat coarse domain: its functions and value types are plain
// logic over injected paths, readers and wire contracts. The *Node-coupled
// process, lock, RPC and host-IO orchestration stays in the node root, which
// calls this package through its exported API and keeps thin lowercase
// wrappers so existing callers and white-box tests behave exactly as before.
// This is a pure move: wire structs, validation rules and behavior are
// unchanged.
//
//persona:layer library
package localext
