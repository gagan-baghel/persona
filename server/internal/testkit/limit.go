package testkit

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"
)

// LimitEachTest stops the test binary once a top-level test has run for longer than limit, as go test's -timeout stops
// it once the whole run has: it panics with the test's name, how long it has run and every goroutine's stack. A hung
// test then costs limit, not the package's whole -timeout, and the failure names it (#24464; #24233 hung for 40
// minutes). A test waiting in t.Parallel for the serial tests to end is not counted until it resumes. Call it first in
// TestMain, with a limit well above the package's slowest test.
func LimitEachTest(limit time.Duration) {
	go watchTests(limit, min(max(limit/30, time.Second), 10*time.Second), timedOut)
}

// watchTests reads every goroutine's stack each interval and calls fail once a top-level test has been seen running
// for limit. A test is timed from the first read that sees it, so it fails between limit and limit+every.
func watchTests(limit, every time.Duration, fail func(string)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	since := map[string]time.Time{} // goroutine id → when a read first saw its test running
	names := map[string]string{}    // goroutine id → test name, once a read showed it
	buf := make([]byte, 1<<20)
	for range tick.C {
		buf = allStacks(buf)
		now := time.Now()
		running := topLevelTests(string(buf))
		for id := range since {
			if _, ok := running[id]; !ok {
				delete(since, id)
				delete(names, id)
			}
		}
		over := false
		for id, name := range running {
			if _, ok := since[id]; !ok {
				since[id] = now
			}
			if names[id] == "" {
				names[id] = name
			}
			over = over || now.Sub(since[id]) >= limit
		}
		if over {
			fail(timedOutMessage(since, names, now, limit))
			return
		}
	}
}

// allStacks is runtime.Stack of every goroutine, in buf or a larger buffer when buf is too small.
func allStacks(buf []byte) []byte {
	for {
		buf = buf[:cap(buf)]
		if n := runtime.Stack(buf, true); n < len(buf) {
			return buf[:n]
		}
		buf = make([]byte, max(2*len(buf), 64<<10))
	}
}

// timedOutMessage names the tests over limit and lists every top-level test running, as go test's -timeout panic does.
func timedOutMessage(since map[string]time.Time, names map[string]string, now time.Time, limit time.Duration) string {
	type run struct {
		name string
		took time.Duration
	}
	var runs []run
	for id, at := range since {
		name := names[id]
		if name == "" {
			name = "the test in goroutine " + id
		}
		runs = append(runs, run{name, now.Sub(at)})
	}
	slices.SortFunc(runs, func(a, b run) int { return int(b.took - a.took) })
	var over []string
	var b strings.Builder
	b.WriteString("\nrunning tests:")
	for _, r := range runs {
		if r.took >= limit {
			over = append(over, r.name)
		}
		shown := r.took.Round(time.Second)
		if r.took < time.Second {
			shown = r.took.Round(time.Millisecond)
		}
		fmt.Fprintf(&b, "\n\t%s (at least %v)", r.name, shown)
	}
	return fmt.Sprintf("test timed out: %s ran for longer than the %v one test may take (testkit.LimitEachTest)%s",
		strings.Join(over, ", "), limit, b.String())
}

// timedOut ends the binary as go test's -timeout does: a panic that prints every goroutine's stack.
func timedOut(message string) {
	debug.SetTraceback("all")
	panic(message)
}

// topLevelTests reads a dump of every goroutine's stack (runtime.Stack(buf, true)) and returns the goroutines running
// a top-level test, by goroutine id, each with the test's name, or "" while its stack does not show it (a cleanup
// running). Top-level tests are the goroutines testing.(*T).Run started from the one in testing.runTests; subtests and
// a test paused in t.Parallel are left out.
func topLevelTests(dump string) map[string]string {
	type goroutine struct {
		id, parent string
		byRun      bool
		frames     []string
	}
	var all []goroutine
	runner := ""
	for _, block := range strings.Split(dump, "\n\n") {
		lines := strings.Split(block, "\n")
		head, ok := strings.CutPrefix(lines[0], "goroutine ")
		if !ok {
			continue
		}
		g := goroutine{}
		g.id, _, _ = strings.Cut(head, " ")
		for _, line := range lines[1:] {
			if line == "" || strings.HasPrefix(line, "\t") { // a frame's file and line
				continue
			}
			if by, ok := strings.CutPrefix(line, "created by "); ok {
				fn, parent, _ := strings.Cut(by, " in goroutine ")
				g.byRun, g.parent = fn == "testing.(*T).Run", parent
				continue
			}
			g.frames = append(g.frames, line)
			if strings.HasPrefix(line, "testing.runTests(") {
				runner = g.id
			}
		}
		all = append(all, g)
	}
	tests := map[string]string{}
	for _, g := range all {
		if runner == "" || !g.byRun || g.parent != runner {
			continue
		}
		name, paused := "", false
		for i, frame := range g.frames {
			paused = paused || strings.HasPrefix(frame, "testing.(*T).Parallel(")
			if strings.HasPrefix(frame, "testing.tRunner(") && i > 0 {
				name = testName(g.frames[i-1])
			}
		}
		if !paused {
			tests[g.id] = name
		}
	}
	return tests
}

// testName is the test function a frame calls (TestFoo of "example.com/pkg.TestFoo(0x1)"), or "" for a frame in the
// testing package itself.
func testName(frame string) string {
	fn, _, _ := strings.Cut(frame, "(")
	if strings.HasPrefix(fn, "testing.") {
		return ""
	}
	fn = fn[strings.LastIndex(fn, "/")+1:]
	_, name, _ := strings.Cut(fn, ".")
	return name
}
