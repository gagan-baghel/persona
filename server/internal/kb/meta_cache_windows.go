//go:build windows

package kb

import "io/fs"

// fileInode is 0 on Windows: os.Stat gives no file index there, and size and modification time tell versions apart.
func fileInode(fs.FileInfo) uint64 { return 0 }
