//go:build !linux

package managedworkspace

import (
	"errors"
	"runtime"
)

// ProcCwds is only implemented on Linux where /proc lists process working directories.
func ProcCwds() ([]string, error) {
	return nil, errors.New("no /proc process listing on " + runtime.GOOS)
}
