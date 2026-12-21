// Package jobrunner dispatches due pending jobs from explicitly declared
// extension storage queues to hub on_call extension processes without a
// polling loop. Queues without dispatch: true remain pull-only, and unknown
// or expired leases are never automatically replayed.
//
//persona:layer application
package jobrunner
