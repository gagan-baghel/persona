//go:build !darwin && !linux

package writeboundary

import "io/fs"

func singleFileLink(fs.FileInfo) bool { return false }
