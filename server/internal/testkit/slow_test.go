package testkit_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/testkit"
)

// A marked test runs only when PERSONA_SLOW_TESTS is exactly 1, and the skip says why the test is slow.
func TestSlowRunsOnlyWhenTurnedOn(t *testing.T) {
	for _, c := range []struct {
		value string
		runs  bool
	}{{"", false}, {"0", false}, {"true", false}, {"1", true}} {
		t.Run(testkit.SlowEnv+"="+c.value, func(t *testing.T) {
			t.Setenv(testkit.SlowEnv, c.value)
			r := &recorder{TB: t}
			testkit.Slow(r, "waits out a ten-second timeout")
			if ran := r.skip == ""; ran != c.runs {
				t.Fatalf("ran %v, want %v (skip %q)", ran, c.runs, r.skip)
			}
			if !c.runs && !(strings.Contains(r.skip, "waits out a ten-second timeout") && strings.Contains(r.skip, testkit.SlowEnv+"=1")) {
				t.Errorf("skip %q: want the reason and how to run it", r.skip)
			}
		})
	}
}

// A mark without a one-line reason fails the test, whether or not the slow tests are on.
func TestSlowWantsAOneLineReason(t *testing.T) {
	for _, value := range []string{"", "1"} {
		for _, reason := range []string{"", "  ", "waits\nand waits"} {
			t.Setenv(testkit.SlowEnv, value)
			r := &recorder{TB: t}
			testkit.Slow(r, reason)
			if r.fatal == "" || r.skip != "" {
				t.Errorf("%s=%q reason %q: fatal %q skip %q, want a failure and no skip", testkit.SlowEnv, value, reason, r.fatal, r.skip)
			}
		}
	}
}

// A scaled test runs at 1/n of its real-time budgets in an everyday run and at full size only when the slow tests are on.
func TestScaleIsFullSizeOnlyWhenTurnedOn(t *testing.T) {
	for value, want := range map[string]int{"": 5, "0": 5, "true": 5, "1": 1} {
		t.Setenv(testkit.SlowEnv, value)
		if got := testkit.Scale(5); got != time.Duration(want) {
			t.Errorf("%s=%q: Scale(5) = %d, want %d", testkit.SlowEnv, value, got, want)
		}
	}
}

// recorder keeps what Slow asks of the test instead of stopping it.
type recorder struct {
	testing.TB
	fatal, skip string
}

func (r *recorder) Helper()                          {}
func (r *recorder) Fatal(args ...any)                { r.fatal = fmt.Sprint(args...) }
func (r *recorder) Skipf(format string, args ...any) { r.skip = fmt.Sprintf(format, args...) }
