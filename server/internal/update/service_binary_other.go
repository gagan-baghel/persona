//go:build !unix

package update

import "os"

// FileDevIno returns ok=false on platforms without Unix device/inode metadata.
func FileDevIno(os.FileInfo) (uint64, uint64, bool) { return 0, 0, false }
