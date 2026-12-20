package workspace

import (
	"errors"
	"os"
)

// ErrNoReplaceRename says the system or file system has no rename that refuses
// to replace (renameNoReplace). The node root's write guard and the platform
// rename-exclusive variants share this sentinel (W8-1a, #33387).
var ErrNoReplaceRename = errors.New("no rename that refuses to replace here")

// renameFreeCheckedHook, when set (by tests), runs in RenameIfFree between the
// destination check and the move.
var renameFreeCheckedHook func()

// RenameIfFree is RenameExclusive's fallback where the system has no such
// rename. A file is first linked at the new name, which fails if the name is
// taken, and then removed at the old one, so a file appearing meanwhile is
// never replaced. Where a link cannot be made (another disk, a file system
// without links), the old name cannot be removed, and for folders, links and
// the like, it is a check just before the rename: racy, a file appearing in
// between would be replaced.
func RenameIfFree(from, to string) error {
	exists := &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
	if _, err := os.Lstat(to); err == nil {
		return exists
	}
	if renameFreeCheckedHook != nil {
		renameFreeCheckedHook()
	}
	if st, err := os.Lstat(from); err == nil && st.Mode().IsRegular() {
		err := os.Link(from, to)
		if errors.Is(err, os.ErrExist) {
			return exists
		}
		if err == nil {
			if os.Remove(from) == nil {
				return nil
			}
			// The old name cannot be removed (a read-only file on Windows, which a rename still moves): take the
			// link back, so the file is not left in both places, and rename it as before.
			if err := os.Remove(to); err != nil {
				return err
			}
		}
	}
	return os.Rename(from, to)
}

// SetRenameFreeCheckedHook installs the test hook invoked between the check
// and the move in RenameIfFree; pass nil to clear it.
func SetRenameFreeCheckedHook(h func()) { renameFreeCheckedHook = h }
