//go:build !linux

package nodekit

// FindOpenPaths returns nil on non-Linux platforms where /proc fd inspection is unavailable.
func FindOpenPaths([]string, int) map[string]int {
	return nil
}
