package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func profileCommand(t *testing.T, home, lang string, wantCode int, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStrayArgsRefused$")
	cmd.Env = append(os.Environ(), "PERSONAD_TEST_MAIN_ARGS="+strings.Join(append([]string{"profile"}, args...), "\x1f"),
		"HOME="+home, "PERSONA_HOME="+home, "CLAUDE_CONFIG_DIR="+filepath.Join(home, "claude"),
		"PERSONA_DATABASE_URL=", "PERSONA_PROFILE_DIR="+home, "PERSONA_LANG="+lang)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String()+stderr.String(), "excluded-") {
		t.Fatal("profile command disclosed private data")
	}
	if cmd.ProcessState.ExitCode() != wantCode || wantCode == 0 && stderr.Len() != 0 || wantCode != 0 && stdout.Len() != 0 {
		t.Fatalf("want exit %d, got %d; stdout %.250q, stderr %.250q", wantCode, cmd.ProcessState.ExitCode(), stdout.String(), stderr.String())
	}
	return stdout.String() + stderr.String()
}

func TestProfileCLI(t *testing.T) {
	home := t.TempDir()
	if !strings.Contains(usageText(), "personad profile export") {
		t.Error("top-level usage omits profile export")
	}
	for _, args := range []string{"help", "--help", "export help", "export -h", "export --help"} {
		help := profileCommand(t, home, "en", 0, strings.Fields(args)...)
		for _, want := range []string{"personad profile export", "--manager", "--output", "--format", "--include-kb", "--include-todos", "--include-extension-data", "--database-url", "--manager-database-url", "--dry-run", "--json"} {
			if !strings.Contains(help, want) {
				t.Errorf("%s: missing %s", args, want)
			}
		}
	}
	for _, lang := range []string{"zh-Hans", "ja"} {
		help := profileCommand(t, home, lang, 0, "help")
		if strings.HasPrefix(help, "usage:") || !strings.Contains(help, "personad profile export") || !strings.Contains(help, "--dry-run") {
			t.Errorf("missing localized profile help for %s", lang)
		}
	}
	for _, args := range []string{"", "import", "help extra", "export", "export --output", "export --dry-run stray", "export --unknown",
		"export --dry-run --format zip", "export --dry-run --include-kb yes", "export --dry-run --manager=", "export --dry-run --include-todos=maybe"} {
		if result := profileCommand(t, home, "en", 2, strings.Fields(args)...); !strings.Contains(result, "usage: personad profile export") {
			t.Errorf("%s: missing usage", args)
		}
	}
	if result := profileCommand(t, home, "en", 1, "export", "--dry-run", "--manager-database-url", "postgres://broken:excluded-password@%zz"); !strings.Contains(result, "database") {
		t.Errorf("expected a database error: %s", result)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("profile commands changed the empty runtime: %v, %v", entries, err)
	}
}
