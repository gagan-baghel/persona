package hubcli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/update"
	"github.com/nwverse/persona/server/internal/upgrade"
)

func TestWatchdogControlledRollbackBoundary(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"ordinary", "prepared", "may_commit", "committed", "commit_unknown", "unknown"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			journal := upgrade.InstallStateAt(root)
			p := update.Pending{Target: filepath.Join(root, "hub"), Prev: filepath.Join(root, "previous"), FromBuild: 1, ToBuild: 2}
			for path, body := range map[string]string{p.Target: "candidate", p.Prev: "previous"} {
				if err := os.WriteFile(path, []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if phase != "ordinary" {
				intent, err := upgrade.NewSwitchIntent(upgrade.NewCandidateID(), filepath.Join(root, "backup"), []string{"hub"}, []string{p.Prev})
				if err != nil {
					t.Fatal(err)
				}
				id, err := journal.Begin(intent)
				if err != nil {
					t.Fatal(err)
				}
				p.ControlledAttempt = id.String()
				switch phase {
				case "may_commit", "committed", "commit_unknown":
					if err := journal.MarkMayCommit(id); err != nil {
						t.Fatal(err)
					}
					var err error
					switch phase {
					case "committed":
						err = journal.RecordCommitted(id)
					case "commit_unknown":
						err = journal.RecordCommitUnknown(id)
					}
					if err != nil {
						t.Fatal(err)
					}
				case "unknown":
					if err := os.WriteFile(filepath.Join(filepath.Dir(journal.DiagnosticPath()), "attempt.json"), []byte(`{"version":999}`), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			path := update.PendingPath(filepath.Join(root, "update"))
			if err := update.Save(path, p); err != nil {
				t.Fatal(err)
			}
			restarted := false
			err := watchHubUpdate(t.Context(), p, path, time.Now(), func() error { restarted = true; return nil })
			content, readErr := os.ReadFile(p.Target)
			if phase == "ordinary" || phase == "prepared" {
				if err != nil || readErr != nil || !restarted || string(content) != "previous" {
					t.Fatalf("restore: %v, restart=%t, program=%q, read=%v", err, restarted, content, readErr)
				}
				return
			}
			if !errors.Is(err, upgrade.ErrInstallState) || restarted || readErr != nil || string(content) != "candidate" {
				t.Fatalf("blocked restore: %v, restart=%t, program=%q, read=%v", err, restarted, content, readErr)
			}
			for _, path := range []string{path, journal.DiagnosticPath()} {
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("recovery material lost: %v", err)
				}
			}
		})
	}
}

// startRecordScript returns a script whose command line is published only after the complete write. A direct
// redirection creates an empty file first, which the polling test can otherwise mistake for the final record.
func startRecordScript(command, started string) string {
	return fmt.Sprintf("#!/bin/sh\ntmp=%q\ntrap 'rm -f \"$tmp\"' EXIT\necho %q > \"$tmp\" && mv \"$tmp\" %q\n", started+".tmp", command, started)
}

// Without a service manager the watchdog stops the hub that would not come up and starts the restored binary itself,
// with the arguments the hub had (real processes: a sleeping stand-in for the hub, a script for the old binary).
func TestRestartHubWithoutAServiceManager(t *testing.T) {
	t.Setenv("INVOCATION_ID", "")
	t.Setenv("XPC_SERVICE_NAME", "")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(dir, "started")
	target := filepath.Join(dir, "bin", "personad")
	script := startRecordScript("$@", started)
	if err := os.WriteFile(target, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	hub := exec.Command("sleep", "60")
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = hub.Wait(); close(exited) }()
	standInHub(t, hub.Process.Pid, exited)
	if err := restartHub(update.Pending{PID: hub.Process.Pid, Target: target, Args: []string{"/old/path/personad", "hub", "run"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		hub.Process.Signal(syscall.SIGKILL)
		t.Fatal("the hub that would not come up was not stopped")
	}
	// Only a guard against a hang: on macOS the first run of a freshly written script waits for the system's checks,
	// up to 10 s while go test ./... links its test binaries (#2307).
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(started); err == nil {
			if string(b) != "hub run\n" {
				t.Fatalf("started with %q", b)
			}
			return
		}
	}
	t.Fatal("the restored binary was not started")
}

// A hub that ran as persona-hub is started again as persona-hub (Pending.Run), with its own arguments.
func TestRestartHubAsPersonaHub(t *testing.T) {
	t.Setenv("INVOCATION_ID", "")
	t.Setenv("XPC_SERVICE_NAME", "")
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	run := filepath.Join(dir, "persona-hub")
	if err := os.WriteFile(run, []byte(startRecordScript("$0 $1", started)), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "personad")
	if err := os.WriteFile(target, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := restartHub(update.Pending{Target: target, Run: run, Args: []string{run, "run"}}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(started); err == nil {
			if string(b) != run+" run\n" {
				t.Fatalf("started %q", b)
			}
			return
		}
	}
	t.Fatal("persona-hub was not started")
}

// standInHub makes pid this process's parent, as the hub is the watchdog's, until gone is closed.
func standInHub(t *testing.T, pid int, gone <-chan struct{}) {
	old := hubIsParent
	hubIsParent = func(p int) bool {
		select {
		case <-gone:
			return false
		default:
			return p == pid
		}
	}
	t.Cleanup(func() { hubIsParent = old })
}

// recordSignals intercepts process signals so the parent and its exit can be simulated.
func recordSignals(t *testing.T, onSignal func(os.Signal)) func() []os.Signal {
	t.Helper()
	var sent []os.Signal
	old := signalHub
	signalHub = func(_ *os.Process, sig os.Signal) error {
		sent = append(sent, sig)
		if onSignal != nil {
			onSignal(sig)
		}
		return nil
	}
	t.Cleanup(func() { signalHub = old })
	return func() []os.Signal { return sent }
}

// A hub that ignores SIGTERM is killed once the grace period is over, and is gone when stopHub returns: the hub
// started next must not find the old one still holding its port.
func TestStopHubKillsAHubThatStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const grace, poll = 500 * time.Millisecond, 10 * time.Millisecond
		pid := os.Getpid()
		exited := make(chan struct{})
		standInHub(t, pid, exited)
		start := time.Now()
		var killedAt time.Time
		sent := recordSignals(t, func(sig os.Signal) {
			if sig == os.Kill {
				killedAt = time.Now()
				time.AfterFunc(2*poll, func() { close(exited) })
			}
		})
		stopHub(pid, grace, poll)
		if got := sent(); !slices.Equal(got, []os.Signal{syscall.SIGTERM, os.Kill}) {
			t.Fatalf("sent %v, want SIGTERM then SIGKILL", got)
		}
		if waited := killedAt.Sub(start); waited < grace {
			t.Fatalf("sent SIGKILL after %v, before the %v grace period", waited, grace)
		}
		select {
		case <-exited:
		default:
			t.Fatal("stopHub returned while the killed hub was still there")
		}
	})
}

// The hub exits on SIGTERM and another process takes its pid before the grace period is over: the watchdog is no
// longer the hub's child, and the process now holding the pid is left alone.
func TestStopHubLeavesAProcessThatTookThePid(t *testing.T) {
	pid := os.Getpid()
	termed := make(chan struct{})
	standInHub(t, pid, termed)
	sent := recordSignals(t, func(sig os.Signal) {
		if sig == syscall.SIGTERM {
			close(termed) // the hub went: this process has another parent now
		}
	})
	stopHub(pid, 200*time.Millisecond, 10*time.Millisecond)
	if got := sent(); !slices.Equal(got, []os.Signal{syscall.SIGTERM}) {
		t.Fatalf("sent %v, want SIGTERM only", got)
	}
}

// The hub had already exited when the watchdog gave up on it: nothing is signalled, whoever has its pid now.
func TestStopHubSignalsNothingOnceTheHubIsGone(t *testing.T) {
	pid := os.Getpid()
	sent := recordSignals(t, nil)
	gone := make(chan struct{})
	close(gone)
	standInHub(t, pid, gone)
	stopHub(pid, 200*time.Millisecond, 10*time.Millisecond)
	if got := sent(); len(got) != 0 {
		t.Fatalf("sent %v to a process that is not the hub", got)
	}
}
