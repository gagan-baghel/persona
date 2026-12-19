package localpath

import (
	"os"
	"path/filepath"
)

// SameDir reports whether a and b are the same directory (as resolved by the OS), or the same cleaned path when
// either cannot be stat'ed.
func SameDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}
