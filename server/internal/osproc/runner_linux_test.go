package osproc

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func runnerFakeTool(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerCommandLinux(t *testing.T) {
	for _, tc := range []struct {
		name, probe         string
		run, manager, scope bool
	}{
		{"scope", "[ \"$1\" = --user ] && [ \"$2\" = show-environment ]", true, true, true},
		{"no manager", "exit 1", true, true, false},
		{"no systemctl", "", true, false, false},
		{"no systemd-run", "exit 0", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.run {
				runnerFakeTool(t, dir, "systemd-run", "exit 0")
			}
			if tc.manager {
				runnerFakeTool(t, dir, "systemctl", tc.probe)
			}
			t.Setenv("PATH", dir)
			args := []string{"space argument", "--flag", ";literal"}
			cmd := RunnerCommand("/runner", args, "a/b")
			want := append([]string{"/runner"}, args...)
			if tc.scope {
				want = append([]string{filepath.Join(dir, "systemd-run"), "--user", "--scope", "--collect", "", "--", "/runner"}, args...)
				// The unit is this launch's own: the conversation's name and a random suffix (TestRunnerLaunchUnit).
				if len(cmd.Args) == len(want) && strings.HasPrefix(cmd.Args[4], "--unit="+runnerUnit("a/b")+"-") {
					want[4] = cmd.Args[4]
				}
			}
			if !reflect.DeepEqual(cmd.Args, want) {
				t.Fatalf("args = %q; want %q", cmd.Args, want)
			}
			if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
				t.Fatal("runner must start a new session")
			}
		})
	}
}

func TestRunnerManagerProbeTimeout(t *testing.T) {
	dir := t.TempDir()
	runnerFakeTool(t, dir, "systemd-run", "exit 0")
	runnerFakeTool(t, dir, "systemctl", "exec /bin/sleep 30")
	t.Setenv("PATH", dir)
	began := time.Now()
	cmd := RunnerCommand("/runner", nil, "timeout")
	if cmd.Path != "/runner" {
		t.Fatalf("unavailable manager used: %s", cmd.Path)
	}
	if elapsed := time.Since(began); elapsed > 5*time.Second {
		t.Fatalf("probe took %s", elapsed)
	}
}

func TestRunnerUnit(t *testing.T) {
	valid := regexp.MustCompile(`^persona-runner-[A-Za-z0-9_-]*-[0-9a-f]{16}$`)
	seen := map[string]bool{}
	for _, id := range []string{"", "a/b", "a:b", "a-b", "../unsafe.scope\n", "日本語", strings.Repeat("a", 500), strings.Repeat("a", 501)} {
		unit := runnerUnit(id)
		if !valid.MatchString(unit) || len(unit+".scope") > 255 {
			t.Fatalf("invalid unit %q", unit)
		}
		if seen[unit] {
			t.Fatalf("unit collision for %q", id)
		}
		seen[unit] = true
		if unit != runnerUnit(id) {
			t.Fatal("unstable unit")
		}
	}
}

// Two launches for one conversation never share a scope: the previous runner may still be leaving its scope, or have
// left it failed, when the conversation starts again, and systemd-run refuses a unit name that is loaded.
func TestRunnerLaunchUnit(t *testing.T) {
	valid := regexp.MustCompile(`^persona-runner-[A-Za-z0-9_-]*-[0-9a-f]{16}-[0-9a-f]{8}$`)
	seen := map[string]bool{}
	for _, id := range []string{"a/b", strings.Repeat("a", 501)} {
		for range 64 {
			unit := runnerLaunchUnit(id)
			if !valid.MatchString(unit) || len(unit+".scope") > 255 || !strings.HasPrefix(unit, runnerUnit(id)+"-") {
				t.Fatalf("invalid launch unit %q", unit)
			}
			if seen[unit] {
				t.Fatalf("launch unit reused: %q", unit)
			}
			seen[unit] = true
		}
	}
}
