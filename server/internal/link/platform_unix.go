//go:build unix

package link

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/nwverse/persona/server/internal/osproc"
	"golang.org/x/sys/unix"
)

func runLockHeld(f *os.File) bool {
	if runtime.GOOS == "linux" {
		// Linux keeps flock and fcntl locks in separate tables.
		info, err := f.Stat()
		if err != nil {
			return false
		}
		stat := info.Sys().(*syscall.Stat_t)
		dev := uint64(stat.Dev)
		key := fmt.Sprintf("%02x:%02x:%d", unix.Major(dev), unix.Minor(dev), stat.Ino)
		locks, _ := os.ReadFile("/proc/locks")
		for line := range strings.SplitSeq(string(locks), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 6 && fields[1] == "FLOCK" && fields[3] == "WRITE" && fields[5] == key {
				return true
			}
		}
		return false
	}
	// The BSD lock table exposes conflicting flock owners through F_GETLK.
	lk := unix.Flock_t{Type: unix.F_WRLCK}
	return unix.FcntlFlock(f.Fd(), unix.F_GETLK, &lk) == nil && lk.Type != unix.F_UNLCK
}

// lockFile takes an exclusive lock until the descriptor closes and reports ErrLocked on contention.
func lockFile(f *os.File, wait bool) error {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	for {
		err := syscall.Flock(int(f.Fd()), how)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return ErrLocked
		}
		return err
	}
}

func sshProcAttr() *syscall.SysProcAttr {
	return osproc.SessionGroupAttr()
}
