//go:build !unix

package readonlycmd

import "os"

// dirSearchable is a best-effort permission-bit check on non-Unix platforms,
// where syscall.Access(X_OK) is not available. The downstream path resolution
// remains the real backstop for an inaccessible target.
func dirSearchable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}
