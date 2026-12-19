// Package lifecycle owns the independent review and expiry clocks for assistant to-dos. It observes and repairs
// bookkeeping only; closing an item still goes through the existing decision and to-do paths.
//
//persona:layer application
package lifecycle
