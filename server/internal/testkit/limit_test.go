package testkit

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A dump as runtime.Stack prints it in a test binary (Go 1.27): goroutine 1 runs testing.runTests, 7 is a top-level
// test paused in t.Parallel, 8 a top-level test waiting for its subtest 9, 10 a top-level test running its cleanups and
// 11 a goroutine a test started.
const dumpFixture = `goroutine 9 [running]:
example.com/pkg.TestTop.func1.1()
	/src/pkg/top_test.go:22 +0x2c
testing.(*common).Cleanup.func1()
	/go/src/testing/testing.go:1311 +0xc4
testing.(*common).runCleanup(0x1898bbf46c8, 0x0?)
	/go/src/testing/testing.go:1594 +0x1ab
testing.tRunner.func2()
	/go/src/testing/testing.go:1904 +0x31
testing.tRunner(0x1898bbf46c8, 0x6d78e8)
	/go/src/testing/testing.go:1934 +0x12e
created by testing.(*T).Run in goroutine 8
	/go/src/testing/testing.go:1997 +0x465

goroutine 1 [chan receive]:
testing.(*T).Run(0x1898bbf4008, {0x555829?, 0x1898bbddaa0?}, 0x6d7840)
	/go/src/testing/testing.go:2005 +0x485
testing.runTests.func1(0x1898bbf4008)
	/go/src/testing/testing.go:2477 +0x37
testing.tRunner(0x1898bbf4008, 0x1898bbddbc8)
	/go/src/testing/testing.go:1934 +0x12e
testing.runTests({0x555830, 0x7}, {0x555830, 0x7}, 0x1898bad00c0, {0x6f3950, 0x2, 0x2}, {0xc2bd7741745d9a69, 0x8bb2ca9ba0, ...})
	/go/src/testing/testing.go:2475 +0x4b4
testing.(*M).Run(0x1898bbac140)
	/go/src/testing/testing.go:2337 +0x6c5
main.main()
	_testmain.go:48 +0x9b

goroutine 7 [chan receive]:
testing.(*T).Parallel(0x1898bbf4248)
	/go/src/testing/testing.go:1708 +0x1f9
example.com/pkg.TestPar(0x1898bbf4248?)
	/src/pkg/par_test.go:16 +0x25
testing.tRunner(0x1898bbf4248, 0x6d7838)
	/go/src/testing/testing.go:1934 +0x12e
created by testing.(*T).Run in goroutine 1
	/go/src/testing/testing.go:1997 +0x465

goroutine 8 [chan receive, 3 minutes]:
testing.(*T).Run(0x1898bbf4488, {0x555103?, 0x4edc13?}, 0x6d78e8)
	/go/src/testing/testing.go:2005 +0x485
example.com/pkg.TestTop(0x1898bbf4488?)
	/src/pkg/top_test.go:21 +0x31
testing.tRunner(0x1898bbf4488, 0x6d7840)
	/go/src/testing/testing.go:1934 +0x12e
created by testing.(*T).Run in goroutine 1
	/go/src/testing/testing.go:1997 +0x465

goroutine 10 [sync.Mutex.Lock]:
sync.(*Mutex).Lock(...)
	/go/src/sync/mutex.go:46
example.com/pkg.TestDone.func1()
	/src/pkg/done_test.go:9 +0x2c
testing.(*common).Cleanup.func1()
	/go/src/testing/testing.go:1311 +0xc4
testing.(*common).runCleanup(0x1898bbf46c9, 0x0?)
	/go/src/testing/testing.go:1594 +0x1ab
testing.tRunner.func2()
	/go/src/testing/testing.go:1904 +0x31
testing.tRunner(0x1898bbf46c9, 0x6d78e9)
	/go/src/testing/testing.go:1934 +0x12e
created by testing.(*T).Run in goroutine 1
	/go/src/testing/testing.go:1997 +0x465

goroutine 11 [select]:
example.com/pkg.(*fake).serve(0x1898bbf4999)
	/src/pkg/fake_test.go:40 +0x55
created by example.com/pkg.TestTop in goroutine 8
	/src/pkg/top_test.go:20 +0x99
`

// Only the top-level tests that are running count: not the runner, a subtest, a test paused in t.Parallel or a
// goroutine a test started. A test running its cleanups counts, its name not shown there.
func TestTopLevelTestsReadsTheDump(t *testing.T) {
	got := topLevelTests(dumpFixture)
	if want := map[string]string{"8": "TestTop", "10": ""}; !maps.Equal(got, want) {
		t.Fatalf("topLevelTests = %v, want %v", got, want)
	}
	if got := topLevelTests(strings.ReplaceAll(dumpFixture, "testing.runTests(", "testing.elsewhere(")); len(got) != 0 {
		t.Fatalf("without the runner = %v, want none", got)
	}
}

// The running test is found in the binary's own stacks, by its name, and a subtest leaves it the only one: the frames
// the reader relies on are the ones this Go version prints.
func TestTopLevelTestsSeesTheRunningTest(t *testing.T) {
	names := func() []string {
		var names []string
		for _, name := range topLevelTests(string(allStacks(nil))) {
			names = append(names, name)
		}
		return names
	}
	if got := names(); len(got) != 1 || got[0] != t.Name() {
		t.Fatalf("running tests %q, want only %s", got, t.Name())
	}
	t.Run("subtest", func(t *testing.T) {
		if got := names(); len(got) != 1 || got[0] != "TestTopLevelTestsSeesTheRunningTest" {
			t.Fatalf("running tests %q from a subtest, want only its parent", got)
		}
	})
}

const hungChildEnv = "TESTKIT_LIMIT_HUNG_CHILD"

// A hung test ends the binary at the limit, not at -timeout, with its name and every goroutine's stack (#24464).
func TestLimitEndsAHungTest(t *testing.T) {
	start := time.Now()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLimitHungChild$", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), hungChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	took, text := time.Since(start), string(out)
	if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) || exit.ExitCode() == 0 {
		t.Fatalf("the hung test's binary ended with %v, want a failure; output:\n%s", err, text)
	}
	for _, want := range []string{
		"panic: test timed out: TestLimitHungChild ran for longer than the 300ms one test may take (testkit.LimitEachTest)",
		"\trunning tests:\n\t\tTestLimitHungChild (at least ", // a panic indents its message's lines, as with -timeout
		"testkit.TestLimitHungChild(", // the hung test's own stack, among every goroutine's
		"testkit.watchTests(",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the output lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "test timed out after") || took > time.Minute {
		t.Errorf("ended after %v by go test's -timeout, want the limit:\n%s", took, text)
	}
}

// TestLimitHungChild hangs under a 300 ms limit, in the binary TestLimitEndsAHungTest starts.
func TestLimitHungChild(t *testing.T) {
	if os.Getenv(hungChildEnv) != "1" {
		t.Skip("TestLimitEndsAHungTest runs it in a binary of its own")
	}
	go watchTests(300*time.Millisecond, 20*time.Millisecond, timedOut)
	<-make(chan struct{})
}
