// Package hostmodule fences host module execution to an enabled extension,
// its active generation and its current grants. A Guard starts disabled, owns
// no storage and is not wired into the manager until a later opt-in change.
//
//persona:layer application
package hostmodule
