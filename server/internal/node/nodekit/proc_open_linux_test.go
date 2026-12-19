//go:build linux

package nodekit

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFindOpenPathsMatchesChildProcessAndExcludesSelf(t *testing.T) {
	dir := t.TempDir()
	selfDB := filepath.Join(dir, "self.db")
	f, err := os.Create(selfDB)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Self PID is excluded, so selfDB alone must not match.
	if got := FindOpenPaths([]string{selfDB}, 0); len(got) != 0 {
		t.Fatalf("self PID matched %v, want empty", got)
	}

	// A child process holding a WAL file matches its canonical DB path.
	childDB := filepath.Join(dir, "child.db")
	childWAL := childDB + "-wal"
	if err := os.WriteFile(childWAL, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "exec 3< \"$1\"; echo ready; read _", "sh", childWAL)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()
	buf := make([]byte, 16)
	if _, err := stdout.Read(buf); err != nil {
		t.Fatal(err)
	}

	got := FindOpenPaths([]string{selfDB, childDB}, 0)
	if got[childDB] != cmd.Process.Pid {
		t.Fatalf("FindOpenPaths = %v, want childDB -> %d", got, cmd.Process.Pid)
	}
	if _, ok := got[selfDB]; ok {
		t.Fatalf("selfDB matched unexpectedly: %v", got)
	}
	// Passing child PID as excludePID skips it too.
	if gotExcluded := FindOpenPaths([]string{childDB}, cmd.Process.Pid); len(gotExcluded) != 0 {
		t.Fatalf("excluded PID matched %v, want empty", gotExcluded)
	}
}
