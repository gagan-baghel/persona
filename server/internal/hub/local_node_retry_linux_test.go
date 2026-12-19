package hub

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/update"
	"github.com/nwverse/persona/server/internal/update/updatetest"
)

// An older resident records HUP and does not exec. One sync signals once. A later
// look, after the receipt gap, signals again without a new inode. Before the gap it does not.
func TestStuckResidentGetsAnotherIdleRestartAfterTheReceiptGap(t *testing.T) {
	root, config := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "bin")
	units := filepath.Join(config, "systemd", "user")
	for _, p := range []string{dir, units} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PERSONA_HOME", root)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("PERSONA_NODE_BINARIES", filepath.Join(dir, "nodes"))
	const build = 202612022242
	const installed = "personad"
	const unit = "personad-node.service"
	old := updatetest.ProgramSource(t, installed, "", "", fmt.Sprintf(residentFixture, "v1", installed, build-1))
	newer := updatetest.ProgramSource(t, installed, "", "", fmt.Sprintf(residentFixture, "v2", installed, build))
	target := filepath.Join(dir, installed)
	if err := update.InstallPrepared(target, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(units, unit), []byte(fmt.Sprintf("[Service]\nExecStart=%q node --attach\n", target)), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(target, "node", "--attach")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	waitFor(t, "fixture ready", func() bool {
		_, err := os.Stat(filepath.Join(root, "node.ready"))
		return err == nil
	})
	systemctl := filepath.Join(t.TempDir(), "systemctl")
	script := fmt.Sprintf("#!/bin/sh\n[ \"${1:-}\" = --user ] || exit 1\n[ \"$8\" = %q ] || exit 1\nprintf 'ActiveState=active\\nMainPID=%d\\n'\n", unit, cmd.Process.Pid)
	if err := os.WriteFile(systemctl, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(systemctl)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := update.InstallPrepared(target, newer); err != nil {
		t.Fatal(err)
	}
	service := systemServices()
	want := &update.Manifest{Version: "v2", Build: build}
	if err := syncLocalNode(t.Context(), root, service, want); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first idle restart", func() bool { return hupCount(root) == 1 })
	if err := syncLocalNode(t.Context(), root, service, want); err != nil {
		t.Fatal(err)
	}
	if got := hupCount(root); got != 1 {
		t.Fatalf("second sync signaled %d times", got)
	}

	prevNow := residentHandoverNow
	t.Cleanup(func() { residentHandoverNow = prevNow })
	var now time.Time
	residentHandoverNow = func() time.Time { return now }
	receipt := filepath.Join(root, "run", "resident-"+installed+".reload")
	info, err := os.Stat(receipt)
	if err != nil {
		t.Fatal(err)
	}
	now = info.ModTime().Add(time.Second)
	st, err := retryLocalNode(t.Context(), root, service, want)
	if err != nil {
		t.Fatal(err)
	}
	if st.signaled || !st.behind {
		t.Fatalf("before the gap: %+v", st)
	}
	if line := residentHandoverLine(st); !strings.Contains(line, st.next.UTC().Format(time.RFC3339)) {
		t.Fatalf("log line = %q, want the next request's time", line)
	}
	if got := hupCount(root); got != 1 {
		t.Fatalf("throttled retry signaled, count %d", got)
	}

	now = info.ModTime().Add(residentHandoverGap(1))
	st, err = retryLocalNode(t.Context(), root, service, want)
	if err != nil {
		t.Fatal(err)
	}
	if !st.signaled {
		t.Fatalf("after the gap the older resident was not asked again: %+v", st)
	}
	if again := residentHandoverLine(st); !strings.Contains(again, st.next.UTC().Format(time.RFC3339)) {
		t.Fatalf("signal log = %q, want the next check's time", again)
	}
	waitFor(t, "second idle restart", func() bool { return hupCount(root) == 2 })
	if _, err := os.Stat(filepath.Join(root, "child.hup")); !os.IsNotExist(err) {
		t.Fatalf("child was signaled: %v", err)
	}

	info, err = os.Stat(receipt)
	if err != nil {
		t.Fatal(err)
	}
	now = info.ModTime().Add(time.Second)
	st, err = retryLocalNode(t.Context(), root, service, want)
	if err != nil {
		t.Fatal(err)
	}
	if st.signaled || !strings.Contains(residentHandoverLine(st), st.next.UTC().Format(time.RFC3339)) {
		t.Fatalf("30s backoff = %+v line %q", st, residentHandoverLine(st))
	}
	if got := hupCount(root); got != 2 {
		t.Fatalf("backoff signaled, count %d", got)
	}
}

func hupCount(root string) int {
	b, err := os.ReadFile(filepath.Join(root, "node.hup"))
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "HUP\n")
}

func TestResidentHandoverWatchStaysOffForTestBinaries(t *testing.T) {
	if residentHandoverWatchAllowed() {
		t.Fatalf("test binary %q would start the resident handover watcher", os.Args[0])
	}
}
