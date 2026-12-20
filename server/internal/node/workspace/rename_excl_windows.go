package workspace

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Other callers retain their existing path-based fallback on Windows.
func RenameExclusive(from, to string) error { return RenameIfFree(from, to) }

func RenameNoReplace(from, to string) error { return ErrNoReplaceRename }

func RootRenameNoReplace(root *os.Root, from, to string) error {
	source, dest := filepath.Join(root.Name(), from), filepath.Join(root.Name(), to)
	fromPath, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	toPath, err := windows.UTF16PtrFromString(dest)
	if err != nil {
		return err
	}
	// With no flags, the move is within this volume and cannot overwrite a destination.
	if err := windows.MoveFileEx(fromPath, toPath, 0); err != nil {
		return &os.LinkError{Op: "rename", Old: source, New: dest, Err: err}
	}
	return nil
}
