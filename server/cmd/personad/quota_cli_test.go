package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runQuotaCLI(t *testing.T, home string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStrayArgsRefused$")
	cmd.Env = append(
		os.Environ(),
		"PERSONAD_TEST_MAIN_ARGS="+strings.Join(append([]string{"quota"}, args...), "\x1f"),
		"HOME="+home,
		"PERSONA_HOME="+filepath.Join(home, ".persona"),
		"PERSONA_PROFILE_DIR="+home,
	)
	var outBuf, errBuf strings.Builder
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return outBuf.String(), errBuf.String(), code
}

func TestQuotaCLIIntegration(t *testing.T) {
	if !strings.Contains(usageText(), "personad quota [status|check|details]") {
		t.Fatal("top-level usage omits personad quota")
	}

	home := t.TempDir()

	// Help exits 0, writes only to stdout, and touches nothing in HOME.
	for _, args := range [][]string{{"-h"}, {"--help"}, {"-help"}, {"help"}, {"status", "-h"}, {"check", "-h"}, {"details", "-h"}} {
		out, errOut, code := runQuotaCLI(t, home, args...)
		if code != 0 || errOut != "" || !strings.Contains(out, "personad quota") {
			t.Errorf("quota %v: exit %d, stdout=%q, stderr=%q", args, code, out, errOut)
		}
	}

	// Usage mistakes exit 2 with usage on stderr and no stdout.
	for _, args := range [][]string{{"bogus"}, {"status", "extra"}, {"details", "extra"}, {"--unknown"}} {
		out, errOut, code := runQuotaCLI(t, home, args...)
		if code != 2 || out != "" || !strings.Contains(errOut, "usage:") {
			t.Errorf("quota %v: exit %d, stdout=%q, stderr=%q; want exit 2 and usage on stderr", args, code, out, errOut)
		}
	}

	// Verify read-only behavior: nothing created in HOME or PERSONA_PROFILE_DIR.
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("help/usage commands modified HOME: %v, %v", entries, err)
	}

	// Verify `quota check` exits 2 with printed output and empty stderr when all targets are unavailable.
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("cli-test-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/usage/windows":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"checked_at": time.Now().UTC(),
				"accounts": []map[string]any{{
					"id":       "codex-1",
					"provider": "codex",
					"name":     "Codex",
					"windows": []map[string]any{{
						"label":          "5h",
						"window_minutes": 300,
						"used_percent":   100,
					}},
				}},
			})
		case "/api/v1/launchers/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"records": []any{}})
		}
	}))
	defer srv.Close()

	out, errOut, code := runQuotaCLI(t, home, "check", "codex", "--hub", srv.URL, "--token-file", tokenFile)
	if code != 2 || errOut != "" || !strings.Contains(out, "EXHAUSTED") {
		t.Fatalf("quota check exhausted: exit %d, stdout=%q, stderr=%q; want exit 2 with EXHAUSTED on stdout and empty stderr", code, out, errOut)
	}
}
