//go:build !darwin && !linux && !windows

package workspace

import "os"

// RenameExclusive renames from to to unless to exists (os.ErrExist then); here with a check just before.
func RenameExclusive(from, to string) error { return RenameIfFree(from, to) }

// renameNoReplace is RenameExclusive without its fallback: there is no rename that refuses to replace here.
func RenameNoReplace(from, to string) error { return ErrNoReplaceRename }

func RootRenameNoReplace(_ *os.Root, _, _ string) error { return ErrNoReplaceRename }
