//go:build linux

package sysmon

import (
	"os"
	"path/filepath"
	"testing"
)

// The user's tasks are counted as RLIMIT_NPROC counts them (threads; a zombie is one), and the parent holding the
// most zombies is named; another user's processes and entries that are not processes are left out.
func TestUserTasksFromProc(t *testing.T) {
	dir := t.TempDir()
	write := func(pid, stat string) {
		if err := os.MkdirAll(filepath.Join(dir, pid), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, pid, "stat"), []byte(stat), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("1", "1 (systemd) S 0 1 1 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 0\n")
	write("100", "100 (Helper (x) y) S 1 100 100 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0\n")
	write("200", "200 (node) S 100 200 200 0 -1 0 0 0 0 0 0 0 0 0 20 0 37 0 0\n")
	for _, pid := range []string{"301", "302", "303"} {
		write(pid, pid+" (worker) Z 100 0 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0\n")
	}
	write("401", "401 (other) Z 200 0 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0\n")
	write("500", "garbage")
	if err := os.MkdirAll(filepath.Join(dir, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := userTasks(dir, uint32(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	// 1 + 1 + 37 + 3 + 1 tasks; the garbage stat is skipped
	if got.used != 43 || got.culprit != "Helper (x) y" || got.culpritCount != 3 {
		t.Fatalf("userTasks = %+v", got)
	}
	none, err := userTasks(dir, uint32(os.Getuid())+1)
	if err != nil || none.used != 0 {
		t.Fatalf("another user's tasks counted: %+v %v", none, err)
	}
}

// The nearest pids limit on the way up from the node's cgroup counts, v2 and v1; no limit anywhere is no reading.
func TestCgroupPids(t *testing.T) {
	root := t.TempDir()
	put := func(rel, max, current string) {
		d := filepath.Join(root, rel)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if max != "" {
			_ = os.WriteFile(filepath.Join(d, "pids.max"), []byte(max+"\n"), 0o644)
		}
		if current != "" {
			_ = os.WriteFile(filepath.Join(d, "pids.current"), []byte(current+"\n"), 0o644)
		}
	}
	put("user.slice/user-1000.slice", "10813", "2100")
	put("user.slice/user-1000.slice/user@1000.service/app.slice/persona-node.service", "4915", "4500")
	put("user.slice/user-1000.slice/user@1000.service", "max", "2000")
	self := []byte("0::/user.slice/user-1000.slice/user@1000.service/app.slice/persona-node.service\n")
	got, ok := cgroupPids(root, self)
	if !ok || got.used != 4500 || got.limit != 4915 {
		t.Fatalf("v2 = %+v %v", got, ok)
	}
	put("pids/docker/abc", "512", "500")
	got, ok = cgroupPids(root, []byte("12:pids:/docker/abc\n11:memory:/docker/abc\n0::/\n"))
	if !ok || got.used != 500 || got.limit != 512 {
		t.Fatalf("v1 = %+v %v", got, ok)
	}
	if got, ok := cgroupPids(root, []byte("0::/\n")); ok {
		t.Fatalf("the root has no limit, got %+v", got)
	}
	if _, ok := cgroupPids(root, nil); ok {
		t.Fatal("no /proc/self/cgroup, a reading")
	}
}

// statfs names no mount point on Linux: it is found by walking up while the device stays the same.
func TestMountOfTempDir(t *testing.T) {
	dir := t.TempDir()
	d, ok := readDisk(dir)
	if !ok {
		t.Fatal("readDisk failed")
	}
	if rel, err := filepath.Rel(d.mount, dir); err != nil || len(rel) > 1 && rel[:2] == ".." {
		t.Fatalf("mount %q does not hold %q", d.mount, dir)
	}
}
