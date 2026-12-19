//go:build unix

package readonlycmd

import "golang.org/x/sys/unix"

// dirSearchable reports whether the current process can traverse the directory
// (search/execute permission). It backs the static check that a `cd` target is
// actually enterable, so a later ';' segment cannot silently run in the old cwd
// after a deterministic permission failure.
func dirSearchable(path string) bool {
	return unix.Access(path, unix.X_OK) == nil
}
