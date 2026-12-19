package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type notifyWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	wrote chan struct{}
}

func (w *notifyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	select {
	case w.wrote <- struct{}{}:
	default:
	}
	return n, err
}

func (w *notifyWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func (w *notifyWriter) Len() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Len()
}

func TestRotatingLogRecoversAfterReopenFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "link.log")
	r, err := openRotating(path, 20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("123456789012\n")); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS == "windows" {
		if err := os.MkdirAll(filepath.Join(path+".1", "keep"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o400); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(path, "keep"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(path+".1", "keep"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Rotation closes the old descriptor and fails to reopen r.path.
	if _, err := r.Write([]byte("123456789012\n")); err == nil {
		t.Fatal("expected rotation reopen failure while path is blocked")
	}

	// Restore filesystem state; a subsequent short write must reopen and succeed.
	if runtime.GOOS == "windows" {
		_ = os.Chmod(path, 0o600)
		_ = os.Remove(path)
		_ = os.RemoveAll(path + ".1")
	} else {
		_ = os.RemoveAll(path)
		_ = os.RemoveAll(path + ".1")
	}

	if _, err := r.Write([]byte("ok\n")); err != nil {
		t.Fatalf("subsequent write after transient reopen failure failed: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close after recovery failed: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "ok\n" {
		t.Fatalf("recovered log = (%q, %v), want %q", got, err, "ok\n")
	}
}

func TestTailFileReadsEndPast64MB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	const baseOffset = (64 << 20) - 8
	if err := f.Truncate(baseOffset); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if _, err := f.Seek(baseOffset, io.SeekStart); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if _, err := f.WriteString("old-line\nline-1\nline-2\nline-3\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	t.Run("one_shot", func(t *testing.T) {
		var out bytes.Buffer
		if err := tailFile(context.Background(), &out, path, 2, false, time.Second); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); got != "line-2\nline-3\n" {
			t.Fatalf("tailFile len=%d preview=%q, want %q", len(got), got[:min(len(got), 40)], "line-2\nline-3\n")
		}
	})

	t.Run("follow_appends_only_new_bytes", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		nw := &notifyWriter{wrote: make(chan struct{}, 1)}
		done := make(chan error, 1)
		go func() {
			done <- tailFile(ctx, nw, path, 2, true, 5*time.Millisecond)
		}()

		const wantInit = "line-2\nline-3\n"
		for nw.String() != wantInit {
			if cur := nw.String(); len(cur) > len(wantInit) || !strings.HasPrefix(wantInit, cur) {
				cancel()
				<-done
				t.Fatalf("initial follow output len=%d preview=%q, want %q", nw.Len(), cur[:min(len(cur), 40)], wantInit)
			}
			select {
			case <-nw.wrote:
			case <-ctx.Done():
				t.Fatalf("timed out waiting for initial tail output; got %q", nw.String())
			}
		}

		af, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := af.WriteString("line-4\n"); err != nil {
			af.Close()
			t.Fatal(err)
		}
		if err := af.Close(); err != nil {
			t.Fatal(err)
		}

		const wantFinal = "line-2\nline-3\nline-4\n"
		for nw.String() != wantFinal {
			if cur := nw.String(); len(cur) > len(wantFinal) || !strings.HasPrefix(wantFinal, cur) {
				cancel()
				<-done
				t.Fatalf("follow output len=%d preview=%q, want %q", nw.Len(), cur[:min(len(cur), 40)], wantFinal)
			}
			select {
			case <-nw.wrote:
			case <-ctx.Done():
				t.Fatalf("timed out waiting for appended line; got %q", nw.String())
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
