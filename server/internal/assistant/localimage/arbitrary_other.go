//go:build !unix

package localimage

import "os"

// openArbitraryFile opens an explicit arbitrary-path image on non-Unix platforms.
func openArbitraryFile(p string) (*os.File, error) {
	return os.Open(p)
}
