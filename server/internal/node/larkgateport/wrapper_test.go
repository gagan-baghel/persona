//go:build unix

package larkgateport

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWrapperEnvironment(t *testing.T) {
	script := filepath.Join(t.TempDir(), "example skill")
	if err := os.WriteFile(script, []byte("echo invoked"), 0600); err != nil {
		t.Fatal(err)
	}
	wrapper := CommandWrapper("# managed", "--help", "usage", "'"+script+"'", "SERVICE_BASE")
	for _, env := range []string{"", "SERVICE_BASE=example", "PERSONA_ASSISTANT_BIN=bin"} {
		cmd := exec.Command("sh", "-c", wrapper)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		if env != "" {
			cmd.Env = append(cmd.Env, env)
		}
		out, err := cmd.CombinedOutput()
		if env == "" {
			if err == nil || !strings.Contains(string(out), "supervisor") || strings.Contains(string(out), "invoked") {
				t.Fatalf("missing environment: %s %v", out, err)
			}
		} else if err != nil || string(out) != "invoked\n" {
			t.Fatalf("configured: %s %v", out, err)
		}
	}
}

func TestWrapperWithoutBase(t *testing.T) {
	wrapper := CommandWrapper("# managed", "--help", "usage", "'unused script'", "")
	cmd := exec.Command("sh", "-c", wrapper)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "supervisor") || strings.Contains(string(out), "unused script") {
		t.Fatalf("missing diagnostic: %s %v", out, err)
	}
}
