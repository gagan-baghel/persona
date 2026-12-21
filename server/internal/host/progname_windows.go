//go:build windows

package host

import (
	"path/filepath"
	"strings"
)

// ProgName returns a command line's lowercase program base name without ".exe" for agent matching on Windows.
func ProgName(argv0 string) string {
	return strings.TrimSuffix(strings.ToLower(filepath.Base(argv0)), ".exe")
}
