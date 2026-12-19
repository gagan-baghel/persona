package nodecua

import (
	"os"
	"runtime"
	"testing"
	"time"
)

// These are the small shared test waits the node root's catchup_test.go provides; the moved install tests use the same
// shape, so the module keeps local copies rather than importing the node root.

// slow skips t unless PERSONA_SLOW_TESTS=1: the module's own copy of testkit.Slow (server/internal/testkit), which a
// module may not import (archguard's TestModulesUseOnlyTheSPI). reason says in one line what makes the test slow.
func slow(t testing.TB, reason string) {
	t.Helper()
	if os.Getenv("PERSONA_SLOW_TESTS") != "1" {
		t.Skipf("slow, %s: runs per release and on the test machine (PERSONA_SLOW_TESTS=1 runs it here)", reason)
	}
}

func skipPOSIXOnWindows(t testing.TB, what string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skipf("%s: macOS and Linux only, a Windows node runs PowerShell", what)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	waitWithin(t, 5*time.Second, what, ok)
}

func waitWithin(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond) // sleep-ok: bounded poll backoff inside deadline-checked waitWithin; exits as soon as ok
	}
}
