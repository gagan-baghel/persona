package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/osproc"
)

func TestHostOOMScoreAdjAndSafeDegradation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}

	// 1. Live child receives oom_score_adj >= 500.
	s := spec(t, "rpc")
	s.Startup = true
	s.OOMScoreAdj = 500
	p := Start(context.Background(), s)
	defer p.Stop()
	waitState(t, p, StateRunning)
	childPID := pid(t, p)
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(childPID), "oom_score_adj"))
	if err != nil {
		t.Fatalf("read child oom_score_adj: %v", err)
	}
	got, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || got < 500 {
		t.Fatalf("child oom_score_adj = %q (%v), want >= 500", strings.TrimSpace(string(raw)), err)
	}
	p.Stop()

	// 2. Unwritable procfs degrades safely with a warning log and never blocks startup.
	fakeProc := t.TempDir()
	// Make a read-only file that triggers EACCES when WriteFile is attempted.
	oldRoot := procRoot
	procRoot = fakeProc
	t.Cleanup(func() { procRoot = oldRoot })

	// Create a read-only file for every potential pid? Instead, use a non-existent root to test EACCES via applyProcessOOMScoreAdj directly,
	// and verify spawn succeeds even when procRoot is an unwritable regular file.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o400); err != nil {
		t.Fatal(err)
	}
	procRoot = blocker

	o := &observed{}
	s2 := spec(t, "rpc")
	s2.Startup = true
	s2.OOMScoreAdj = 500
	s2.Observe = o
	p2 := Start(context.Background(), s2)
	defer p2.Stop()
	waitState(t, p2, StateRunning)

	_, _, logs := o.snapshot()
	foundDegraded := false
	for _, l := range logs {
		if strings.Contains(l, "oom_score_adj 500 not applied (degraded)") {
			foundDegraded = true
			break
		}
	}
	if !foundDegraded {
		t.Fatalf("expected degraded oom_score_adj warning in logs, got %q", logs)
	}
}

func TestNonLinuxOOMScoreAdjNoOpDoesNotLogDegraded(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("non-linux only")
	}
	if err := applyProcessOOMScoreAdj(1, 500); err != nil {
		t.Fatalf("non-linux applyProcessOOMScoreAdj = %v, want nil", err)
	}
	o := &observed{}
	s := spec(t, "rpc")
	s.Startup = true
	s.OOMScoreAdj = 500
	s.Observe = o
	p := Start(context.Background(), s)
	defer p.Stop()
	waitState(t, p, StateRunning)
	_, _, logs := o.snapshot()
	for _, l := range logs {
		if strings.Contains(l, "oom_score_adj") {
			t.Fatalf("unexpected non-linux oom_score_adj warning in logs: %q", logs)
		}
	}
}

// Covers the case where earlyoom / cgroup OOM kills an extension with SIGKILL
// after it has already been running for longer than RanAWhile:
// 1. SIGKILL must NOT be masked as a generic RPC EOF.
// 2. Backoff must NOT reset to RestartFirst (2s) just because the run exceeded RanAWhile.
// 3. Repeated SIGKILLs within CrashWindow must exponentially back off and trip the circuit breaker.
// 4. Manual Restart() must clear the circuit breaker and recover immediately.
func TestSIGKILLBackoffBreakerAndManualRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix SIGKILL semantics")
	}

	oldRan, oldFirst, oldOOMFirst, oldOOMLast, oldWin, oldOOMThresh :=
		RanAWhile, RestartFirst, OOMRestartFirst, OOMRestartLast, CrashWindow, OOMBreakerThreshold
	RanAWhile = 25 * time.Millisecond
	RestartFirst = 20 * time.Millisecond
	OOMRestartFirst = 150 * time.Millisecond
	OOMRestartLast = 600 * time.Millisecond
	CrashWindow = 30 * time.Second
	OOMBreakerThreshold = 3
	t.Cleanup(func() {
		RanAWhile, RestartFirst, OOMRestartFirst, OOMRestartLast, CrashWindow, OOMBreakerThreshold =
			oldRan, oldFirst, oldOOMFirst, oldOOMLast, oldWin, oldOOMThresh
	})

	o := &observed{}
	s := spec(t, "rpc")
	s.Startup = true
	s.Observe = o
	pauses := make(chan RestartHealth, 4)
	s.OnPaused = func(h RestartHealth) { pauses <- h }
	p := Start(context.Background(), s)
	defer p.Stop()

	waitState(t, p, StateRunning)
	// Let it run longer than RanAWhile before the first SIGKILL to prove RanAWhile does NOT reset OOM backoff.
	time.Sleep(40 * time.Millisecond) // sleep-ok: the real child must run past RanAWhile before each SIGKILL so the OOM-backoff reset assertion is meaningful
	pid1 := pid(t, p)

	killAt1 := time.Now()
	if err := osproc.Kill(pid1); err != nil {
		t.Fatalf("SIGKILL pid1: %v", err)
	}
	waitState(t, p, StateError)
	_, why1 := p.Status()
	if !strings.Contains(why1, "SIGKILL") || !strings.Contains(why1, "OOM") {
		t.Fatalf("status after 1st SIGKILL = %q, want SIGKILL + OOM diagnostic (not generic EOF)", why1)
	}
	rh1 := p.RestartHealth()
	if !rh1.SuspectedOOM() || rh1.KilledBySignal() != "SIGKILL" || rh1.OOMKills() != 1 || rh1.Paused() {
		t.Fatalf("RestartHealth after 1st SIGKILL = %+v", rh1)
	}

	// Must wait at least OOMRestartFirst (~150ms), NOT RestartFirst (20ms).
	waitState(t, p, StateRunning)
	elapsed1 := time.Since(killAt1)
	if elapsed1 < 100*time.Millisecond {
		t.Fatalf("1st SIGKILL restarted too fast (%s); expected OOM backoff >= 100ms", elapsed1)
	}
	pid2 := pid(t, p)
	if pid2 == pid1 {
		t.Fatal("expected new pid after 1st restart")
	}

	// Run longer than RanAWhile again before 2nd SIGKILL: backoff must still double (~300ms).
	time.Sleep(40 * time.Millisecond) // sleep-ok: the real child must run past RanAWhile before each SIGKILL so the OOM-backoff reset assertion is meaningful
	killAt2 := time.Now()
	if err := osproc.Kill(pid2); err != nil {
		t.Fatalf("SIGKILL pid2: %v", err)
	}
	waitState(t, p, StateError)
	if rh2 := p.RestartHealth(); rh2.OOMKills() != 2 || rh2.Paused() {
		t.Fatalf("RestartHealth after 2nd SIGKILL = %+v", rh2)
	}
	waitState(t, p, StateRunning)
	elapsed2 := time.Since(killAt2)
	if elapsed2 < 220*time.Millisecond {
		t.Fatalf("2nd SIGKILL did not double OOM backoff (%s); want >= 220ms", elapsed2)
	}
	pid3 := pid(t, p)

	// 3rd SIGKILL within CrashWindow must trip the circuit breaker and pause auto-restart.
	time.Sleep(40 * time.Millisecond) // sleep-ok: the real child must run past RanAWhile before each SIGKILL so the OOM-backoff reset assertion is meaningful
	if err := osproc.Kill(pid3); err != nil {
		t.Fatalf("SIGKILL pid3: %v", err)
	}
	waitState(t, p, StateError)
	rh3 := p.RestartHealth()
	_, why3 := p.Status()
	if !rh3.Paused() || rh3.OOMKills() != 3 || !rh3.SuspectedOOM() {
		t.Fatalf("expected paused after 3rd SIGKILL, got health=%+v err=%q", rh3, why3)
	}
	if !strings.Contains(why3, "auto-restart paused") || !strings.Contains(why3, "SIGKILL") {
		t.Fatalf("paused status error = %q, want auto-restart paused + SIGKILL", why3)
	}
	// The pause is reported once, with the health that paused it (the two kills before it reported nothing).
	select {
	case h := <-pauses:
		if !h.Paused() || !h.SuspectedOOM() || h.OOMKills() != 3 || h.KilledBySignal() != "SIGKILL" {
			t.Fatalf("OnPaused got %+v", h)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnPaused was not called when auto-restart paused")
	}

	// Verify it stays paused (does not auto-restart even after waiting past 2x OOMRestartFirst).
	time.Sleep(350 * time.Millisecond) // sleep-ok: wait past the doubled OOM backoff to prove the breaker stays paused without auto-restart
	if st, _ := p.Status(); st != StateError || !p.RestartHealth().Paused() {
		t.Fatalf("extension auto-restarted while paused: state=%s health=%+v", st, p.RestartHealth())
	}

	// Manual recovery via Restart() clears breaker and brings it back to StateRunning immediately.
	p.Restart()
	waitState(t, p, StateRunning)
	if rh4 := p.RestartHealth(); rh4.Paused() || rh4.OOMKills() != 0 {
		t.Fatalf("expected cleared health after manual Restart(), got %+v", rh4)
	}
	if pid4 := pid(t, p); pid4 == pid3 {
		t.Fatal("expected fresh pid after manual Restart()")
	}
	if len(pauses) != 0 {
		t.Fatalf("OnPaused called %d more times for one pause", len(pauses))
	}

	// Verify Observer saw explicit killed_by_signal=SIGKILL suspected_oom=true diagnostics.
	_, runs, logs := o.snapshot()
	foundRunDiag, foundLogDiag := false, false
	for _, r := range runs {
		if strings.Contains(r, "killed_by_signal=SIGKILL") && strings.Contains(r, "suspected_oom=true") {
			foundRunDiag = true
		}
	}
	for _, l := range logs {
		if strings.Contains(l, "killed_by_signal=SIGKILL") && strings.Contains(l, "suspected_oom=true") {
			foundLogDiag = true
		}
	}
	if !foundRunDiag || !foundLogDiag {
		t.Fatalf("missing structured OOM diagnostics: runs=%q logs=%q", runs, logs)
	}
}

// Verifies exit code 137 (128+SIGKILL, as returned by __sandbox-run when its child is SIGKILLed)
// is classified identically to a direct SIGKILL.
func TestExit137ClassifiedAsSuspectedOOM(t *testing.T) {
	oldOOMFirst, oldOOMThresh := OOMRestartFirst, OOMBreakerThreshold
	OOMRestartFirst = 80 * time.Millisecond
	OOMBreakerThreshold = 1
	t.Cleanup(func() {
		OOMRestartFirst, OOMBreakerThreshold = oldOOMFirst, oldOOMThresh
	})

	// Run a shell command that exits with 137 immediately.
	shPath := "/bin/sh"
	if _, err := os.Stat(shPath); err != nil {
		t.Skip("no /bin/sh")
	}
	s := Spec{
		ID:      "exit137",
		Name:    "Exit137",
		Command: shPath,
		Args:    []string{"-c", "exit 137"},
		Startup: true,
		Logf:    t.Logf,
	}
	p := Start(context.Background(), s)
	defer p.Stop()
	waitState(t, p, StateError)
	rh := p.RestartHealth()
	if !rh.SuspectedOOM() || rh.KilledBySignal() != "SIGKILL" || !rh.Paused() || rh.OOMKills() != 1 {
		t.Fatalf("exit 137 health = %+v, want suspected OOM + SIGKILL + paused", rh)
	}
}

func TestRapidCrashBreakerAndManualRecovery(t *testing.T) {
	oldFirst, oldWin, oldThresh, oldRan := RestartFirst, CrashWindow, CrashBreakerThreshold, RanAWhile
	RestartFirst = 15 * time.Millisecond
	CrashWindow = 30 * time.Second
	CrashBreakerThreshold = 3
	RanAWhile = time.Hour
	t.Cleanup(func() {
		RestartFirst, CrashWindow, CrashBreakerThreshold, RanAWhile = oldFirst, oldWin, oldThresh, oldRan
	})

	// Flip behavior: first 3 runs crash immediately, 4th run (after manual Restart) stays up.
	flagFile := filepath.Join(t.TempDir(), "stay_up")
	self, _ := os.Executable()
	s := Spec{
		ID:      "flaky",
		Name:    "Flaky",
		Command: self,
		RPC:     true,
		Startup: true,
		Env:     []string{"HOST_TEST_PLUGIN=quit"},
		Wrap: func(cmd string, args []string) (string, []string, []string, error) {
			if _, err := os.Stat(flagFile); err == nil {
				return cmd, args, []string{"HOST_TEST_PLUGIN=rpc"}, nil
			}
			return cmd, args, nil, nil
		},
		Init: func(context.Context) (extension.InitializeParams, error) {
			return extension.InitializeParams{Extension: extension.ExtensionInfo{ID: "demo", Version: "1.0.0"}}, nil
		},
		Logf: t.Logf,
	}
	pauses := make(chan RestartHealth, 4)
	s.OnPaused = func(h RestartHealth) { pauses <- h }
	p := Start(context.Background(), s)
	defer p.Stop()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if p.RestartHealth().Paused() {
			break
		}
		time.Sleep(15 * time.Millisecond) // sleep-ok: polls the real supervisor's paused state, which no channel signals to the test
	}
	rh := p.RestartHealth()
	_, why := p.Status()
	if !rh.Paused() || rh.RecentCrashes() != 3 || rh.SuspectedOOM() {
		t.Fatalf("expected rapid-crash pause, got health=%+v err=%q", rh, why)
	}
	if !strings.Contains(why, "auto-restart paused") {
		t.Fatalf("unexpected paused reason: %q", why)
	}
	select {
	case h := <-pauses:
		if !h.Paused() || h.SuspectedOOM() || h.RecentCrashes() != 3 {
			t.Fatalf("OnPaused got %+v", h)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnPaused was not called when auto-restart paused")
	}

	// Fix the failure condition and manually recover.
	if err := os.WriteFile(flagFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.Restart()
	waitState(t, p, StateRunning)
	if p.RestartHealth().Paused() {
		t.Fatal("expected unpaused after manual Restart()")
	}
	if len(pauses) != 0 {
		t.Fatalf("OnPaused called %d more times for one pause", len(pauses))
	}
	// Ensure serve import stays referenced for TestMain compatibility.
	var _ = serve.Program{}
	var _ sync.Mutex
	var _ json.RawMessage
}
