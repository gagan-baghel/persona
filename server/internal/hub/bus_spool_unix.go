//go:build !windows

package hub

import "os"

// Only an unlinked file may hold upload bytes.
func openRelaySpool() (*os.File, error) {
	f, err := os.CreateTemp("", "persona-relay-*")
	if err == nil {
		if err = os.Remove(f.Name()); err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return nil, err
		}
	}
	return f, err
}
