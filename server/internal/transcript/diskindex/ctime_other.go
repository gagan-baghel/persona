//go:build !linux && !darwin && !windows

package diskindex

import (
	"os"
	"time"
)

// FileChangeTime is unavailable on this platform.
func FileChangeTime(os.FileInfo) time.Time { return time.Time{} }
