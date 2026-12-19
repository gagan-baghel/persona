//go:build !windows

package noderunner

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
)

const recordedConv = "47000000-0000-4000-8000-0000000000a7"

func longRunnerHome(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 90))
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, ".cache"))
	return dir
}

func trackRunnerRoot(t *testing.T, dir string) {
	t.Helper()
	t.Cleanup(func() {
		if root := recordedRoot(dir, ""); root != "" {
			_ = os.RemoveAll(root)
		}
	})
}

func TestRecordedPrivateRootSurvivesEnvironmentChange(t *testing.T) {
	for _, mirror := range []bool{false, true} {
		t.Run(map[bool]string{false: "temporary", true: "mirror"}[mirror], func(t *testing.T) {
			dir := longRunnerHome(t)
			if mirror {
				t.Setenv("XDG_RUNTIME_DIR", socketTempDir(t))
			}
			trackRunnerRoot(t, dir)
			root, err := runnerRoot(dir, recordedConv)
			if err != nil || !privateRoot(root) || !socketFits(root, recordedConv) {
				t.Fatalf("root=%q err=%v", root, err)
			}
			if !mirror && filepath.Dir(root) != "/tmp" {
				t.Fatalf("temporary root=%q", root)
			}
			st, err := os.Stat(rootRecord(dir))
			if err != nil || st.Mode().Perm() != 0600 {
				t.Fatalf("record stat=%v err=%v", st, err)
			}
			t.Setenv("XDG_RUNTIME_DIR", socketTempDir(t))
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			if again, err := runnerRoot(dir, recordedConv); err != nil || again != root {
				t.Fatalf("root changed: %q -> %q, %v", root, again, err)
			}
			if err := CheckSocketPaths(dir, recordedConv); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRecordedRootRejectsUnsafeOrMissingDirectory(t *testing.T) {
	for _, kind := range []string{"missing", "public", "restricted", "symlink", "symlink-slash", "file", "long", "relative"} {
		t.Run(kind, func(t *testing.T) {
			dir := longRunnerHome(t)
			base := socketTempDir(t)
			bad := filepath.Join(base, "old")
			if err := os.Mkdir(bad, 0700); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "missing":
				if err := os.Remove(bad); err != nil {
					t.Fatal(err)
				}
			case "public":
				if err := os.Chmod(bad, 0755); err != nil {
					t.Fatal(err)
				}
			case "restricted":
				if err := os.Chmod(bad, 0500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(bad, 0700) })
			case "symlink", "symlink-slash":
				target := bad
				bad = filepath.Join(base, "link")
				if err := os.Symlink(target, bad); err != nil {
					t.Fatal(err)
				}
				if kind == "symlink-slash" {
					bad += "/"
				}
			case "file":
				bad = filepath.Join(base, "file")
				if err := os.WriteFile(bad, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "long":
				bad = filepath.Join(base, strings.Repeat("x", 90))
				if err := os.Mkdir(bad, 0700); err != nil {
					t.Fatal(err)
				}
			case "relative":
				bad = "relative"
			}
			if err := os.MkdirAll(filepath.Dir(rootRecord(dir)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rootRecord(dir), []byte(bad), 0600); err != nil {
				t.Fatal(err)
			}
			if got := recordedRoot(dir, recordedConv); got != "" {
				t.Fatalf("accepted %q", got)
			}
			root, err := recordedRunnerRoot(dir, recordedConv, nil, base)
			if err != nil || root == bad || !privateRoot(root) || recordedRoot(dir, recordedConv) != root {
				t.Fatalf("replacement=%q err=%v", root, err)
			}
		})
	}
}

type rootInfo struct {
	os.FileInfo
	stat syscall.Stat_t
}

func (s rootInfo) Sys() any { return &s.stat }

func TestRecordedRootRequiresCurrentOwner(t *testing.T) {
	st, err := os.Stat(socketTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if !privateRootInfo(st) {
		t.Fatal("own 0700 directory rejected")
	}
	other := *st.Sys().(*syscall.Stat_t)
	other.Uid++
	if privateRootInfo(rootInfo{st, other}) {
		t.Fatal("another owner's directory accepted")
	}
}

func TestRecordedRootConcurrentProcesses(t *testing.T) {
	if dir := os.Getenv("PERSONA_TEST_ROOT_DIR"); dir != "" {
		_, err := recordedRunnerRoot(dir, recordedConv, nil, os.Getenv("PERSONA_TEST_ROOT_BASE"))
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := longRunnerHome(t)
	base := socketTempDir(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestRecordedRootConcurrentProcesses$")
			cmd.Env = append(os.Environ(), "PERSONA_TEST_ROOT_DIR="+dir, "PERSONA_TEST_ROOT_BASE="+base)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Logf("child: %s", output)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 1 {
		t.Fatalf("private roots=%v err=%v", entries, err)
	}
	root := recordedRoot(dir, recordedConv)
	if root != filepath.Join(base, entries[0].Name()) {
		t.Fatalf("record=%q entries=%v", root, entries)
	}
	entries, err = os.ReadDir(filepath.Dir(rootRecord(dir)))
	if err != nil || len(entries) != 1 {
		t.Fatalf("record staging leftovers=%v err=%v", entries, err)
	}
}

func TestRecordedRootFailureDoesNotLeakDirectory(t *testing.T) {
	dir := t.TempDir()
	base := socketTempDir(t)
	if err := os.MkdirAll(rootRecord(dir), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := recordedRunnerRoot(dir, recordedConv, nil, base); err == nil {
		t.Fatal("publication succeeded over directory")
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unrecorded roots=%v err=%v", entries, err)
	}
}

func TestRecordedRootUnavailableOrTooLong(t *testing.T) {
	dir := longRunnerHome(t)
	root, err := recordedRunnerRoot(dir, recordedConv, nil, "")
	if !errors.Is(err, ErrSocketPathTooLong) {
		t.Fatalf("no fallback: %q %v", root, err)
	}
	base := filepath.Join(t.TempDir(), strings.Repeat("x", 90))
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	root, err = recordedRunnerRoot(dir, recordedConv, nil, base)
	if !errors.Is(err, ErrSocketPathTooLong) {
		t.Fatalf("long fallback: %q %v", root, err)
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 0 {
		t.Fatalf("long root leaked: %v %v", entries, err)
	}
	if _, err := os.Stat(rootRecord(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unusable root recorded: %v", err)
	}
}

func TestRecordedRootScanDoesNotCreateState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	if _, err := List(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := ReclaimAll(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scan created state: %v", err)
	}
}

func TestRecordedRootReplacesCleanedDirectory(t *testing.T) {
	dir := longRunnerHome(t)
	base := socketTempDir(t)
	first, err := recordedRunnerRoot(dir, recordedConv, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	second, err := recordedRunnerRoot(dir, recordedConv, nil, base)
	if err != nil || first == second || !privateRoot(second) {
		t.Fatalf("replacement=%q %v", second, err)
	}
}

func TestRecordedRootSkipsUnsafeMirror(t *testing.T) {
	dir := longRunnerHome(t)
	base := socketTempDir(t)
	mirror := filepath.Join(base, mirrorName(conventionalRoot(dir)))
	if err := os.Mkdir(mirror, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(mirror, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := recordedRunnerRoot(dir, recordedConv, []string{base}, base)
	if err != nil || root == mirror || !privateRoot(root) {
		t.Fatalf("root=%q %v", root, err)
	}
	st, err := os.Stat(mirror)
	if err != nil || st.Mode().Perm() != 0755 {
		t.Fatalf("unsafe mirror was modified: %v %v", st, err)
	}
}

func TestRecordedRootBootstrapUsesDataDir(t *testing.T) {
	dir := longRunnerHome(t)
	trackRunnerRoot(t, dir)
	t.Setenv("PERSONA_TEST_REAL_RUNNER", "1")
	t.Setenv("PERSONA_RUNNER_TEST_CHILD", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := Prepare(ctx, os.Args[0], dir, filepath.Join(dir, "logs"), recordedConv, runnerproto.Resources{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	client, m, err := p.Launch(ctx, runnerproto.Child{Argv: []string{os.Args[0], "-test.run=^TestRunnerChild$"}, Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	t.Cleanup(func() { _, _ = Reclaim(context.Background(), dir, recordedConv) })
	if filepath.Dir(m.Socket) != recordedRoot(dir, recordedConv) {
		t.Fatalf("runner ignored record: %+v", m)
	}
	send(t, client, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("quit\n")})
	p.Wait()
}

func TestRecordedRootHandoverAdoptionAndCleanup(t *testing.T) {
	for _, mirror := range []bool{false, true} {
		t.Run(map[bool]string{false: "temporary", true: "mirror"}[mirror], func(t *testing.T) {
			dir := longRunnerHome(t)
			if mirror {
				t.Setenv("XDG_RUNTIME_DIR", socketTempDir(t))
			}
			trackRunnerRoot(t, dir)
			m, done := runIn(t, dir, recordedConv)
			gate, err := GatePath(dir, recordedConv)
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: gate, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			ln.SetUnlinkOnClose(false)
			if err := ln.Close(); err != nil {
				t.Fatal(err)
			}
			first := dial(t, m, 0)
			send(t, first, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("before\n")})
			if e := next(t, first); string(e.Data) != "before" {
				t.Fatalf("event=%+v", e)
			}
			first.Close()
			t.Setenv("XDG_RUNTIME_DIR", socketTempDir(t))
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if again, err := GatePath(dir, recordedConv); err != nil || again != gate {
				t.Fatalf("gate moved: %q %v", again, err)
			}
			if err := ReleaseGate(ctx, dir, recordedConv); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(gate); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("gate retained: %v", err)
			}
			listed, err := List(ctx, dir)
			if err != nil || len(listed) != 1 {
				t.Fatalf("handover list=%v %v", listed, err)
			}
			if _, err := ReclaimAllExcept(ctx, dir, map[string]bool{recordedConv: true}); err != nil {
				t.Fatal(err)
			}
			client, adopted, err := Adopt(ctx, dir, recordedConv, m.PID, m.StartTime, 1)
			if err != nil || adopted.PID != m.PID {
				t.Fatalf("adopt=%+v %v", adopted, err)
			}
			send(t, client, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("after\n")})
			if e := next(t, client); e.Seq != 2 || string(e.Data) != "after" {
				t.Fatalf("event=%+v", e)
			}
			client.Close()
			if _, err := ReclaimAll(ctx, dir); err != nil {
				t.Fatal(err)
			}
			waitExit(t, done)
			entries, err := os.ReadDir(filepath.Dir(m.Socket))
			if err != nil || len(entries) != 0 {
				t.Fatalf("runner names remain=%v %v", entries, err)
			}
		})
	}
}
