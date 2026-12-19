//go:build windows

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/osproc"
)

// TestSupervisorHelper is not a test: the tests below run this binary as the programs the supervisor looks after.
func TestSupervisorHelper(t *testing.T) {
	switch os.Getenv("SUPERVISE_TEST_ROLE") {
	case "exit": // a program that ends at once, leaving a mark
		f, _ := os.OpenFile(os.Getenv("SUPERVISE_TEST_FILE"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, os.Getpid())
		f.Close()
		os.Exit(3)
	case "restart": // a node that asks to be started again at once, as after an update
		f, _ := os.OpenFile(os.Getenv("SUPERVISE_TEST_FILE"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, os.Getpid())
		f.Close()
		os.Exit(nodeproto.RestartExitCode)
	case "supervisor": // killWithMe, then a child that would run for a minute; its pid on stdout
		if err := killWithMe(); err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		child := exec.Command(os.Args[0], "-test.run=TestSupervisorHelper")
		child.Env = append(os.Environ(), "SUPERVISE_TEST_ROLE=sleep")
		if err := child.Start(); err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		fmt.Println(child.Process.Pid)
		time.Sleep(time.Minute)
		os.Exit(0)
	case "supervisor-breakaway": // killWithMe, verify 0x2800, start one normal child and one breakaway child
		if err := killWithMe(); err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		if err := osproc.CheckRunnerBreakaway(); err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		_, flags, err := osproc.CurrentJobLimitFlags()
		if err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		normal := exec.Command(os.Args[0], "-test.run=TestSupervisorHelper")
		normal.Env = append(os.Environ(), "SUPERVISE_TEST_ROLE=sleep")
		if err := normal.Start(); err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		detached := osproc.RunnerCommand(os.Args[0], []string{"-test.run=TestSupervisorHelper"}, "breakaway-child")
		detached.Env = append(os.Environ(), "SUPERVISE_TEST_ROLE=sleep")
		if err := osproc.StartRunnerCommand(detached); err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		fmt.Printf("%d %d 0x%08x\n", normal.Process.Pid, detached.Process.Pid, flags)
		select {}
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

func TestKeepRunningStartsItAgain(t *testing.T) {
	marks := filepath.Join(t.TempDir(), "marks")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var logged strings.Builder
	go func() {
		defer close(done)
		keepRunning(ctx, log.New(&logged, "", 0), "helper", 50*time.Millisecond, func() *exec.Cmd {
			cmd := exec.Command(os.Args[0], "-test.run=TestSupervisorHelper")
			cmd.Env = append(os.Environ(), "SUPERVISE_TEST_ROLE=exit", "SUPERVISE_TEST_FILE="+marks)
			return cmd
		})
	}()
	waitStarts(t, marks, 3, logged.String)
	cancel()
	<-done
	if !strings.Contains(logged.String(), "helper ended after") || !strings.Contains(logged.String(), "exit status 3") {
		t.Fatalf("log:\n%s", logged.String())
	}
}

// A node that installed an update asks with its exit code to be started again at once, not after the restart delay;
// one that keeps asking right after it starts waits the delay like any other exit.
func TestKeepRunningRestartsAtOnceWhenAsked(t *testing.T) {
	marks := filepath.Join(t.TempDir(), "marks")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var logged lockedBuilder
	go func() {
		defer close(done)
		keepRunning(ctx, log.New(&logged, "", 0), "node", time.Minute, func() *exec.Cmd {
			cmd := exec.Command(os.Args[0], "-test.run=TestSupervisorHelper")
			cmd.Env = append(os.Environ(), "SUPERVISE_TEST_ROLE=restart", "SUPERVISE_TEST_FILE="+marks)
			return cmd
		})
	}()
	waitStarts(t, marks, 2, logged.String)
	time.Sleep(2 * time.Second) // sleep-ok: long enough for a third start, were the delay skipped again
	if n := countStarts(marks); n != 2 {
		t.Fatalf("a node asking again right after it started was restarted at once (%d starts); log:\n%s", n, logged.String())
	}
	cancel()
	<-done
	if !strings.Contains(logged.String(), "asking to start again: starting it now") || !strings.Contains(logged.String(), "starting it again in 1m0s") {
		t.Fatalf("log:\n%s", logged.String())
	}
}

// countStarts is how many times a helper program has started: each start appends its pid as a line to marks.
func countStarts(marks string) int {
	b, _ := os.ReadFile(marks)
	return strings.Count(string(b), "\n")
}

// waitStarts polls until the helper program has started at least n times, or fails the test after 20 seconds.
func waitStarts(t *testing.T, marks string, n int, logged func() string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for countStarts(marks) < n {
		if time.Now().After(deadline) {
			t.Fatalf("started %d times, want %d; log:\n%s", countStarts(marks), n, logged())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// lockedBuilder is a strings.Builder the supervisor's logger may write while the test reads it.
type lockedBuilder struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuilder) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuilder) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// persona-link starts once the node has made its socket anew; a leftover socket file from before does not count.
func TestWaitListening(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "node-attach.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(sock, old, old); err != nil { // left by a node that ran an hour ago
		t.Fatal(err)
	}
	began := time.Now()
	if waitListening(sock, began, 300*time.Millisecond) {
		t.Fatal("a leftover socket file counted as the new node listening")
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = os.Remove(sock)
		_ = os.WriteFile(sock, nil, 0o600) // the node removes it and listens anew
	}()
	start := time.Now()
	if !waitListening(sock, began, 5*time.Second) {
		t.Fatal("the new socket was not seen")
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("waited %v for a socket made after 200 ms", waited)
	}
	if waitListening(filepath.Join(t.TempDir(), "none.sock"), began, 200*time.Millisecond) {
		t.Fatal("no socket at all counted")
	}
}

// What the job is for: when the supervisor ends, however it ends (the task ended, a crash), what it started ends too.
func TestWhatTheSupervisorStartsEndsWithIt(t *testing.T) {
	sup := exec.Command(os.Args[0], "-test.run=TestSupervisorHelper")
	sup.Env = append(os.Environ(), "SUPERVISE_TEST_ROLE=supervisor")
	out, err := sup.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := sup.Start(); err != nil {
		t.Fatal(err)
	}
	defer sup.Process.Kill()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("supervisor said %q", line)
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(child)
	if ev, _ := windows.WaitForSingleObject(child, 0); ev != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("the child is not running")
	}
	if err := sup.Process.Kill(); err != nil { // TerminateProcess: no chance to clean up
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, out)
	_ = sup.Wait()
	if ev, _ := windows.WaitForSingleObject(child, 10_000); ev != windows.WAIT_OBJECT_0 {
		t.Fatal("the child outlived the supervisor")
	}
}

// A session host launched with CREATE_BREAKAWAY_FROM_JOB (osproc.RunnerCommand) breaks away from killWithMe's
// Job Object (0x2800) and survives when the supervisor ends, while a normal child is still terminated with it.
func TestSupervisorJobAllowsBreakawayChildToSurvive(t *testing.T) {
	if supervisorJobLimitFlags != (windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK) {
		t.Fatalf("supervisorJobLimitFlags = 0x%08x, want 0x%08x",
			supervisorJobLimitFlags, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE|windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK)
	}
	sup := exec.Command(os.Args[0], "-test.run=TestSupervisorHelper")
	sup.Env = append(os.Environ(), "SUPERVISE_TEST_ROLE=supervisor-breakaway")
	out, err := sup.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := sup.Start(); err != nil {
		t.Fatal(err)
	}
	defer sup.Process.Kill()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(line)
	if len(fields) != 3 {
		t.Fatalf("supervisor-breakaway said %q", line)
	}
	normalPID, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatalf("normal pid in %q: %v", line, err)
	}
	breakawayPID, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatalf("breakaway pid in %q: %v", line, err)
	}
	flags, err := strconv.ParseUint(strings.TrimPrefix(fields[2], "0x"), 16, 32)
	if err != nil {
		t.Fatalf("limit flags in %q: %v", line, err)
	}
	if uint32(flags)&supervisorJobLimitFlags != supervisorJobLimitFlags {
		t.Fatalf("job limit flags = 0x%08x, want 0x%08x", flags, supervisorJobLimitFlags)
	}

	normalHandle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(normalPID))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = windows.TerminateProcess(normalHandle, 0)
		_ = windows.CloseHandle(normalHandle)
	})

	breakawayHandle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(breakawayPID))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = windows.TerminateProcess(breakawayHandle, 0)
		_ = windows.CloseHandle(breakawayHandle)
	})

	if err := sup.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, out)
	_ = sup.Wait()

	if ev, _ := windows.WaitForSingleObject(normalHandle, 10_000); ev != windows.WAIT_OBJECT_0 {
		t.Fatal("normal child outlived the supervisor")
	}
	if ev, _ := windows.WaitForSingleObject(breakawayHandle, 0); ev != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("breakaway child died when the supervisor exited")
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(breakawayHandle, &exitCode); err != nil || exitCode != 259 {
		t.Fatalf("breakaway child exitCode = %d (err=%v), want 259 (STILL_ACTIVE)", exitCode, err)
	}
}
