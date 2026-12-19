package nodeclient

import (
	"os"

	"golang.org/x/sys/windows"
)

// Windows does not run the POSIX PATH block, so persistAssistantShellPATH returns
// before locking. This keeps the package building for Windows cross-checks.
func lockAssistantShellEnv(path string) (func(), error) {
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
