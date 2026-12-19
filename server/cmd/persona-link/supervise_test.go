package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nwverse/persona/server/internal/link"
)

// superviseWithTheRunLockHeld runs supervise in f while the test holds the supervisor's run lock in f's temporary home,
// so a supervisor reached here stops at that lock with link.ErrRunning, before it puts the test in a kill-on-close job
// or starts anything, instead of restarting its programs until the test times out (#32502).
func superviseWithTheRunLockHeld(t *testing.T, f *fakeEnv) error {
	t.Helper()
	lock := filepath.Join(f.personaDir(), "link-service")
	release, err := link.LockRun(lock)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if again, err := link.LockRun(lock); !errors.Is(err, link.ErrRunning) { // the lock holds against this process too
		if again != nil {
			again()
		}
		t.Fatalf("a second LockRun = %v, want link.ErrRunning", err)
	}
	return supervise(f.env, nil)
}

// superviseOnAnotherSystem runs supervise in f, whose system is not Windows, and fails the test if that reached the
// Windows supervisor.
func superviseOnAnotherSystem(t *testing.T, f *fakeEnv) error {
	t.Helper()
	if f.goos == "windows" {
		t.Fatal("the env is a Windows computer")
	}
	err := superviseWithTheRunLockHeld(t, f)
	if errors.Is(err, link.ErrRunning) {
		t.Fatal("supervise ran the Windows supervisor for an env that is not Windows")
	}
	return err
}

// supervise on a computer that is not Windows says so and does nothing else, whatever system the test runs on: the
// Windows build too goes by the env, so a test's env never reaches the real supervisor (#32502).
func TestSuperviseOnAnotherSystemSaysSoAndStops(t *testing.T) {
	want := link.NewTextError("link-cli.supervise_not_windows", nil).Error()
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			f := newFakeEnv(t)
			f.goos = goos
			if err := superviseOnAnotherSystem(t, f); err == nil || err.Error() != want {
				t.Fatalf("supervise = %v, want %q", err, want)
			}
			if fileExists(f.serviceLog()) {
				t.Fatalf("supervise wrote %s", f.serviceLog())
			}
		})
	}
}

// An env that is a Windows computer still reaches the Windows supervisor where it is built: with the run lock held it
// stops there, at its first step on this computer, before the job object or any program. Other builds have none.
func TestSuperviseForAWindowsEnvReachesTheSupervisorOnlyOnWindows(t *testing.T) {
	f := newFakeEnv(t)
	f.goos = "windows"
	err := superviseWithTheRunLockHeld(t, f)
	if runtime.GOOS == "windows" {
		if !errors.Is(err, link.ErrRunning) {
			t.Fatalf("supervise = %v, want link.ErrRunning from the supervisor's run lock", err)
		}
	} else if want := link.NewTextError("link-cli.supervise_not_windows", nil).Error(); err == nil || err.Error() != want {
		t.Fatalf("supervise = %v, want %q", err, want)
	}
	if fileExists(f.serviceLog()) {
		t.Fatalf("supervise wrote %s", f.serviceLog())
	}
}
