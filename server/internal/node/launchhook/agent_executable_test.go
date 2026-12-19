package launchhook

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingLookup is a login-shell lookup that settles every lookup with answer() and counts its calls.
func countingLookup(answer func() string) (func(context.Context, string) (string, bool), *atomic.Int32) {
	var calls atomic.Int32
	return func(context.Context, string) (string, bool) {
		calls.Add(1)
		return answer(), true
	}, &calls
}

// A CLI the login shell does not find either is not looked for in that shell again on the next ordinary read, until
// the launcher list is read again (a refresh), the PATH setup is invalidated or the miss's TTL passes (#35407).
func TestAMissStandsWhileItsListDoes(t *testing.T) {
	b := NewExecutableBook(10*time.Minute, time.Minute, time.Second)
	lookup, calls := countingLookup(func() string { return "" })
	at := time.Unix(1_000_000, 0)
	find := func(listed Listed, now time.Time, want int32, why string) {
		t.Helper()
		if got := b.Find("codex", listed, now, lookup); got != "" {
			t.Fatalf("%s: found %q", why, got)
		}
		if got := calls.Load(); got != want {
			t.Fatalf("%s: %d login shells, want %d", why, got, want)
		}
	}
	find(ListedAs(3, 1), at, 1, "first read")
	find(ListedAs(3, 1), at.Add(time.Minute), 1, "second ordinary read")
	find(ListedAs(4, 1), at.Add(time.Minute), 2, "after the list was read again")
	find(ListedAs(4, 1), at.Add(2*time.Minute), 2, "an ordinary read after that")
	find(ListedAs(4, 2), at.Add(2*time.Minute), 3, "after the PATH setup changed")
	find(ListedAs(4, 2), at.Add(3*time.Minute), 3, "an ordinary read after that")
	find(ListedAs(4, 2), at.Add(12*time.Minute+time.Second), 4, "after the TTL")
	b.Forget("codex")
	find(ListedAs(4, 2), at.Add(12*time.Minute+time.Second), 5, "after Forget")
}

// A CLI the login shell finds is answered as before: looked up once, then from the book while it is an executable,
// and looked up again once it is gone. A hit drops an earlier miss.
func TestAHitIsKeptWhileItIsAnExecutable(t *testing.T) {
	b := NewExecutableBook(10*time.Minute, time.Minute, time.Second)
	cli := filepath.Join(t.TempDir(), "codex")
	var installed atomic.Bool
	lookup, calls := countingLookup(func() string {
		if installed.Load() {
			return cli
		}
		return ""
	})
	listed, now := ListedAs(1, 0), time.Unix(1_000_000, 0)
	if got := b.Find("codex", listed, now, lookup); got != "" {
		t.Fatalf("found %q before it was installed", got)
	}
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	installed.Store(true)
	refreshed := ListedAs(2, 0)
	for i := range 2 {
		if got := b.Find("codex", refreshed, now, lookup); got != cli {
			t.Fatalf("read %d: %q, want %q", i, got, cli)
		}
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("%d login shells, want 2: one miss, one hit, then the book", got)
	}
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	installed.Store(false)
	if got := b.Find("codex", refreshed, now, lookup); got != "" || calls.Load() != 3 {
		t.Fatalf("after the CLI went: %q, %d login shells, want a new lookup", got, calls.Load())
	}
}

// A path the shell prints that is not an executable is a miss.
func TestANonExecutableAnswerIsAMiss(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("every file is an executable on Windows")
	}
	b := NewExecutableBook(10*time.Minute, time.Minute, time.Second)
	file := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lookup, calls := countingLookup(func() string { return file })
	listed, now := ListedAs(1, 0), time.Unix(1_000_000, 0)
	for range 2 {
		if got := b.Find("codex", listed, now, lookup); got != "" {
			t.Fatalf("found the non-executable %q", got)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("%d login shells, want 1", got)
	}
}

// Each lookup gets the book's timeout.
func TestALookupGetsTheTimeout(t *testing.T) {
	b := NewExecutableBook(time.Minute, time.Minute, 5*time.Second)
	var left time.Duration
	b.Find("codex", ListedAs(0, 0), time.Now(), func(ctx context.Context, _ string) (string, bool) {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("no deadline")
		}
		left = time.Until(deadline)
		return "", true
	})
	if left <= 0 || left > 5*time.Second {
		t.Fatalf("deadline in %v, want within 5s", left)
	}
}

// A miss the shell did not settle (it exited before the lookup ran or timed out) says nothing about the CLI: it stands
// only the book's retryAfter, not the list's TTL, so a transient startup failure cannot hide an installed CLI for long.
func TestAnUnsettledMissIsRetriedSooner(t *testing.T) {
	b := NewExecutableBook(10*time.Minute, time.Minute, time.Second)
	var calls atomic.Int32
	settled := false
	lookup := func(context.Context, string) (string, bool) {
		calls.Add(1)
		return "", settled
	}
	listed, at := ListedAs(1, 0), time.Unix(1_000_000, 0)
	find := func(now time.Time, want int32, why string) {
		t.Helper()
		if got := b.Find("codex", listed, now, lookup); got != "" {
			t.Fatalf("%s: found %q", why, got)
		}
		if got := calls.Load(); got != want {
			t.Fatalf("%s: %d login shells, want %d", why, got, want)
		}
	}
	find(at, 1, "an unsettled first read")
	find(at.Add(30*time.Second), 1, "within retryAfter")
	find(at.Add(time.Minute+time.Second), 2, "after retryAfter")
	settled = true
	find(at.Add(2*time.Minute+2*time.Second), 3, "after retryAfter again, now settled")
	find(at.Add(5*time.Minute), 3, "a settled miss stands past retryAfter")
}

// Two reads that look at once: the lookup that started first and answers last does not replace the newer answer. A
// failing older lookup leaves the path the newer one found, and later reads keep answering it without a shell.
func TestAnOlderLookupDoesNotReplaceANewerAnswer(t *testing.T) {
	b := NewExecutableBook(10*time.Minute, time.Minute, time.Second)
	cli := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	listed, now := ListedAs(1, 0), time.Unix(1_000_000, 0)
	entered, release := make(chan struct{}), make(chan struct{})
	older := make(chan string, 1)
	go func() {
		older <- b.Find("codex", listed, now, func(context.Context, string) (string, bool) {
			close(entered)
			<-release
			return "", true // the shell, started before the CLI was on its PATH, settles a miss
		})
	}()
	<-entered
	if got := b.Find("codex", listed, now, func(context.Context, string) (string, bool) { return cli, true }); got != cli {
		t.Fatalf("newer lookup: %q, want %q", got, cli)
	}
	close(release)
	if got := <-older; got != cli {
		t.Fatalf("older lookup answered %q, want the newer %q", got, cli)
	}
	lookup, calls := countingLookup(func() string { return "" })
	if got := b.Find("codex", listed, now, lookup); got != cli || calls.Load() != 0 {
		t.Fatalf("after both: %q with %d login shells, want %q from the book", got, calls.Load(), cli)
	}
}

// On Windows a missing command is a settled miss like on POSIX: Get-Command does not stop the script, and the script
// prints the missing marker after a lookup that found nothing (#35407). A PowerShell that stops before the lookup
// still prints no marker, so that stays unsettled.
func TestTheWindowsAgentPathScriptSettlesAMissingCommand(t *testing.T) {
	script := AgentPathScript(true, "'persona-test-cli'")
	for _, want := range []string{
		"Get-Command -Name 'persona-test-cli' -CommandType Application -ErrorAction SilentlyContinue",
		"if ($personaAgentCommand) { [Console]::Out.Write('" + agentPathBegin + "' + $personaAgentCommand.Source + '" +
			agentPathEnd + "') }",
		"else { [Console]::Out.Write('" + agentPathMissing + "') }",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("Windows script %q\nlacks %q", script, want)
		}
	}
	if strings.Contains(script, "-ErrorAction Stop") {
		t.Errorf("Windows script stops on a missing command, so its miss reads as an early exit: %q", script)
	}
	if path, settled := ParseAgentPath("profile banner\r\n" + agentPathMissing); path != "" || !settled {
		t.Errorf("missing marker: %q settled=%v, want a settled miss", path, settled)
	}
}

// ParseAgentPath believes only the markers: a path the rc files print around the lookup is not the answer.
func TestParseAgentPathReadsOnlyTheMarkers(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "codex")
	for _, c := range []struct {
		out, path string
		settled   bool
	}{
		{agentPathBegin + abs + agentPathEnd, abs, true},
		{"rc text " + agentPathBegin + abs + agentPathEnd + " more rc text", abs, true},
		{agentPathMissing, "", true},
		{agentPathBegin + "codex" + agentPathEnd, "", true}, // a function or alias of that name
		{agentPathBegin + abs + "\n" + abs + agentPathEnd, "", true},
		{abs + "\n", "", false}, // the rc files printed a path and the shell stopped before the lookup
		{agentPathBegin + abs, "", false},
		{"", "", false},
	} {
		if path, settled := ParseAgentPath(c.out); path != c.path || settled != c.settled {
			t.Errorf("ParseAgentPath(%q) = %q, %v; want %q, %v", c.out, path, settled, c.path, c.settled)
		}
	}
}

// The POSIX script, run by a real bash (a login shell is the user's bash or zsh; dash has no builtin): a found command,
// a missing one, and a shell that stops before the lookup.
func TestThePOSIXAgentPathScriptRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	run := func(script string) string {
		t.Helper()
		out, _ := exec.Command(sh, "-c", script).Output()
		return string(out)
	}
	if path, settled := ParseAgentPath(run(AgentPathScript(false, "'bash'"))); !filepath.IsAbs(path) || !settled {
		t.Errorf("bash: %q settled=%v", path, settled)
	}
	missing := AgentPathScript(false, "'persona-test-no-such-cli-35407'")
	if path, settled := ParseAgentPath(run(missing)); path != "" || !settled {
		t.Errorf("missing: %q settled=%v, want a settled miss", path, settled)
	}
	if path, settled := ParseAgentPath(run("exit 0\n" + missing)); path != "" || settled {
		t.Errorf("stopped first: %q settled=%v, want unsettled", path, settled)
	}
}
