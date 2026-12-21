package noderunner

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A normal short data directory keeps the conventional <dataDir>/run/runners layout.
func TestRunnerRootKeepsConventionalLayout(t *testing.T) {
	dir := filepath.Join(string(filepath.Separator), "p", "d")
	wantRoot := filepath.Join(dir, "run", "runners")
	root, err := runnerRoot(dir, "conv-1234")
	if err != nil {
		t.Fatal(err)
	}
	if root != wantRoot {
		t.Fatalf("runnerRoot = %q, want conventional %q", root, wantRoot)
	}
	socket, meta, err := paths(dir, "conv-1234")
	if err != nil {
		t.Fatal(err)
	}
	if socket != filepath.Join(wantRoot, "conv-1234.sock") || meta != filepath.Join(wantRoot, "conv-1234.json") {
		t.Fatalf("paths = %q, %q under %q", socket, meta, wantRoot)
	}
}

// The fallback decision must judge against the longest socket name we bind: the bootstrap rendezvous
// <conv>.sock.boot is five bytes longer than the control <conv>.sock. A conventional control path at the safe
// limit (100 bytes) with a 105-byte bootstrap path must still move to the mirror, and the mirrored bootstrap path
// must fit the safe limit.
func TestRunnerRootFallsBackWhenBootSocketExceedsSafeLen(t *testing.T) {
	// Pin a short XDG runtime root so the preference path and the length assertion are stable regardless of the
	// test process's HOME or the gate environment.
	base := socketTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", base)
	conv := "c" // single-char id keeps the length arithmetic exact
	// For conv "c": <dataDir>/run/runners/c.sock has len(dataDir)+19; set it to exactly 100 -> dataDir is 81 chars.
	dataDir := filepath.Join(base, strings.Repeat("d", 80-len(base)))
	control := filepath.Join(conventionalRoot(dataDir), conv+".sock")
	boot := control + ".boot"
	if len(control) != unixSocketSafeLen || len(boot) != unixSocketSafeLen+5 {
		t.Fatalf("boundary setup lengths: control=%d boot=%d, want %d and %d", len(control), len(boot), unixSocketSafeLen, unixSocketSafeLen+5)
	}

	root, err := runnerRoot(dataDir, conv)
	if err != nil {
		t.Fatal(err)
	}
	if root == conventionalRoot(dataDir) {
		t.Fatal("expected the short mirror root when the .sock.boot path exceeds the safe limit")
	}
	if !strings.HasPrefix(root, base+string(filepath.Separator)) {
		t.Fatalf("mirror root %q should prefer the pinned XDG_RUNTIME_DIR", root)
	}
	socket, _, err := paths(dataDir, conv)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(socket + ".boot"); got > unixSocketSafeLen {
		t.Fatalf("mirrored bootstrap socket is %d bytes, want <= %d: %s", got, unixSocketSafeLen, socket+".boot")
	}
}

// An over-long data directory (the shape t.TempDir() takes in the node tests, with the long test name) would put the
// conventional socket past the Linux AF_UNIX 108-byte sun_path limit. The resolver must map every name to the same
// deterministic short mirror root, and that socket must still bind, accept reconnects and be reclaimed.
func TestLongDataDirSocketFallbackBindsReconnectsAndReclaims(t *testing.T) {
	longDir := filepath.Join(t.TempDir(), strings.Repeat("d", 90), ".persona")
	conv := "47000000-0000-4000-8000-0000000000a7"

	conventional := filepath.Join(conventionalRoot(longDir), conv+".sock")
	if len(conventional) <= 108 {
		t.Fatalf("test setup must exceed AF_UNIX limit: conventional path is %d bytes", len(conventional))
	}

	socket, meta, err := paths(longDir, conv)
	if err != nil {
		t.Fatal(err)
	}
	if len(socket) > unixSocketSafeLen {
		t.Fatalf("fallback socket path still %d bytes: %s", len(socket), socket)
	}
	if socket == conventional {
		t.Fatal("the over-long conventional path was not shortened")
	}
	// Deterministic: a restarted node resolving the same data directory gets the identical path.
	if again, _, err := paths(longDir, conv); err != nil || again != socket {
		t.Fatalf("path resolution not deterministic: first %q again %q err %v", socket, again, err)
	}
	if filepath.Dir(socket) != filepath.Dir(meta) {
		t.Fatalf("socket and metadata must share the resolved root: %q vs %q", socket, meta)
	}

	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(socket)) })
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("bind on the shortened socket failed: %v", err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 2)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- struct{}{}
			_ = c.Close()
		}
	}()
	dial := func() {
		t.Helper()
		c, err := net.DialTimeout("unix", socket, 2*time.Second)
		if err != nil {
			t.Fatalf("dial the shortened socket: %v", err)
		}
		_ = c.Close()
	}
	dial() // first connection
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("listener did not accept the first connection")
	}
	dial() // reconnect after the first client closed
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("listener did not accept the reconnect")
	}

	// While the listener is still alive, Reclaim must report the endpoint in use.
	if _, err := Reclaim(context.Background(), longDir, conv); !errors.Is(err, ErrEndpointInUse) {
		t.Fatalf("Reclaim while live = %v, want %v", err, ErrEndpointInUse)
	}
	// Close the listener without unlinking to leave a real stale socket, then reclaim through production Reclaim.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	if got, err := Reclaim(context.Background(), longDir, conv); err != nil || got != ReclaimStale {
		t.Fatalf("Reclaim = (%q, %v), want (%q, nil)", got, err, ReclaimStale)
	}
	if _, err := os.Lstat(socket); !os.IsNotExist(err) {
		t.Fatalf("short socket name still present after Reclaim: stat err=%v", err)
	}
}

func socketTempDir(t *testing.T) string {
	t.Helper()
	base := os.TempDir()
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "nr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// A mirror root this attempt made but cannot use is removed again; one it found already there is left alone.
func TestClaimMirrorRemovesOnlyARootItMade(t *testing.T) {
	base := t.TempDir()
	refuse := func(string) bool { return false }
	made := filepath.Join(base, "pr-made")
	if ok, err := claimMirror(made, refuse); ok || err != nil {
		t.Fatalf("refused root: ok=%v err=%v", ok, err)
	}
	if _, err := os.Lstat(made); !os.IsNotExist(err) {
		t.Fatalf("refused root left behind: %v", err)
	}
	found := filepath.Join(base, "pr-found")
	if err := os.Mkdir(found, 0700); err != nil {
		t.Fatal(err)
	}
	if ok, err := claimMirror(found, refuse); ok || err != nil {
		t.Fatalf("refused existing root: ok=%v err=%v", ok, err)
	}
	if _, err := os.Lstat(found); err != nil {
		t.Fatalf("existing root removed: %v", err)
	}
	used := filepath.Join(base, "pr-used")
	if ok, err := claimMirror(used, privateRoot); !ok || err != nil {
		t.Fatalf("new private root: ok=%v err=%v", ok, err)
	}
	if !privateRoot(used) {
		t.Fatal("claimed root is not private")
	}
}

func TestSocketRootAtSystemLimit(t *testing.T) {
	conv := "c"
	root := "/" + strings.Repeat("d", maxSocketPath()-len("/c.sock.boot")-1)
	if got, err := checkedSocketRoot(root, conv); err != nil || got != root {
		t.Fatalf("exact system limit: %q %v", got, err)
	}
	if _, err := checkedSocketRoot(root+"d", conv); !errors.Is(err, ErrSocketPathTooLong) {
		t.Fatalf("over system limit: %v", err)
	}
}

func TestCheckSocketPathsByTheSystemLimit(t *testing.T) {
	conv := "47000000-0000-4000-8000-0000000000a7"
	if err := CheckSocketPaths(filepath.Join(string(filepath.Separator), "p", "d"), conv); err != nil {
		t.Fatal(err)
	}
	long := filepath.Join(t.TempDir(), strings.Repeat("d", 90))
	base := socketTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", base)
	if err := CheckSocketPaths(long, conv); err != nil {
		t.Fatal(err)
	}
	if err := CheckSocketPaths(long, "../x"); err == nil || errors.Is(err, ErrSocketPathTooLong) {
		t.Fatalf("invalid id: %v", err)
	}
	// A recorded mirror is independent of the environment used by the next node.
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("HOME", long)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(long, ".cache"))
	t.Setenv("LOCALAPPDATA", long)
	if err := CheckSocketPaths(long, conv); err != nil {
		t.Fatalf("recorded mirror: %v", err)
	}
}
