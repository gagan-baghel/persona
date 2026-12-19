package nodecmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
)

// A stdio node that ended because the hub went away, or because it was told to stop, exits 0; any other end, and a
// cancellation nobody asked this process for, is a failure (#23087).
func TestStdioEndedClean(t *testing.T) {
	live := context.Background()
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"hub went away", live, io.EOF, true},
		{"hub went away, wrapped", live, fmt.Errorf("read: %w", io.EOF), true},
		{"told to stop", stopped, context.Canceled, true},
		{"hub went away while stopping", stopped, io.EOF, true},
		{"a cancellation without a stop", live, context.Canceled, false},
		{"a read that failed", live, errors.New("read /dev/stdin: input/output error"), false},
		{"a read that failed while stopping", stopped, errors.New("read /dev/stdin: input/output error"), false},
	} {
		if got := stdioEndedClean(c.ctx, c.err); got != c.want {
			t.Errorf("%s: clean=%t, want %t", c.name, got, c.want)
		}
	}
}
