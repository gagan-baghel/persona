package traex_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/integrations/traex/internal/fakeapp"
)

// fakeAppEnv is the env var that selects the re-exec fake app-server mode.
const fakeAppEnv = "TRAEX_FAKE_APP_SERVER"

// TestMain intercepts the re-execed helper process: when the test binary is
// launched with TRAEX_FAKE_APP_SERVER=1 it serves the fake JSON-RPC server on
// stdio and exits, never running the test suite.
func TestMain(m *testing.M) {
	if os.Getenv(fakeAppEnv) == "1" {
		code := fakeapp.ServeProcess(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// fakeAppBinary returns the current test binary path (the same binary re-exec
// serves the fake app-server via TestMain).
func fakeAppBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return exe
}

// startFakeApp runs the re-exec helper as a subprocess with an audit file. It
// returns the command plus audit path; callers do not need to manage it
// directly because the driver spawns it through apprun. This helper exists for
// direct fake-server unit checks if needed.
func startFakeApp(t *testing.T, home, audit string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(fakeAppBinary(t), "app-server", "--stdio")
	cmd.Env = append(os.Environ(),
		fakeAppEnv+"=1",
		"TRAEX_HOME="+home,
		"TRAEX_FAKE_AUDIT="+audit,
	)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fake app: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	return cmd
}

// writeRolloutSeed creates one deterministic rollout + history + owner lock
// for the discovery phases.
func writeRolloutSeed(t *testing.T, home, id string, withOwner bool) {
	t.Helper()
	day := filepath.Join(home, "sessions", "2026", "12", "18")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"timestamp":"2026-12-18T09:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/work/seed"}}` + "\n"
	user := `{"timestamp":"2026-12-18T09:00:05Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"seed question"}]}}` + "\n"
	assistant := `{"timestamp":"2026-12-18T09:00:06Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"seed answer"}]}}` + "\n"
	path := filepath.Join(day, "rollout-2026-12-18T09-00-00-"+id+".jsonl")
	if err := os.WriteFile(path, []byte(meta+user+assistant), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "history.jsonl"),
		[]byte(`{"session_id":"`+id+`","text":"seed question","ts":1797500000}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "session_index.jsonl"),
		[]byte(`{"id":"`+id+`","thread_name":"Seed conversation","updated_at":"2026-12-18T09:00:06Z"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if withOwner {
		dir := filepath.Join(home, "thread-writer-locks")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Use a live process (the test binary itself) so the owner is alive.
		owner := `{"pid":` + strconv.Itoa(os.Getpid()) + `,"process_name":"traex app-server"}`
		if err := os.WriteFile(filepath.Join(dir, id+".owner.json"), []byte(owner), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// appendRaw appends raw (optionally unterminated) bytes to the seed rollout.
func appendRaw(t *testing.T, home, id, fragment string, terminate bool) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("rollout glob for %s: %v", id, err)
	}
	f, err := os.OpenFile(matches[0], os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(fragment); err != nil {
		t.Fatal(err)
	}
	if terminate {
		if _, err := f.WriteString("\n"); err != nil {
			t.Fatal(err)
		}
	}
}

// appendRolloutLine appends one complete JSONL line (with newline).
func appendRolloutLine(t *testing.T, home, id, line string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("rollout for %s not found: %v", id, err)
	}
	f, err := os.OpenFile(matches[0], os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

// waitFor polls a predicate until it returns true or the timeout.
func waitFor(t *testing.T, timeout time.Duration, pred func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pred() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !pred() {
		t.Fatal("timed out waiting: " + msg)
	}
}

func runtimeGOOS() string { return runtime.GOOS }
