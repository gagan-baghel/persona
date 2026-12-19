package fslock

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// LockFile opens or creates path and acquires an exclusive byte-range lock until the returned unlock func runs.
func LockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{}); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{})
		_ = f.Close()
	}, nil
}

// LockDir acquires an exclusive lock inside dir using windowsLockName (default ".lock" when empty),
// because Windows cannot lock directory handles directly.
func LockDir(dir, windowsLockName string) (func(), error) {
	if windowsLockName == "" {
		windowsLockName = ".lock"
	}
	return LockFile(filepath.Join(dir, windowsLockName))
}
