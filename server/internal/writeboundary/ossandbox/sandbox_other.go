//go:build !linux

package ossandbox

import (
	"errors"
	"runtime"
)

// Supported reports whether the host OS supports process write sandboxing.
func Supported() bool {
	return runtime.GOOS == "darwin"
}

func replaceWithRestrictedProcess(_, _ []string) error {
	return errors.New("Landlock is only available on Linux")
}
