package workspace

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// RenameExclusive renames from to to unless to exists (os.ErrExist then): the check and the rename are one call, so a
// file that appears meanwhile is never replaced.
func RenameExclusive(from, to string) error {
	err := RenameNoReplace(from, to)
	if errors.Is(err, ErrNoReplaceRename) {
		return RenameIfFree(from, to)
	}
	return err
}

// renameNoReplace is RenameExclusive without its fallback: ErrNoReplaceRename where the rename that refuses to replace is
// missing.
func RenameNoReplace(from, to string) error {
	return renameNoReplaceAt(unix.AT_FDCWD, from, to)
}

func RootRenameNoReplace(root *os.Root, from, to string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return renameNoReplaceAt(int(dir.Fd()), from, to)
}

func renameNoReplaceAt(dir int, from, to string) error {
	err := unix.Renameat2(dir, from, dir, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) { // an old kernel or a file system without it
		return ErrNoReplaceRename
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
