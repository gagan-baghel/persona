package claudeplugin

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows the store does what rename(2) does elsewhere (store.go): its readers open the files sharing delete, and a
// replace is a POSIX-semantics rename, which takes the name over while those readers keep the file they opened. Go's
// own calls fail both ways: os.Open shares no delete, so it blocks any replace, and os.Rename (MoveFileEx) refuses a
// target anybody has open, delete-sharing or not, while opening a file it is replacing is a sharing violation. A
// reader that is not this package's (an older persona-link, a scanner) still blocks the replace: that is busy, and
// retryBusy waits it out.

// readShared reads path sharing read, write and delete with others.
func readShared(path string) ([]byte, error) {
	f, err := openShared(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// openShared opens path for reading, sharing read, write and delete: a replace may rename over it meanwhile.
func openShared(path string) (*os.File, error) {
	name, err := longPath(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// replaceFile renames from to to, replacing it, with POSIX semantics. A file system without them (FAT, an older
// Windows, some network shares) refuses the request: os.Rename then does it the old way.
func replaceFile(from, to string) error {
	err := posixRename(from, to)
	if err == nil || busy(err) {
		return err
	}
	return os.Rename(from, to)
}

// fileRenameInfo is FILE_RENAME_INFO with Flags (FileRenameInfoEx), its file name following it.
type fileRenameInfo struct {
	Flags          uint32
	RootDirectory  windows.Handle
	FileNameLength uint32
	FileName       [1]uint16
}

func posixRename(from, to string) error {
	target, err := longPath(to)
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	source, err := longPath(from)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	defer windows.CloseHandle(h)
	n := len(name) * 2 // bytes, the terminating NUL included
	size := max(int(unsafe.Offsetof(fileRenameInfo{}.FileName))+n, int(unsafe.Sizeof(fileRenameInfo{})))
	buf := make([]uint64, (size+7)/8) // aligned for fileRenameInfo
	info := (*fileRenameInfo)(unsafe.Pointer(&buf[0]))
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.FileNameLength = uint32(n - 2)
	copy(unsafe.Slice(&info.FileName[0], len(name)), name)
	if err := windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx, (*byte)(unsafe.Pointer(info)), uint32(size)); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// longPath is path made absolute, with the \\?\ prefix os.Open gives a long one (on a network share too).
func longPath(path string) (string, error) {
	name, err := filepath.Abs(path)
	if err != nil || len(name) < 248 || strings.HasPrefix(name, `\\?\`) || strings.HasPrefix(name, `\\.\`) {
		return name, err
	}
	if strings.HasPrefix(name, `\\`) {
		return `\\?\UNC\` + name[2:], nil
	}
	return `\\?\` + name, nil
}

// busy: err says another handle has the file right now: a replace over a file someone opened without sharing delete
// (a sharing violation, or access denied from os.Rename), or opening a file while a rename replaces it.
func busy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
