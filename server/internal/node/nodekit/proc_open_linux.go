//go:build linux

package nodekit

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// ReadFileAt appends the file at NUL-terminated path relative to dirfd onto buf
// using raw openat/read syscalls without per-call string allocations.
func ReadFileAt(dirfd int, path, buf []byte) ([]byte, error) {
	var fd uintptr
	var errno syscall.Errno
	for {
		fd, _, errno = syscall.Syscall6(syscall.SYS_OPENAT, uintptr(dirfd), uintptr(unsafe.Pointer(&path[0])),
			syscall.O_RDONLY|syscall.O_CLOEXEC, 0, 0, 0)
		if errno != syscall.EINTR {
			break
		}
	}
	if errno != 0 {
		return buf, errno
	}
	defer syscall.Close(int(fd))
	for {
		if len(buf) == cap(buf) {
			buf = append(buf, 0)[:len(buf)]
		}
		n, err := syscall.Read(int(fd), buf[len(buf):cap(buf)])
		switch {
		case err == syscall.EINTR:
		case err != nil:
			return buf, err
		case n == 0:
			return buf, nil
		default:
			buf = buf[:len(buf)+n]
		}
	}
}

// FindOpenPaths walks /proc once on Linux and returns a map of normalized target
// path to the first non-self, non-excluded PID holding that path (or any matching
// target) open via /proc/<pid>/fd. It stops scanning as soon as every target has
// been matched.
func FindOpenPaths(targets []string, excludePID int) map[string]int {
	if len(targets) == 0 {
		return nil
	}
	wanted := make(map[string]string, len(targets)*3)
	remaining := 0
	for _, raw := range targets {
		if raw == "" {
			continue
		}
		clean := filepath.Clean(raw)
		if _, exists := wanted[clean]; exists {
			continue
		}
		remaining++
		wanted[clean] = clean
		wanted[clean+"-wal"] = clean
		wanted[clean+"-shm"] = clean
	}
	if remaining == 0 {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	selfPID := os.Getpid()
	found := make(map[string]int, remaining)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 || pid == selfPID || (excludePID > 0 && pid == excludePID) {
			continue
		}
		fdDir := "/proc/" + entry.Name() + "/fd"
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(fdDir + "/" + fd.Name())
			if err != nil {
				continue
			}
			cleanTarget := strings.TrimSuffix(target, " (deleted)")
			if canonical, ok := wanted[cleanTarget]; ok {
				if _, already := found[canonical]; !already {
					found[canonical] = pid
					if len(found) == remaining {
						return found
					}
				}
			}
		}
	}
	return found
}
