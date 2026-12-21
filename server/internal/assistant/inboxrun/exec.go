package inboxrun

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"runtime"
	"time"

	"github.com/nwverse/persona/server/internal/osproc"
)

// ErrTimeout marks a command/script that exceeded its deadline.
var ErrTimeout = errors.New("execution timed out")

// waitDrainDelay bounds how long Wait keeps reading the output pipes after the
// direct process exits or is stopped. A background helper that inherited the
// pipes (git-ssh, a daemon) otherwise keeps Wait blocked until it exits, which
// can be hours; the whole group is stopped on deadline and this delay is the
// second bound (mirrors server/internal/extension/procgroup.go).
const waitDrainDelay = time.Second

// cappedBuffer keeps at most limit bytes but records whether more arrived. It
// returns nil from Write once full so the producer keeps draining (the process
// cannot block on a full pipe) without retaining unbounded output.
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.buf.Len() >= b.limit {
		b.truncated = true
		return n, nil // drain the pipe without retaining the bytes
	}
	room := b.limit - b.buf.Len()
	if len(p) > room {
		b.truncated = true
		p = p[:room]
	}
	_, _ = b.buf.Write(p)
	return n, nil // report all bytes consumed, or io.Copy stops early and the child gets SIGPIPE
}

// RunExecutable executes an absolute path with fixed argv (no shell), a hard
// timeout and capped output. The item payload is passed on stdin when non-nil.
// It runs on the manager/host machine for the first slice; node-side execution
// is a later step documented in the issue.
func RunExecutable(ctx context.Context, path string, args []string, stdin []byte, timeout time.Duration) Result {
	if timeout <= 0 || timeout > MaxTimeoutSeconds*time.Second {
		timeout = DefaultTimeoutSecs * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, path, args...)
	// Own group/tree so a timeout reaches the whole child tree. osproc is
	// cross-platform (Setpgid on Unix, CREATE_NEW_PROCESS_GROUP on Windows).
	cmd.SysProcAttr = osproc.GroupAttr()
	// On deadline CommandContext calls Cancel: kill the whole group rather than
	// only the direct child. WaitDelay then stops Wait from blocking on output
	// pipes a detached helper still holds open.
	cmd.Cancel = func() error { return osproc.StopGroup(cmd.Process.Pid, true) }
	cmd.WaitDelay = waitDrainDelay
	var out, errOut cappedBuffer
	out.limit, errOut.limit = MaxOutputBytes, MaxOutputBytes
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	start := time.Now()
	runErr := cmd.Start()
	if runErr != nil {
		return Result{ExitCode: -1, Stderr: safeErr(runErr), Duration: time.Since(start)}
	}
	waitErr := cmd.Wait()
	duration := time.Since(start)
	waitDelayExpired := errors.Is(waitErr, exec.ErrWaitDelay)
	if waitDelayExpired && cmd.Process != nil && runtime.GOOS != "windows" {
		// The leader already went away; stop any helper still holding the
		// output pipes instead of leaving it running.
		_ = osproc.StopGroup(cmd.Process.Pid, true)
	}

	res := Result{
		Stdout:    out.buf.String(),
		Stderr:    errOut.buf.String(),
		Truncated: out.truncated || errOut.truncated,
		Duration:  duration,
	}
	if runCtx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		res.ExitCode = -1
		// Best effort tree kill; Cancel already stopped the group on deadline.
		if cmd.Process != nil {
			_ = osproc.StopGroup(cmd.Process.Pid, true)
		}
		return res
	}
	if waitDelayExpired {
		// WaitDelay expired only because a detached helper kept the pipes open
		// after the direct command exited within its deadline. The command's own
		// exit status is the result (same rule as extension.endGroup).
		if cmd.ProcessState != nil {
			res.ExitCode = cmd.ProcessState.ExitCode()
		} else {
			res.ExitCode = 0
		}
		return res
	}
	if waitErr == nil {
		res.ExitCode = 0
		return res
	}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res
	}
	res.ExitCode = -1
	res.Stderr = safeErr(waitErr)
	return res
}

func safeErr(err error) string {
	if err == nil {
		return ""
	}
	// exec errors may include the path; that is not secret. Keep it short.
	msg := err.Error()
	if len(msg) > 2048 {
		msg = msg[:2048]
	}
	return msg
}

// drainAll is a small helper retained for tests that feed an io.Reader through
// the same cap without exec.
func drainAll(r io.Reader, limit int) (string, bool) {
	var b cappedBuffer
	b.limit = limit
	_, _ = io.Copy(&b, r)
	return b.buf.String(), b.truncated
}
