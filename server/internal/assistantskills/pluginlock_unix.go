//go:build !windows

package assistantskills

import (
	"os"
	"syscall"
)

// lockPluginRoot holds an exclusive lock on path (created when missing) until the returned function is called: one
// writer of the Agents' plugin at a time, whether the resident node or a `personad node doctor --fix` beside it.
func lockPluginRoot(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
