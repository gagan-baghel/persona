package nodeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// assistantPATHBlockForTest is the historical on-disk format, written independently
// of the production formatter so the regression test also compiles against the old code.
func assistantPATHBlockForTest(bin string) []byte {
	quoted := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
	return []byte("\n# Persona managed command path, after the Claude shell snapshot.\n" +
		"if [ \"${PATH%%:*}\" != " + quoted + " ]; then\n" +
		"  export PATH=" + quoted + "${PATH:+:\"$PATH\"}\n" +
		"fi\n")
}

func assistantSessionStart(t *testing.T, bin, envFile string) []byte {
	t.Helper()
	t.Setenv("PERSONA_HOME", t.TempDir())
	t.Setenv("PERSONA_ASSISTANT", "1")
	t.Setenv("PERSONA_ASSISTANT_BIN", bin)
	t.Setenv("PERSONA_LARK_CLI_GATE", "")
	t.Setenv("LARKSUITE_CLI_PROFILE", "private-profile")
	t.Setenv("CLAUDE_ENV_FILE", envFile)
	var out bytes.Buffer
	RunHook(context.Background(), nil, strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"synthetic-session"}`), &out)
	return out.Bytes()
}

func TestClaudeSessionStartRestoresPathAfterSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Claude Bash environment")
	}
	base := t.TempDir()
	bin := filepath.Join(base, "managed ' $ literal")
	raw := filepath.Join(base, "raw")
	for _, p := range []string{bin, raw} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{filepath.Join(bin, "ol"): "gate", filepath.Join(raw, "lark-cli"): "raw"} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' "+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(base, "session-env.sh")
	if err := os.WriteFile(envFile, []byte("export KEEP_MARKER=preserved\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assistantSessionStart(t, bin, envFile)
	// Resume can run the hook again. Re-sourcing must not duplicate the PATH prefix.
	assistantSessionStart(t, bin, envFile)
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private-profile") {
		t.Fatal("profile leaked into a shell file")
	}
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			program, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(err)
			}
			flags := []string{"--noprofile", "--norc", "-c"}
			if shell == "zsh" {
				flags = []string{"-f", "-c"}
			}
			// Claude runs the snapshot first, then CLAUDE_ENV_FILE, then user source.
			script := `PATH="$2:/usr/bin:/bin"; . "$1"; . "$1"; ol; lark-cli; printf '%s\n%s\n' "${PATH%%:*}" "$KEEP_MARKER"`
			cmd := exec.Command(program, append(flags, script, "fixture", envFile, raw)...)
			out, err := cmd.CombinedOutput()
			want := "gate\nraw\n" + bin + "\npreserved\n"
			if err != nil || string(out) != want {
				t.Fatalf("post-snapshot execution=%q err=%v want=%q", out, err, want)
			}
		})
	}
}

func TestClaudeSessionStartPathCompactsLegacyDuplicatesOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Claude Bash environment")
	}
	base := t.TempDir()
	bin := filepath.Join(base, "assistant-bin")
	envFile := filepath.Join(base, "sessionstart-hook-3.sh")
	block := assistantPATHBlockForTest(bin)
	// The observed historical shape: a user line, then hundreds of identical appends.
	wantPrefix := "export KEEP_MARKER=preserved\n"
	legacy := []byte(wantPrefix)
	for range 873 {
		legacy = append(legacy, block...)
	}
	if err := os.WriteFile(envFile, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(envFile, 0o640); err != nil {
		t.Fatal(err)
	}

	assistantSessionStart(t, bin, envFile)
	for range 20 {
		assistantSessionStart(t, bin, envFile)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte(wantPrefix), block...)
	if !bytes.Equal(data, want) {
		t.Fatalf("compacted env differs:\ngot  %q\nwant %q", data, want)
	}
	if got := bytes.Count(data, []byte("# Persona managed command path, after the Claude shell snapshot.")); got != 1 {
		t.Fatalf("marker count=%d, want 1 (%d bytes)", got, len(data))
	}
	info, statErr := os.Stat(envFile)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode after replacement=%o, want 0640", info.Mode().Perm())
	}

	// Once compacted, further hooks must not rewrite or grow the file.
	before, err := os.Stat(envFile)
	if err != nil {
		t.Fatal(err)
	}
	assistantSessionStart(t, bin, envFile)
	after, err := os.Stat(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != int64(len(want)) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("clean file was rewritten: before size=%d mtime=%v, after size=%d mtime=%v",
			before.Size(), before.ModTime(), after.Size(), after.ModTime())
	}
}

func TestClaudeSessionStartDedupeKeepsContentBetweenBlocks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Claude Bash environment")
	}
	base := t.TempDir()
	bin := filepath.Join(base, "assistant-bin")
	envFile := filepath.Join(base, "sessionstart-hook-3.sh")
	block := assistantPATHBlockForTest(bin)
	existing := append([]byte("export BEFORE=1\n"), block...)
	existing = append(existing, []byte("export BETWEEN=2\n")...)
	existing = append(existing, block...)
	existing = append(existing, block...)
	existing = append(existing, []byte("export AFTER=3\n")...)
	if err := os.WriteFile(envFile, existing, 0o600); err != nil {
		t.Fatal(err)
	}

	assistantSessionStart(t, bin, envFile)
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte("export BEFORE=1\n"), block...)
	want = append(want, []byte("export BETWEEN=2\nexport AFTER=3\n")...)
	if !bytes.Equal(data, want) {
		t.Fatalf("unrelated content changed:\ngot  %q\nwant %q", data, want)
	}
}

func TestClaudeSessionStartConcurrentHooksLeaveOneBlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Claude Bash environment")
	}
	base := t.TempDir()
	bin := filepath.Join(base, "assistant-bin")
	envFile := filepath.Join(base, "sessionstart-hook-3.sh")
	getenv := func(key string) string {
		switch key {
		case "PERSONA_ASSISTANT":
			return "1"
		case "PERSONA_ASSISTANT_BIN":
			return bin
		case "CLAUDE_ENV_FILE":
			return envFile
		}
		return ""
	}
	input := []byte(`{"hook_event_name":"SessionStart","session_id":"synthetic-session"}`)
	errs := make(chan error, 16)
	for range 16 {
		go func() {
			for range 5 {
				if err := persistAssistantShellPATH(input, getenv); err != nil {
					errs <- err
					return
				}
			}
			errs <- nil
		}()
	}
	for range 16 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), string(assistantPATHBlockForTest(bin)); got != want {
		t.Fatalf("concurrent hooks produced %d bytes, want exactly one %d-byte block", len(data), len(want))
	}
}

func TestClaudeSessionStartPathFailureStopsSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Claude Bash environment")
	}
	out := assistantSessionStart(t, t.TempDir(), t.TempDir()) // a directory cannot be appended
	var reply struct {
		Continue   *bool  `json:"continue"`
		StopReason string `json:"stopReason"`
	}
	if err := json.Unmarshal(out, &reply); err != nil || reply.Continue == nil || *reply.Continue || reply.StopReason == "" {
		t.Fatalf("unsafe start was not stopped: %s (%v)", out, err)
	}
}

func TestClaudeSessionStartWithoutBinOrEnvFileSkipsPATH(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	file := filepath.Join(t.TempDir(), "env")
	for _, paths := range [][2]string{{t.TempDir(), ""}, {"", file}} {
		t.Setenv("PERSONA_ASSISTANT_BIN", paths[0])
		t.Setenv("CLAUDE_ENV_FILE", paths[1])
		if err := persistAssistantShellPATH([]byte(`{"hook_event_name":"SessionStart"}`), os.Getenv); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("unexpected environment file: %v", err)
	}
}

func TestOrdinarySessionStartLeavesEnvFileAlone(t *testing.T) {
	t.Setenv("PERSONA_HOME", t.TempDir())
	t.Setenv("PERSONA_ASSISTANT", "")
	t.Setenv("PERSONA_ASSISTANT_BIN", t.TempDir())
	envFile := filepath.Join(t.TempDir(), "session-env.sh")
	t.Setenv("CLAUDE_ENV_FILE", envFile)
	var out bytes.Buffer
	RunHook(context.Background(), nil, strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"ordinary"}`), &out)
	if _, err := os.Stat(envFile); !os.IsNotExist(err) {
		t.Fatalf("ordinary session was modified: %v", err)
	}
}
