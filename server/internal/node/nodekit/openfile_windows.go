//go:build windows

package nodekit

import "os"

// OpenNoBlock opens path for reading (Windows has no FIFOs in the file system to wait on).
func OpenNoBlock(path string) (*os.File, error) { return os.Open(path) }

// OpenNoBlockInRoot opens path beneath root for reading.
func OpenNoBlockInRoot(root *os.Root, path string) (*os.File, error) {
	return root.OpenFile(path, os.O_RDONLY, 0)
}
