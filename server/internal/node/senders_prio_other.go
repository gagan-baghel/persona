//go:build !darwin && !linux

package node

// lowerThreadPriority: no thread priority is set here.
func lowerThreadPriority() bool { return false }
