package extmgr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/sandbox"
	"github.com/nwverse/persona/server/internal/i18n"
)

// TestReusedToolsUsableAtStart (#31218): install recorded that an extension reuses the machine's program; a start
// checks it again and, when the program is gone or (in a Linux sandbox) the sandbox does not show it, refuses with the
// owner's words naming the program and the path, in every language.
func TestReusedToolsUsableAtStart(t *testing.T) {
	h, _ := extensionTestHub(t)
	ps := h.extensions
	const id, version = "example-tools", "1.0.0"
	machine := filepath.Join(t.TempDir(), "node")
	if err := os.WriteFile(machine, []byte("#!/bin/sh\necho v24.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	machine, _ = filepath.EvalSymlinks(machine)
	bin := filepath.Join(ps.reg.ToolsDir(id), "machine-node", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(machine, filepath.Join(bin, "node")); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]extension.ResolvedTool{{Name: "node", Version: "24.0.0", Reused: true, Bin: bin, Path: machine}})
	versions := filepath.Join(ps.reg.ToolsDir(id), "versions")
	if err := os.MkdirAll(versions, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versions, version+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	old := reusedToolReachable
	t.Cleanup(func() { reusedToolReachable = old })
	reusedToolReachable = sandbox.ToolReachable // a temporary directory is outside the system directories anywhere

	if err := ps.reusedToolsUsable(id, version, false); err != nil {
		t.Fatalf("outside a sandbox the program still runs: %v", err)
	}
	refused := func(inSandbox bool, key string) {
		t.Helper()
		err := ps.reusedToolsUsable(id, version, inSandbox)
		m, ok := errors.AsType[*i18n.Message](err)
		if !ok || m.Key != key {
			t.Fatalf("want %s, got %v", key, err)
		}
		for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			if text := m.Text(l); !strings.Contains(text, "node") || !strings.Contains(text, machine) || strings.Contains(text, "{") {
				t.Errorf("%s: %q", l, text)
			}
		}
	}
	refused(true, "extension-status.tool_outside_sandbox")
	if err := os.Remove(machine); err != nil {
		t.Fatal(err)
	}
	refused(false, "extension-status.tool_gone")
}
