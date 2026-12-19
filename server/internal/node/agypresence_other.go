//go:build !linux && !darwin

package node

import (
	"context"
	"runtime"
)

// agyPresenceLocks leaves the terminal's conversation unknown on platforms without an open-file probe.
func agyPresenceLocks(context.Context, int) string { return "" }

// agyOpenFiles reads nothing on platforms without an open-file probe: no agy counts as having a conversation open.
func agyOpenFiles(context.Context, int) ([]string, bool) { return nil, true }

// Windows can use a Toolhelp process snapshot to establish exit without taking the file lock (agyexited.go).
// Keep a stat error distinct from a file whose lock cannot be inspected on this platform.
func agyPresenceLockState(path string) agyLockState {
	_, state := agyPresenceFile(path)
	if state == agyLockUnprobed && runtime.GOOS != "windows" {
		return agyLockUnknown
	}
	return state
}

// agyPresenceLockStates is agyPresenceLockState for each of paths.
func agyPresenceLockStates(paths []string) []agyLockState {
	states := make([]agyLockState, len(paths))
	for i, path := range paths {
		states[i] = agyPresenceLockState(path)
	}
	return states
}
