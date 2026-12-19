package node

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// agyRunLsof reports process exit codes separately from execution and context errors.
var agyRunLsof = func(ctx context.Context, args ...string) ([]byte, int, error) {
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", args...).Output()
	if ctx.Err() != nil {
		return nil, -1, ctx.Err()
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return out, exit.ExitCode(), nil
	}
	return out, 0, err
}

func agyPresenceLocks(ctx context.Context, pid int) string {
	files, _ := agyOpenFiles(ctx, pid)
	return agyPresenceConversation(files)
}

// agyOpenFiles are the paths pid has open, from lsof; false when lsof cannot tell (it exits 1 for a process gone too).
func agyOpenFiles(ctx context.Context, pid int) ([]string, bool) {
	out, code, err := agyRunLsof(ctx, "-n", "-P", "-p", strconv.Itoa(pid), "-Fn")
	if err != nil || code != 0 {
		return nil, false
	}
	var files []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if path, ok := strings.CutPrefix(line, "n"); ok {
			files = append(files, path)
		}
	}
	return files, true
}

// agyPresenceLockState tests presence/<conversation>.lock without taking flock (#14561). macOS keeps flock and fcntl
// locks in one list per file, so F_GETLK answers a flock another process holds as a conflicting write lock, and asking
// takes no lock that a starting agy's LOCK_EX|LOCK_NB could meet (#18988). Without it an idle terminal agy looked free.
func agyPresenceLockState(path string) agyLockState {
	f, err := os.Open(path)
	if err != nil {
		if _, state := agyPresenceFile(path); state == agyLockMissing {
			return state
		}
		return agyLockUnknown
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return agyLockUnknown
	}
	if info.IsDir() {
		return agyLockMissing
	}
	lk := unix.Flock_t{Type: unix.F_WRLCK, Whence: 0}
	if err := unix.FcntlFlock(f.Fd(), unix.F_GETLK, &lk); err != nil {
		return agyLockUnknown
	}
	if lk.Type == unix.F_UNLCK {
		return agyLockFree
	}
	return agyLockHeld
}

// agyPresenceLockStates is agyPresenceLockState for each of paths: F_GETLK asks one file at a time.
func agyPresenceLockStates(paths []string) []agyLockState {
	states := make([]agyLockState, len(paths))
	for i, path := range paths {
		states[i] = agyPresenceLockState(path)
	}
	return states
}
