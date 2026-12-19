//go:build !unix

package osproc

import (
	"os"
	"syscall"
)

// SealInherited does nothing outside Unix: on Windows Go starts a child with only the handles it lists for it, and
// there is no socket activation.
func SealInherited() {}

func TakeListenerFiles() ([]*os.File, string) { return nil, "" }

func ExecKeepingListeners(path string, argv, env []string, _ []*os.File, _ string) error {
	return syscall.Exec(path, argv, env)
}
