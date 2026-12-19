//go:build windows

package traexstore

import "os"

// fileInode is unavailable through the standard library on Windows; the
// size/modtime/first-record generation signals still detect rewrites.
func fileInode(_ os.FileInfo) uint64 { return 0 }
