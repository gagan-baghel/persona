package extension

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension/sandbox"
	"github.com/nwverse/persona/server/internal/i18n"
)

// machineCopy makes the hub find bin as the machine's own fakenode.
func machineCopy(t *testing.T, bin string) {
	t.Helper()
	old := LookTool
	t.Cleanup(func() { LookTool = old })
	LookTool = func(name, _ string) string {
		if name == "fakenode" {
			return bin
		}
		return ""
	}
}

// withToolSandbox makes the hub run extensions in a Linux sandbox started by bwrap, and reachable decide which machine
// programs it shows (nil: sandbox.ToolReachable on this machine).
func withToolSandbox(t *testing.T, bwrap string, reachable func(string) error) {
	t.Helper()
	oldSandbox, oldReachable := toolSandbox, toolReachable
	t.Cleanup(func() { toolSandbox, toolReachable = oldSandbox, oldReachable })
	toolSandbox = func() string { return bwrap }
	if reachable != nil {
		toolReachable = reachable
	}
}

// fakeBwrap is a stand-in for bwrap that writes its arguments to the returned file, one per line, then runs what
// follows "--", or with fail says what bwrap says when the program is not in the sandbox.
func fakeBwrap(t *testing.T, fail bool) (bin, args string) {
	t.Helper()
	dir := t.TempDir()
	bin, args = filepath.Join(dir, "bwrap"), filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + args + "'\n"
	if fail {
		script += "echo \"bwrap: execvp: No such file or directory\" >&2\nexit 1\n"
	} else {
		script += "while [ \"$#\" -gt 0 ] && [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n"
	}
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, args
}

// toolRefusal is the key of the message CheckReusedTools refused with, and the path it names ("" when it did not).
func toolRefusal(err error) (key, path string) {
	m, ok := errors.AsType[*i18n.Message](err)
	if !ok {
		return "", ""
	}
	if m.Args["name"] != "fakenode" {
		return m.Key + " (not about fakenode)", ""
	}
	path, _ = m.Args["path"].(string)
	return m.Key, path
}

// scriptCopy is a machine fakenode in a temporary directory, outside every system directory, printing v1.4.2.
func scriptCopy(t *testing.T) string {
	t.Helper()
	mine := filepath.Join(t.TempDir(), "fakenode")
	if err := os.WriteFile(mine, []byte("#!/bin/sh\necho fakenode v1.4.2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return mine
}

// TestToolsReuseNeedsTheSandbox (#31218): where extensions run in a Linux sandbox, a machine program is reused only when
// the sandbox shows it and its load chain and its check passes under the sandbox's mounts; otherwise the tool's own
// copy is installed, as when the machine has none. Without a copy of its own for this machine, the machine's is still
// taken (an extension outside the sandbox can run it) and a sandboxed start says it cannot.
func TestToolsReuseNeedsTheSandbox(t *testing.T) {
	f, nodeSpec, _ := toolFixtures(t)
	f.install(t)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	shell, _ := filepath.EvalSymlinks("/bin/sh")
	onlyShell := func(p string) error {
		if p == shell {
			return nil
		}
		return errors.New(p + " is outside")
	}

	// In a temporary directory, which a sandbox does not show (the real path walk says so on any system): its own copy,
	// and bwrap is never asked.
	bwrap, args := fakeBwrap(t, false)
	withToolSandbox(t, bwrap, nil)
	machineCopy(t, scriptCopy(t))
	r, _, _ := newTestRegistry(t)
	p, _ := installWithTools(t, r, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	tools := r.Tools(p.Record.ID, p.Record.Version)
	if f.count() != 1 || len(tools) != 1 || tools[0].Reused {
		t.Fatalf("a machine copy the sandbox cannot see was reused: %v %+v", f.got, tools)
	}
	if _, err := os.Stat(args); err == nil {
		t.Fatal("ran the check in the sandbox for a program the sandbox cannot see")
	}
	if err := r.CheckReusedTools(p.Record.ID, p.Record.Version, sandbox.ToolReachable); err != nil {
		t.Fatalf("its own copy is not a reused one: %v", err)
	}

	// One the sandbox shows, whose check passes there: reused, the check run through bwrap under the start's mounts
	// with the tools directory.
	withToolSandbox(t, bwrap, onlyShell)
	machineCopy(t, "/bin/sh")
	nodeSpec["check"] = map[string]any{"args": []any{"-c", "echo fakenode v1.4.2"}, "min_version": "1.0.0"}
	r2, _, _ := newTestRegistry(t)
	p, _ = installWithTools(t, r2, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	tools = r2.Tools(p.Record.ID, p.Record.Version)
	if f.count() != 1 || len(tools) != 1 || !tools[0].Reused || tools[0].Path != shell {
		t.Fatalf("a machine copy the sandbox runs was not reused: %v %+v", f.got, tools)
	}
	b, err := os.ReadFile(args)
	if err != nil {
		t.Fatal("the check did not run in the sandbox: ", err)
	}
	got := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if want := sandbox.ToolCheckArgs(r2.ToolsDir(p.Record.ID), shell, []string{"-c", "echo fakenode v1.4.2"}); !slices.Equal(got, want) {
		t.Fatalf("bwrap ran with %q, want %q", got, want)
	}
	if err := r2.CheckReusedTools(p.Record.ID, p.Record.Version, onlyShell); err != nil {
		t.Fatal(err)
	}

	// Its check fails in the sandbox (bwrap: execvp: No such file or directory): its own copy.
	failing, _ := fakeBwrap(t, true)
	withToolSandbox(t, failing, onlyShell)
	r3, _, _ := newTestRegistry(t)
	p, _ = installWithTools(t, r3, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	if tools := r3.Tools(p.Record.ID, p.Record.Version); f.count() != 2 || tools[0].Reused {
		t.Fatalf("a machine copy whose check fails in the sandbox was reused: %+v", tools)
	}

	// Too old in the sandbox (a different program there than on the machine): its own copy.
	old := filepath.Join(t.TempDir(), "bwrap")
	if err := os.WriteFile(old, []byte("#!/bin/sh\necho fakenode v0.9.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	withToolSandbox(t, old, onlyShell)
	r4, _, _ := newTestRegistry(t)
	p, _ = installWithTools(t, r4, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	if tools := r4.Tools(p.Record.ID, p.Record.Version); f.count() != 3 || tools[0].Reused {
		t.Fatalf("a machine copy too old in the sandbox was reused: %+v", tools)
	}

	// No copy of its own for this machine: the machine's is taken though the sandbox cannot see it, and a sandboxed
	// start finds that out.
	withToolSandbox(t, bwrap, nil)
	mine := scriptCopy(t)
	machineCopy(t, mine)
	other := "linux-amd64"
	if platform == other {
		other = "darwin-arm64"
	}
	arch := nodeSpec["archive"].(map[string]any)
	nodeSpec["archive"] = map[string]any{other: arch[platform]}
	nodeSpec["check"] = map[string]any{"min_version": "1.0.0"}
	r5, _, _ := newTestRegistry(t)
	p, _ = installWithTools(t, r5, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	tools = r5.Tools(p.Record.ID, p.Record.Version)
	real, _ := filepath.EvalSymlinks(mine)
	if f.count() != 3 || len(tools) != 1 || !tools[0].Reused || tools[0].Path != real {
		t.Fatalf("without a copy of its own the machine's should be taken: %+v", tools)
	}
	err = r5.CheckReusedTools(p.Record.ID, p.Record.Version, sandbox.ToolReachable)
	if key, path := toolRefusal(err); key != "extension-status.tool_outside_sandbox" || path != real {
		t.Fatalf("a sandboxed start should refuse it: %v", err)
	}
}

// TestCheckReusedTools (#31218): install records a reuse once; a start checks that the machine has not changed since.
// The program gone, replaced by something that is not a program, or its link pointing elsewhere is "gone"; in a Linux
// sandbox, one the sandbox does not show (a reuse recorded before the hub checked that) names the path.
func TestCheckReusedTools(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tools are links")
	}
	noToolSandbox(t)
	f, nodeSpec, _ := toolFixtures(t)
	f.install(t)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	mine := scriptCopy(t)
	machineCopy(t, mine)
	r, _, _ := newTestRegistry(t)
	p, _ := installWithTools(t, r, func(m map[string]any) { m["tools"] = []any{nodeSpec} })
	id, version := p.Record.ID, p.Record.Version
	tools := r.Tools(id, version)
	real, _ := filepath.EvalSymlinks(mine)
	if len(tools) != 1 || !tools[0].Reused || tools[0].Path != real {
		t.Fatalf("%+v", tools)
	}
	if err := r.CheckReusedTools(id, version, nil); err != nil {
		t.Fatal(err)
	}
	unusable := func(reachable func(string) error, key string) {
		t.Helper()
		if k, path := toolRefusal(r.CheckReusedTools(id, version, reachable)); k != "extension-status."+key || path != real {
			t.Fatalf("want %s about %s, got %s about %s", key, real, k, path)
		}
	}
	// In a Linux sandbox: a temporary directory is outside the system directories it shows.
	unusable(sandbox.ToolReachable, "tool_outside_sandbox")
	// Not a program any more.
	if err := os.Chmod(mine, 0o644); err != nil {
		t.Fatal(err)
	}
	unusable(nil, "tool_gone")
	// Gone.
	if err := os.Remove(mine); err != nil {
		t.Fatal(err)
	}
	unusable(nil, "tool_gone")
	// Back, but the link points at another program.
	if err := os.WriteFile(mine, []byte("#!/bin/sh\necho fakenode v1.4.2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckReusedTools(id, version, nil); err != nil {
		t.Fatal(err)
	}
	if err := relink(filepath.Join(tools[0].Bin, "fakenode"), scriptCopy(t)); err != nil {
		t.Fatal(err)
	}
	unusable(nil, "tool_gone")
}
