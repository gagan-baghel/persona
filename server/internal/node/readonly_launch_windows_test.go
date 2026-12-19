//go:build windows

package node

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// Exercise the production helper across native process boundaries: its help
// probe and final OS-decoded argv are observed by a disposable fake CLI.
func TestWindowsReadonlyStartFileProbesDaemonWithModelAndEffort(t *testing.T) {
	ro := codexCapabilitySpecFor(codexCapReadOnly).cliReadOnlyArgs()
	with := func(extra ...string) []string { return append(slices.Clone(ro), extra...) }
	cases := []struct {
		name          string
		args          []string
		help          string
		probe, daemon bool
	}{
		{"readonly", ro, "--no-daemon", true, true},
		{"model and high effort", codexExecutionArgs(append([]string{"codex"}, ro...), modelExecution{Model: "gpt-6", Effort: "high"})[1:], "--no-daemon", true, true},
		{"unrelated provider override", with("-c", `model_provider="fixture"`), "--no-daemon", true, true},
		{"compatible explicit permissions", with("-P", codexReadOnlyNetworkProfile), "--no-daemon", true, true},
		{"workspace", []string{"--sandbox", "workspace-write"}, "--no-daemon", false, false},
		{"sandbox conflict", with("--sandbox", "workspace-write"), "--no-daemon", false, false},
		{"bypass conflict", with("--dangerously-bypass-approvals-and-sandbox"), "--no-daemon", false, false},
		{"config conflict", with("-c", `sandbox_mode="danger-full-access"`), "--no-daemon", false, false},
		{"quoted config conflict", with("-c", `"sandbox_mode"="workspace-write"`), "--no-daemon", false, false},
		{"default profile conflict", with("--config", `default_permissions="other"`), "--no-daemon", false, false},
		{"network conflict", with("-c", `permissions.persona_readonly_network.network.enabled=false`), "--no-daemon", false, false},
		{"table conflict", with("-c", `permissions={}`), "--no-daemon", false, false},
		{"explicit permission conflict", with("-P", "other"), "--no-daemon", false, false},
		{"already isolated", with("--no-daemon"), "--no-daemon", false, true},
		{"older CLI", ro, "other options", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			output := filepath.Join(dir, "argv.json")
			t.Setenv("NODE_TEST_READONLY_CLI_OUTPUT", output)
			t.Setenv("NODE_TEST_READONLY_CLI_HELP", tc.help)
			file := filepath.Join(dir, "start.json")
			start := codexStartFile{Argv: append([]string{os.Args[0]}, tc.args...), Dir: dir}
			data, _ := json.Marshal(start)
			if err := os.WriteFile(file, data, 0o600); err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal([]string{file})
			command := exec.Command(os.Args[0], "-test.run=^TestCodexStartHelper$")
			command.Env = append(os.Environ(), "PERSONA_CODEX_START_HELPER=1", "PERSONA_CODEX_START_ARGS="+string(args))
			if out, err := command.CombinedOutput(); err != nil {
				t.Fatalf("production start helper failed: %v %s", err, out)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			var actual []string
			if err := json.Unmarshal(data, &actual); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(actual, "--no-daemon") != tc.daemon {
				t.Fatalf("actual native argv=%q, want daemon isolation=%v", actual, tc.daemon)
			}
			_, probeErr := os.Stat(output + ".probed")
			if (probeErr == nil) != tc.probe {
				t.Fatalf("actual --help probe=%v, want %v", probeErr == nil, tc.probe)
			}
		})
	}
}
