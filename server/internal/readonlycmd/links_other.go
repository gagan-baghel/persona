//go:build !unix && !windows

package readonlycmd

import "os"

func singleLink(string, os.FileInfo) bool { return false }
