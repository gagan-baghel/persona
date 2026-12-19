// Package turnresume owns the one fenced continuation of an interrupted
// foreground Claude turn on a node: the request fence, dead-process and
// transcript checks, exchange-window paging, the no-tools argv and the
// pre-write manager check. The node root reaches it through compact hooks and
// supplies the Node-only edges through the Deps interfaces.
//
//persona:layer application
package turnresume
