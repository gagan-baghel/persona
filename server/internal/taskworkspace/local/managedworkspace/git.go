package managedworkspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/taskworkspace"
)

// GitOutput bounds command output retained in memory.
type GitOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *GitOutput) Write(p []byte) (int, error) {
	n := len(p)
	left := (1 << 20) - b.buf.Len()
	if n > left {
		b.overflow = true
		p = p[:max(0, left)]
	}
	_, _ = b.buf.Write(p)
	return n, nil
}
func (b *GitOutput) String() string { return b.buf.String() }

func (b *GitOutput) Overflowed() bool { return b.overflow }

// ReadGit runs a bounded inspection without optional locks or network access.
func ReadGit(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "--no-pager", "-c", "core.quotepath=off", "-c", "core.fsmonitor=false", "-c", "gc.auto=0"}, args...)...)
	cmd.Env = append(taskworkspace.GitEnv(os.Environ()), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull)
	cmd.WaitDelay = time.Second
	var out GitOutput
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if out.overflow {
		return "", errors.New("output limit")
	}
	return strings.TrimSpace(out.String()), err
}
