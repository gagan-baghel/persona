//go:build unix

package localimage

import (
	"os"
	"syscall"
)

// openArbitraryFile opens an explicit arbitrary-path image with O_NONBLOCK so a FIFO swapped in
// after Lstat cannot block the reader.
func openArbitraryFile(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
