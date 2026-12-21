//go:build !windows

package localpath

// LongPath: only Windows gives names a second, short spelling (longpath_windows.go).
func LongPath(p string) string { return p }
