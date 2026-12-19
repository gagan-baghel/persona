package extension

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension/sandbox"
)

// TestToolsReuseInRealSandbox (#31218), with the real bwrap: a machine copy outside the system directories, reused as
// the hub did before, does not start in the sandbox ("No such file or directory"), and a start's check says so; with
// the sandbox known at install, the tool's own copy is installed instead and does start there; a machine program the
// sandbox does show is still reused.
func TestToolsReuseInRealSandbox(t *testing.T) {
	bwrap := sandbox.Probe().Bwrap
	if bwrap == "" {
		t.Skip("no sandbox here: " + sandbox.Probe().Why)
	}
	f, nodeSpec, _ := toolFixtures(t)
	f.install(t)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	mine := scriptCopy(t)
	machineCopy(t, mine)
	inSandbox := func(r *Registry, id string, tool ResolvedTool) (string, error) {
		out, err := exec.Command(bwrap, sandbox.ToolCheckArgs(r.ToolsDir(id), filepath.Join(tool.Bin, tool.Name), nil)...).CombinedOutput()
		return string(out), err
	}

	// The old rule: reused, and it cannot start in the sandbox.
	noToolSandbox(t)
	r, _, _ := newTestRegistry(t)
	p, _ := installWithTools(t, r, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	tools := r.Tools(p.Record.ID, p.Record.Version)
	if len(tools) != 1 || !tools[0].Reused {
		t.Fatalf("%+v", tools)
	}
	if out, err := inSandbox(r, p.Record.ID, tools[0]); err == nil {
		t.Fatalf("a program in a temporary directory started in the sandbox: %s", out)
	}
	err := r.CheckReusedTools(p.Record.ID, p.Record.Version, sandbox.ToolReachable)
	if key, _ := toolRefusal(err); key != "extension-status.tool_outside_sandbox" {
		t.Fatalf("a start should find the reuse unusable: %v", err)
	}

	// The sandbox known at install: its own copy, which starts there.
	withToolSandbox(t, bwrap, nil)
	r2, _, _ := newTestRegistry(t)
	p, _ = installWithTools(t, r2, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	tools = r2.Tools(p.Record.ID, p.Record.Version)
	if f.count() != 1 || len(tools) != 1 || tools[0].Reused {
		t.Fatalf("%v %+v", f.got, tools)
	}
	if out, err := inSandbox(r2, p.Record.ID, tools[0]); err != nil || strings.TrimSpace(out) != "v1.0.0" {
		t.Fatalf("its own copy does not start in the sandbox: %v %s", err, out)
	}

	// A machine program the sandbox shows (the system's sh) is still reused, and runs there.
	if err := sandbox.ToolReachable("/bin/sh"); err != nil {
		t.Skipf("this machine's /bin/sh is not under the sandbox's system directories: %v", err)
	}
	machineCopy(t, "/bin/sh")
	nodeSpec["check"] = map[string]any{"args": []any{"-c", "echo fakenode v1.4.2"}, "min_version": "1.0.0"}
	r3, _, _ := newTestRegistry(t)
	p, _ = installWithTools(t, r3, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	tools = r3.Tools(p.Record.ID, p.Record.Version)
	if f.count() != 1 || len(tools) != 1 || !tools[0].Reused {
		t.Fatalf("the system's sh was not reused: %+v", tools)
	}
	if err := r3.CheckReusedTools(p.Record.ID, p.Record.Version, sandbox.ToolReachable); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bwrap, sandbox.ToolCheckArgs(r3.ToolsDir(p.Record.ID),
		filepath.Join(tools[0].Bin, tools[0].Name), []string{"-c", "echo in the sandbox"})...).CombinedOutput(); err != nil {
		t.Fatalf("the reused sh does not start in the sandbox: %v %s", err, out)
	}
}
