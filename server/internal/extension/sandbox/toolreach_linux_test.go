package sandbox

import (
	"bytes"
	"debug/elf"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestToolInterpreterOutsideForReal (#31218): in a real bwrap sandbox, a program whose ELF interpreter (PT_INTERP)
// lives outside the system directories does not start, though it runs on the machine and is itself visible; the
// version check under ToolCheckArgs finds that out, and so does ToolReachable without starting anything. The control
// is the same program with its own interpreter. The program sits in the tools directory, which the check binds, so
// only the interpreter differs; the interpreter's copy is under /tmp, which the sandbox replaces with an empty tmpfs.
func TestToolInterpreterOutsideForReal(t *testing.T) {
	sup := Probe()
	if sup.Bwrap == "" {
		t.Skip("no sandbox here: " + sup.Why)
	}
	sys, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true: ", err)
	}
	sys, _ = filepath.EvalSymlinks(sys)
	body, err := os.ReadFile(sys)
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(body))
	if err != nil {
		t.Skip("true is not ELF: ", err)
	}
	var interp *elf.Prog
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			interp = p
		}
	}
	if interp == nil {
		t.Skip("true is static")
	}
	raw, _ := io.ReadAll(interp.Open())
	loader := string(bytes.TrimRight(raw, "\x00"))
	ld, err := os.ReadFile(loader)
	if err != nil {
		t.Skip("cannot read the loader: ", err)
	}
	// The interpreter's copy, at a path no longer than the original so it fits in place.
	outside, err := os.MkdirTemp("/tmp", "pi")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(outside) })
	moved := filepath.Join(outside, "ld")
	if len(moved) >= int(interp.Filesz) {
		t.Skipf("%s does not fit in place of %s", moved, loader)
	}
	if err := os.WriteFile(moved, ld, 0o755); err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	same, patched := filepath.Join(tools, "same"), filepath.Join(tools, "patched")
	if err := os.WriteFile(same, body, 0o755); err != nil {
		t.Fatal(err)
	}
	b := bytes.Clone(body)
	field := b[interp.Off : interp.Off+interp.Filesz]
	clear(field)
	copy(field, moved)
	if err := os.WriteFile(patched, b, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(patched).CombinedOutput(); err != nil {
		t.Skipf("the patched program does not run on this machine either: %v %s", err, out)
	}
	run := func(bin string) error {
		out, err := exec.Command(sup.Bwrap, ToolCheckArgs(tools, bin, nil)...).CombinedOutput()
		if err != nil {
			t.Logf("%s: %v: %s", filepath.Base(bin), err, out)
		}
		return err
	}
	if err := run(same); err != nil {
		t.Fatalf("the program with the system's interpreter does not start in the sandbox: %v", err)
	}
	if err := run(patched); err == nil {
		t.Fatal("a program whose interpreter is outside the system directories started in the sandbox")
	}
	// The path walk says the same, treating the tools directory as bound so that only the interpreter is in question.
	bound := append(sandboxSystemDirs(), tools)
	if err := toolReachable("/", bound, same); err != nil {
		t.Fatalf("the control: %v", err)
	}
	if u, ok := toolUnreachable(toolReachable("/", bound, patched)); !ok || u.Path() != moved {
		t.Fatalf("want %s outside, got %+v", moved, u)
	}
}

func toolUnreachable(err error) (*ToolUnreachableError, bool) {
	u, ok := err.(*ToolUnreachableError)
	return u, ok
}
