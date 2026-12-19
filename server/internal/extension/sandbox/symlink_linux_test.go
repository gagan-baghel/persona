package sandbox

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestLinuxSandboxSymlinkedSystemDirForReal (#31217): in a real bwrap sandbox, binding a symlinked system directory
// shows its whole target (here a home directory under opt -> data), while the entries boundSystemDirs keeps show only
// the system files (bin -> usr/bin still works). The fake root is mounted at /fake so the sandbox keeps the host's own
// system directories to run sh.
func TestLinuxSandboxSymlinkedSystemDirForReal(t *testing.T) {
	sup := Probe()
	if sup.Bwrap == "" {
		t.Skip("no sandbox here: " + sup.Why)
	}
	root := symlinkedSystemRoot(t)
	run := func(binds []string, script string) error {
		args := append([]string{"--die-with-parent"}, bwrapNamespaces()...)
		for _, d := range sandboxSystemDirs() {
			args = append(args, "--ro-bind-try", d, d)
		}
		args = append(args, "--ro-bind", "/proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp")
		for _, d := range binds {
			args = append(args, "--ro-bind-try", filepath.Join(root, d), "/fake"+d)
		}
		args = append(args, "--remount-ro", "/", "--", "/bin/sh", "-c", script)
		out, err := exec.Command(sup.Bwrap, args...).CombinedOutput()
		if err != nil {
			t.Logf("bwrap: %v: %s", err, out)
		}
		return err
	}
	// The control: bwrap follows the link, so binding opt as before exposes the home directory.
	if err := run([]string{"/opt"}, "test -e /fake/opt/home/someone/secret"); err != nil {
		t.Fatalf("binding opt -> data should show data's home directory: %v", err)
	}
	bound, _ := boundSystemDirs(root)
	if err := run(bound, "test -e /fake/bin/marker && test -e /fake/usr/bin/marker && test ! -e /fake/opt"); err != nil {
		t.Fatalf("the kept system directories expose opt or miss the merged-usr bin: %v", err)
	}
}
