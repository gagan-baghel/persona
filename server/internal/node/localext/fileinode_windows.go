//go:build windows

package localext

import "os"

// fileInode is 0: os.Lstat does not read a file index on Windows; the mode and mtime tell a replaced file.
func fileInode(os.FileInfo) uint64 { return 0 }
