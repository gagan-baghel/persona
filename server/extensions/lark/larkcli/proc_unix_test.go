//go:build !windows

package larkcli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func shellCommand(script string) Command {
	return Command{
		prepare:   func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "/bin/sh", "-c", script) },
		startMark: func(int) string { return "test-instance" },
	}
}

func TestBoundedOutput(t *testing.T) {
	c := shellCommand("printf 12345; printf abcdef >&2")
	result, err := c.run(t.Context(), time.Second, 4, 3)
	if err != nil || !result.Started() || !result.Truncated() || string(result.Stdout()) != "1234" || string(result.Stderr()) != "abc" {
		t.Fatalf("bounded output = %+v, %v", result, err)
	}
}

// A grandchild blocks on fd 4 and holds fd 3 open. EOF on fd 3 proves it
// actually exited, independently of the driver's stdout/stderr handling.
func TestProcessGroupLifetime(t *testing.T) {
	for _, tc := range []struct {
		name, exit string
		want       error
	}{
		{"timeout", "wait", context.DeadlineExceeded},
		{"cancel", "wait", context.Canceled},
		{"orphan", "exit 0", nil},
		{"failed leader", "exit 2", &exec.ExitError{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pipe := func() (*os.File, *os.File) {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { r.Close(); w.Close() })
				return r, w
			}
			read, signal := pipe()
			block, release := pipe()
			defer release.Close()
			if err := read.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := Command{
				prepare: func(ctx context.Context) *exec.Cmd {
					c := exec.CommandContext(ctx, "/bin/sh", "-c", "(printf x >&3; exec cat <&4) & "+tc.exit)
					c.ExtraFiles = []*os.File{signal, block}
					return c
				},
				startMark: func(int) string { return "test-instance" },
			}
			timeout := 4 * time.Second
			if tc.want == context.DeadlineExceeded {
				timeout = time.Second
			}
			done := make(chan error, 1)
			go func() { _, err := cmd.Run(ctx, timeout); done <- err }()
			var b [1]byte
			if _, err := io.ReadFull(read, b[:]); err != nil {
				t.Fatal(err)
			}
			if tc.want == context.Canceled {
				cancel()
			}
			err := <-done
			signal.Close()
			if _, failed := tc.want.(*exec.ExitError); failed {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 2 {
					t.Fatalf("lost exit status: %v", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if _, err := read.Read(b[:]); err != io.EOF {
				t.Fatalf("grandchild still holds pipe: %v", err)
			}
		})
	}
}

func TestGroupCleanupRejectsReusedPID(t *testing.T) {
	c := shellCommand("")
	if c.sameGroup(os.Getpid(), "previous-instance") {
		t.Fatal("matched an unrelated leader")
	}
}

func TestDownloadRejectsSymlink(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	var dir string
	data, err := DownloadImage(t.Context(), "om_example", "img_example", 20, func(path string) error {
		dir = filepath.Dir(path)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return nil
	})
	if err == nil || data != nil {
		t.Fatal("download followed a symlink")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temporary directory remains: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("cleanup touched the target: %v", err)
	}
}
