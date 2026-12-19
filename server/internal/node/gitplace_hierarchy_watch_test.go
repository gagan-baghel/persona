package node

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGitPlaceBlockedReadsDoNotStarveHealthyRepos(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, gitPlaceReaders)
	c := newGitPlaceCache(func(cwd string) gitPlace {
		if cwd == "/healthy" {
			return gitPlace{root: "/healthy", worktree: "/healthy", branch: "main"}
		}
		entered <- struct{}{}
		<-release
		return gitPlace{branch: "stalled"}
	})
	c.stallAfter = 25 * time.Millisecond
	defer func() {
		close(release)
		for i := range gitPlaceReaders {
			awaitGitPlace(t, c, fmt.Sprintf("/hung-%d", i))
		}
	}()

	for i := range gitPlaceReaders {
		c.lookup(fmt.Sprintf("/hung-%d", i))
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("blocked reader did not start")
		}
	}

	// Wait until stalled readers are moved off the normal active pool.
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		stalled := c.stalled
		active := c.active
		c.mu.Unlock()
		if stalled == gitPlaceReaders && active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("blocked readers did not transition to stalled pool: active=%d stalled=%d", active, stalled)
		}
		runtime.Gosched()
	}

	got := awaitGitPlace(t, c, "/healthy")
	if got.branch != "main" {
		t.Fatalf("healthy repo starved by blocked readers: got %+v", got)
	}
}

func TestGitPlaceStalledPoolRemainsBounded(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	c := newGitPlaceCache(func(string) gitPlace {
		calls.Add(1)
		<-release
		return gitPlace{}
	})
	c.stallAfter = 5 * time.Millisecond
	totalLimit := gitPlaceReaders + gitPlaceStalledLimit
	defer func() {
		close(release)
		c.mu.Lock()
		keys := make([]string, 0, len(c.entries))
		for k := range c.entries {
			keys = append(keys, k)
		}
		c.mu.Unlock()
		for _, k := range keys {
			awaitGitPlace(t, c, k)
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for i := range totalLimit * 3 {
		c.lookup(fmt.Sprintf("/hung-%d", i))
		if int(calls.Load()) >= totalLimit {
			break
		}
		// Allow stall timers to promote active readers until stalled cap fills.
		for {
			c.mu.Lock()
			canContinue := c.active < gitPlaceReaders || c.stalled >= gitPlaceStalledLimit
			c.mu.Unlock()
			if canContinue || time.Now().After(deadline) {
				break
			}
			runtime.Gosched()
		}
	}
	for i := totalLimit * 3; i < totalLimit*4; i++ {
		c.lookup(fmt.Sprintf("/extra-%d", i))
	}
	if got := int(calls.Load()); got > totalLimit {
		t.Fatalf("started %d blocked readers, exceeds cap %d", got, totalLimit)
	}
}

func TestCodexRepositoryMarkerSkipsUnreadableAndNonDirPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX chmod permissions")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses chmod 0000")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	if codexRepositoryMarker(locked) {
		t.Fatal("unreadable directory must not trigger Git repository probe")
	}

	filePath := filepath.Join(root, "plain-file")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if codexRepositoryMarker(filePath) {
		t.Fatal("non-directory path must not trigger Git repository probe")
	}
}

func TestCodexProjectRootBoundsBlockedCwd(t *testing.T) {
	blockedDir := filepath.Join(t.TempDir(), "blocked-mount")
	healthyDir := t.TempDir()

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	oldResolve := codexProjectResolve
	codexProjectRoots.Lock()
	oldWait := codexProjectRoots.probeWait
	codexProjectRoots.probeWait = 30 * time.Millisecond
	codexProjectRoots.Unlock()

	codexProjectResolve = func(clean string) (string, string) {
		if clean == filepath.Clean(blockedDir) {
			enterOnce.Do(func() { close(entered) })
			<-release
			return clean, clean
		}
		return oldResolve(clean)
	}
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		// Drain pending worker for blockedDir cleanly.
		codexProjectRoots.Lock()
		p := codexProjectRoots.pending[filepath.Clean(blockedDir)]
		codexProjectRoots.probeWait = oldWait
		codexProjectRoots.Unlock()
		if p != nil {
			<-p.done
		}
		codexProjectResolve = oldResolve
	})

	start := time.Now()
	if got := codexProjectRoot(blockedDir, map[string]string{}); got != filepath.Clean(blockedDir) {
		t.Fatalf("first blocked lookup = %q, want %q", got, filepath.Clean(blockedDir))
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("first blocked lookup stalled for %v", took)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("blocked resolve never started")
	}

	// Second call skips immediately without waiting again, and healthy dirs still resolve.
	secondStart := time.Now()
	if got := codexProjectRoot(blockedDir, map[string]string{}); got != filepath.Clean(blockedDir) {
		t.Fatalf("second blocked lookup = %q", got)
	}
	if took := time.Since(secondStart); took > 100*time.Millisecond {
		t.Fatalf("already-stalled cwd waited %v", took)
	}
	if got := codexProjectRoot(healthyDir, map[string]string{}); got != realPath(healthyDir) {
		t.Fatalf("healthy dir = %q, want %q", got, realPath(healthyDir))
	}
}

func TestPendingWatchDelayBacksOffForLongLivedDBHistory(t *testing.T) {
	if got := pendingWatchDelay(0); got != 500*time.Millisecond {
		t.Fatalf("attempt 0 = %v, want 500ms", got)
	}
	if got := pendingWatchDelay(119); got != 500*time.Millisecond {
		t.Fatalf("attempt 119 = %v, want 500ms", got)
	}
	if got := pendingWatchDelay(120); got != 2*time.Second {
		t.Fatalf("attempt 120 = %v, want 2s", got)
	}
	if got := pendingWatchDelay(150); got != 5*time.Second {
		t.Fatalf("attempt 150 = %v, want 5s", got)
	}
	if got := pendingWatchDelay(200); got != 15*time.Second {
		t.Fatalf("attempt 200 = %v, want 15s", got)
	}
}
