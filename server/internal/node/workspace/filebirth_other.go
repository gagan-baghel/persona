//go:build !darwin && !linux && !windows

package workspace

import (
	"os"
	"time"
)

// fileBirth: this system's file times say nothing of when a file was made.
func FileBirth(string, os.FileInfo) (time.Time, bool) { return time.Time{}, false }
