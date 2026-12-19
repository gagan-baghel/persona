package fslock

import (
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
)

func TestLockFileSerializesCallers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	unlock, err := LockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil {
		unlock()
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && st.Mode().Perm()&0o177 != 0 {
		unlock()
		t.Fatalf("lock file mode = %o, want owner-only 0600", st.Mode().Perm())
	}

	var inside atomic.Bool
	inside.Store(true)
	done := make(chan error, 1)
	go func() {
		u, err := LockFile(path)
		if err != nil {
			done <- err
			return
		}
		if inside.Load() {
			u()
			done <- os.ErrInvalid
			return
		}
		u()
		done <- nil
	}()

	inside.Store(false)
	unlock()
	if err := <-done; err != nil {
		t.Fatalf("second LockFile failed: %v", err)
	}
}

func TestLockDirSerializesCallers(t *testing.T) {
	dir := t.TempDir()
	unlock, err := LockDir(dir, "")
	if err != nil {
		t.Fatal(err)
	}

	var released atomic.Bool
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(entered)
		u, err := LockDir(dir, "")
		if err != nil {
			done <- err
			return
		}
		defer u()
		if !released.Load() {
			done <- os.ErrInvalid
			return
		}
		done <- nil
	}()

	<-entered
	released.Store(true)
	unlock()
	if err := <-done; err != nil {
		t.Fatalf("second LockDir failed: %v", err)
	}
}
