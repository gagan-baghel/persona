package noderunner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/nwverse/persona/server/internal/osproc"
	"golang.org/x/sys/windows"
)

var (
	consoleKernel32       = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleWindow  = consoleKernel32.NewProc("GetConsoleWindow")
	procGetConsoleProcess = consoleKernel32.NewProc("GetConsoleProcessList")
)

// consoleState is what a process reports about its console: how many processes share it (0: it has none) and the
// console's window (0: none, the CREATE_NO_WINDOW case; a visible console has one, Windows Terminal's included).
type consoleState struct {
	Processes uint32  `json:"processes"`
	Window    uintptr `json:"window"`
}

func ownConsole() consoleState {
	pids := make([]uint32, 64)
	n, _, _ := procGetConsoleProcess.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	hwnd, _, _ := procGetConsoleWindow.Call()
	return consoleState{Processes: uint32(n), Window: hwnd}
}

func writeConsoleState(path string) error {
	data, err := json.Marshal(ownConsole())
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// TestHostedChildOfConsolelessRunnerHasNoWindow is #24417: a runner has no console (RunnerCommand starts it
// DETACHED_PROCESS), and a console program it hosts used to get a new console of its own, which Windows 11's default
// terminal shows as a Windows Terminal window, one for every Antigravity companion start. The hosted child must have
// a console (what it starts inherits it instead of getting a new one) without a window.
func TestHostedChildOfConsolelessRunnerHasNoWindow(t *testing.T) {
	dir, err := os.MkdirTemp("", "nrw-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	runner := exec.Command(os.Args[0], "-test.run=^TestConsolelessRunnerHelper$")
	runner.Env = append(os.Environ(), "PERSONA_TEST_CONSOLE_DIR="+dir)
	// The runner's console state: RunnerCommand's DETACHED_PROCESS (its CREATE_NO_WINDOW is ignored with it). Its
	// CREATE_BREAKAWAY_FROM_JOB has nothing to do with consoles and fails in a Job that does not allow it.
	runner.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
	if err = runner.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- runner.Wait() }()
	defer func() {
		_ = osproc.StopGroup(runner.Process.Pid, true)
		<-done
	}()
	read := func(name string) (consoleState, bool) {
		var s consoleState
		data, err := os.ReadFile(filepath.Join(dir, name))
		return s, err == nil && json.Unmarshal(data, &s) == nil
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, ok := read("child.json"); ok {
			break
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("the runner ended before its child reported: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("the hosted child did not report its console within 30 s")
		}
	}
	runnerState, ok := read("runner.json")
	if !ok || runnerState.Processes != 0 {
		t.Fatalf("the stand-in runner has a console (%+v, read %v): the test does not reproduce a runner", runnerState, ok)
	}
	child, _ := read("child.json")
	if child.Processes == 0 {
		t.Fatal("the hosted child has no console: every console program it starts would get a new one, and a window")
	}
	if child.Window != 0 {
		t.Fatalf("the hosted child's console has a window (%#x): Windows 11 shows it in Windows Terminal", child.Window)
	}
}

// TestConsolelessRunnerHelper is the runner TestHostedChildOfConsolelessRunnerHasNoWindow starts: it records its own
// console state, then hosts TestHostedChildConsoleReport through Run, as a runner hosts a runtime.
func TestConsolelessRunnerHelper(t *testing.T) {
	dir := os.Getenv("PERSONA_TEST_CONSOLE_DIR")
	if dir == "" {
		return
	}
	if err := writeConsoleState(filepath.Join(dir, "runner.json")); err != nil {
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := Run(ctx, Options{dataDir: dir, conv: "console", command: []string{os.Args[0], "-test.run=^TestHostedChildConsoleReport$"}})
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		os.Exit(3)
	}
	os.Exit(0)
}

// TestHostedChildConsoleReport is the hosted child: it records its console state and exits.
func TestHostedChildConsoleReport(t *testing.T) {
	dir := os.Getenv("PERSONA_TEST_CONSOLE_DIR")
	if dir == "" {
		return
	}
	if err := writeConsoleState(filepath.Join(dir, "child.json")); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}
