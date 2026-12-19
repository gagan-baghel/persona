// Package testkit is helpers any server test may call; only tests import it (archguard's layer-testkit rule).
//
//persona:layer testkit
package testkit

import (
	"os"
	"strings"
	"testing"
	"time"
)

// SlowEnv turns the slow tests on when it is "1". Release builds set it (scripts/release/build_hub_release.py) and so
// does the test machine; scripts/test/server_test_env.py lets it through (docs/operations/testing.md "Slow server tests").
const SlowEnv = "PERSONA_SLOW_TESTS"

// Slow skips t unless PERSONA_SLOW_TESTS=1. It marks a test that spends seconds of real time (it waits out a
// production timeout, plays audio at its real pace, walks or compiles a large tree) and guards neither a
// never-allowed failure nor an everyday path: such a test runs per release and on the test machine, not in every run.
// reason says in one line what makes the test slow; the skip message carries it.
func Slow(t testing.TB, reason string) {
	t.Helper()
	if strings.TrimSpace(reason) == "" || strings.Contains(reason, "\n") {
		t.Fatal("testkit.Slow: say in one line what makes the test slow")
		return
	}
	if os.Getenv(SlowEnv) == "1" {
		return
	}
	t.Skipf("slow, %s: runs per release and on the test machine (%s=1 runs it here)", reason, SlowEnv)
}

// Scale is n in an everyday run and 1 with PERSONA_SLOW_TESTS=1. A test whose real-time budgets are what it checks
// divides them by Scale(n): every run checks their proportions in 1/n of the time, and the release build and the test
// machine still run them at full size, where a fixed cap anywhere below the real budget fails.
func Scale(n time.Duration) time.Duration {
	if os.Getenv(SlowEnv) == "1" {
		return 1
	}
	return n
}
