// Package journey derives one to-do's causal events, current topology, progress and next action from existing snapshots.
// It is pure: the manager adapter performs all reads and supplies the clock; clients localize event and action codes.
//
//persona:layer library
package journey
