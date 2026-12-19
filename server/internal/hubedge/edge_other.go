//go:build !unix

package hubedge

import (
	"context"
	"errors"
	"os"
)

var errUnsupported = errors.New("hubedge: the edge runs on Linux and macOS only")

// Run is unavailable on this platform.
func Run(context.Context, Options) error {
	return errUnsupported
}

func slotPipes() (*os.File, *os.File, error) {
	return nil, nil, errUnsupported
}
