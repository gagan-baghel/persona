package hub

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// The kernel removes this private file even if the process exits during an upload.
func openRelaySpool() (*os.File, error) {
	// os.TempDir uses GetTempPath2W when available and GetTempPathW otherwise.
	dir := os.TempDir()
	if dir == "" {
		return nil, os.ErrNotExist
	}
	name := filepath.Join(dir, "persona-relay-"+randomHex(16))
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE,
		0,
	)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}
