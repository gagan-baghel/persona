package workspace

import (
	"io"
	"os"
)

// FileReadHandle is the narrow file descriptor surface the sysfs check needs.
type FileReadHandle interface {
	io.Reader
	io.ReaderAt
	io.Closer
	Stat() (os.FileInfo, error)
	Fd() uintptr
}
