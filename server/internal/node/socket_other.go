//go:build !windows

package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func prepareNodeSocketDir(path string) error {
	return os.MkdirAll(filepath.Dir(path), 0o700)
}

func verifyNodeSocketDACL(string) error { return nil }

func connectionRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }

func prepareResidentSocketDirs(string) error { return nil }

func sweepLegacyResidentSocket(context.Context, LocalConfig) {}
