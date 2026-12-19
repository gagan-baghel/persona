//go:build unix

package extension

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Open each component by descriptor. Nonblocking keeps a raced-in special file from blocking validation.
func openUnlinkedPackageFile(root, rel string) (*os.File, error) {
	if !inside(rel) {
		return nil, errors.New("invalid package path")
	}
	const flags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	fd, err := unix.Open(root, flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		open := flags
		if i < len(parts)-1 {
			open |= unix.O_DIRECTORY
		}
		next, err := unix.Openat(fd, part, open, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), rel), nil
}

func singlePackageLink(_ *os.File, info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1
}
