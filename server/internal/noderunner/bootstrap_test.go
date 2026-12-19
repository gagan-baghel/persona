package noderunner

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/testhome"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "runner" && os.Getenv("PERSONA_TEST_BOOTSTRAP_HELPER") != "" {
		runBootstrapTestHelper(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "runner" && os.Getenv("PERSONA_TEST_REAL_RUNNER") == "1" { // the real runner
		if err := Command(context.Background(), os.Args[2:], "test"); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(testhome.Main(m.Run))
}

func TestTestsRunInAThrowAwayHome(t *testing.T) {
	current, legacy := compat.EnvNames("PERSONA_HOME")
	if !testhome.Active() || os.Getenv(current) != "" || os.Getenv(legacy) != "" {
		t.Fatalf("not isolated: active %v, %s=%q, %s=%q", testhome.Active(), current, os.Getenv(current), legacy, os.Getenv(legacy))
	}
}

func runBootstrapTestHelper(args []string) {
	mode := os.Getenv("PERSONA_TEST_BOOTSTRAP_HELPER")
	if mode == "exit-before-connect" {
		os.Exit(2)
	}
	fs := flag.NewFlagSet("runner", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	_ = fs.String("data-dir", "", "")
	_ = fs.String("log-dir", "", "")
	_ = fs.String("conv", "", "")
	bootstrap := fs.String("bootstrap", "", "")
	if err := fs.Parse(args); err != nil {
		os.Exit(3)
	}
	writeIdentity := func() {
		pidFile := os.Getenv("PERSONA_TEST_BOOTSTRAP_PIDFILE")
		if pidFile == "" {
			os.Exit(4)
		}
		pid := os.Getpid()
		id := osproc.Identify(pid)
		tmp := pidFile + ".tmp"
		if err := os.WriteFile(tmp, []byte(fmt.Sprintf("%d %s", pid, id.Start)), 0600); err != nil {
			os.Exit(5)
		}
		if err := os.Rename(tmp, pidFile); err != nil {
			os.Exit(6)
		}
	}
	switch mode {
	case "hang-before-connect":
		writeIdentity()
		<-time.NewTimer(time.Hour).C
	case "hang-after-connect", "bad-endpoints-and-hang":
		c, err := net.DialTimeout("unix", *bootstrap, 5*time.Second)
		if err != nil {
			os.Exit(7)
		}
		defer c.Close()
		var res runnerproto.Resources
		if err := json.NewDecoder(c).Decode(&res); err != nil {
			os.Exit(8)
		}
		writeIdentity()
		if mode == "bad-endpoints-and-hang" {
			_, _ = io.WriteString(c, "not-json\n")
		}
		<-time.NewTimer(time.Hour).C
	default:
		os.Exit(9)
	}
}

func readBootstrapIdentity(t *testing.T, pidFile string) (int, osproc.ProcIdentity, bool) {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, osproc.ProcIdentity{}, false
	}
	parts := strings.SplitN(strings.TrimSpace(string(b)), " ", 2)
	pid, err := strconv.Atoi(parts[0])
	if err != nil || pid <= 1 {
		t.Fatalf("invalid helper identity %q: %v", string(b), err)
	}
	var id osproc.ProcIdentity
	if len(parts) == 2 {
		id.Start = parts[1]
	}
	t.Cleanup(func() {
		if id.Start != "" {
			if id.StillIs(pid) {
				_ = osproc.StopGroup(pid, true)
				_ = id.KillIfStill(pid)
			}
			return
		}
		_ = osproc.StopGroup(pid, true)
		_ = osproc.Kill(pid)
	})
	return pid, id, true
}

func waitBootstrapIdentity(t *testing.T, pidFile string, prepErr <-chan error) (int, osproc.ProcIdentity) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case err := <-prepErr:
			t.Fatalf("Prepare returned before helper started: %v", err)
		case <-deadline.C:
			t.Fatalf("timed out waiting for helper pid file %s", pidFile)
		case <-tick.C:
			if pid, id, ok := readBootstrapIdentity(t, pidFile); ok {
				return pid, id
			}
		}
	}
}

func assertHelperGone(t *testing.T, pid int, id osproc.ProcIdentity, where string) {
	t.Helper()
	if id.Start != "" {
		if id.StillIs(pid) {
			t.Fatalf("detached helper pid %d still alive after %s", pid, where)
		}
		return
	}
	if osproc.AliveMine(pid) {
		t.Fatalf("detached helper pid %d still alive after %s", pid, where)
	}
}

func TestPrepareCancelBeforeConnectKillsChild(t *testing.T) {
	dir, err := os.MkdirTemp("", "nrp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	pidFile := filepath.Join(dir, "helper.pid")
	t.Setenv("PERSONA_TEST_BOOTSTRAP_HELPER", "hang-before-connect")
	t.Setenv("PERSONA_TEST_BOOTSTRAP_PIDFILE", pidFile)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		p, err := Prepare(ctx, os.Args[0], dir, filepath.Join(dir, "logs"), "cancel-accept", runnerproto.Resources{})
		if p != nil {
			_ = p.Close()
		}
		errCh <- err
	}()

	pid, id := waitBootstrapIdentity(t, pidFile, errCh)
	cancel()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Prepare succeeded despite cancellation")
		}
	case <-timer.C:
		t.Fatal("Prepare did not return after context cancellation")
	}

	assertHelperGone(t, pid, id, "Prepare failed on Accept")
}

func TestPrepareExitBeforeConnectUnblocksAccept(t *testing.T) {
	dir, err := os.MkdirTemp("", "nrp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("PERSONA_TEST_BOOTSTRAP_HELPER", "exit-before-connect")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		p, err := Prepare(ctx, os.Args[0], dir, filepath.Join(dir, "logs"), "early-exit", runnerproto.Resources{})
		if p != nil {
			_ = p.Close()
		}
		errCh <- err
	}()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Prepare succeeded despite helper exiting immediately")
		}
	case <-timer.C:
		cancel()
		t.Fatal("Prepare hung in Accept after child exited without connecting")
	}
}

func TestPrepareCancelDuringResourceExchangeKillsChild(t *testing.T) {
	dir, err := os.MkdirTemp("", "nrp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	pidFile := filepath.Join(dir, "helper.pid")
	t.Setenv("PERSONA_TEST_BOOTSTRAP_HELPER", "hang-after-connect")
	t.Setenv("PERSONA_TEST_BOOTSTRAP_PIDFILE", pidFile)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		p, err := Prepare(ctx, os.Args[0], dir, filepath.Join(dir, "logs"), "cancel-exchange", runnerproto.Resources{})
		if p != nil {
			_ = p.Close()
		}
		errCh <- err
	}()

	pid, id := waitBootstrapIdentity(t, pidFile, errCh)
	cancel()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Prepare succeeded despite cancellation during resource exchange")
		}
	case <-timer.C:
		t.Fatal("Prepare ignored context cancellation during resource exchange")
	}

	assertHelperGone(t, pid, id, "Prepare failed on cancel during resource exchange")
}

func TestPrepareDecodeErrorKillsChild(t *testing.T) {
	dir, err := os.MkdirTemp("", "nrp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	pidFile := filepath.Join(dir, "helper.pid")
	t.Setenv("PERSONA_TEST_BOOTSTRAP_HELPER", "bad-endpoints-and-hang")
	t.Setenv("PERSONA_TEST_BOOTSTRAP_PIDFILE", pidFile)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		p, err := Prepare(ctx, os.Args[0], dir, filepath.Join(dir, "logs"), "bad-endpoints", runnerproto.Resources{})
		if p != nil {
			_ = p.Close()
		}
		errCh <- err
	}()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Prepare succeeded despite malformed endpoints payload")
		}
	case <-timer.C:
		t.Fatal("Prepare did not return after malformed endpoints payload")
	}

	pid, id, ok := readBootstrapIdentity(t, pidFile)
	if !ok {
		t.Fatalf("missing helper identity file %s", pidFile)
	}
	assertHelperGone(t, pid, id, "Prepare failed decoding endpoints")
}

// A child the runner cannot start (here its working directory is gone) fails the launch with why, as a direct start's
// error says it: the node shows it in the conversation's start failure (start claude: …).
func TestLaunchSaysWhyTheChildCouldNotStart(t *testing.T) {
	t.Setenv("PERSONA_TEST_REAL_RUNNER", "1")
	dir, err := os.MkdirTemp("", "nr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := Prepare(ctx, binary, dir, filepath.Join(dir, "logs"), "launch-error", runnerproto.Resources{})
	if err != nil {
		t.Fatal(err)
	}
	_, m, err := p.Launch(ctx, runnerproto.Child{Argv: []string{binary, "-test.run=^$"}, Cwd: filepath.Join(dir, "gone")})
	if err == nil {
		t.Fatal("a child launched in a directory that is gone")
	}
	cause, ok := strings.CutPrefix(err.Error(), "runner child launch failed: ")
	if !ok || cause == "" || runtime.GOOS != "windows" && !strings.Contains(cause, syscall.ENOENT.Error()) {
		t.Fatalf("launch error %q, want why the child could not start", err)
	}
	if m.ChildPID != 0 || m.LaunchFailure == nil || m.LaunchFailure.Code != runnerproto.LaunchFailureChildStart {
		t.Fatalf("a child that never started: metadata %+v, failure %+v", m, m.LaunchFailure)
	}
	p.Wait() // the runner ends by itself
}
