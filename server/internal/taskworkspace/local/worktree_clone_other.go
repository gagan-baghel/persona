//go:build !darwin && !linux

package local

import "context"

const platformSupportsCowClone = false

// platformCloneEntry: no copy-on-write clones on this system (Windows' block cloning needs ReFS and is not used), so
// every entry is left out rather than copied byte for byte.
func platformCloneEntry(context.Context, string, string, string) error {
	return errCloneUnsupported
}

func platformCloneRegularFile(context.Context, string, string, string) error {
	return errCloneUnsupported
}
