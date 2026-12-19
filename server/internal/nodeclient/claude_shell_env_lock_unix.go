//go:build !windows

package nodeclient

import (
	"os"
	"syscall"
)

// lockAssistantShellEnv serializes SessionStart hooks that share a session env file.
// The lock lives beside the file because atomic replacement changes the env file's inode.
func lockAssistantShellEnv(path string) (func(), error) {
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
