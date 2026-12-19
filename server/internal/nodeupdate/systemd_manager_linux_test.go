//go:build linux

package nodeupdate

import (
	"strings"
	"testing"
)

func withSystemdFacts(t *testing.T, scope string, euid int) {
	t.Helper()
	oldScope, oldEuid := currentSystemdScope, currentEuid
	currentSystemdScope = func() string { return scope }
	currentEuid = func() int { return euid }
	t.Cleanup(func() { currentSystemdScope, currentEuid = oldScope, oldEuid })
	t.Setenv("INVOCATION_ID", "unit-invocation-id")
}

func TestNewManagerSystemLevelUnitFailsClosedWithoutSupervisor(t *testing.T) {
	withSystemdFacts(t, systemdScopeSystem, 1001)
	// exe is empty so resolution uses the test binary; the capability refusal happens before any update work.
	m := NewForTest("old", "", func(string) {}, Options{})
	t.Cleanup(m.Close)

	ok, reason := m.Capability()
	if ok {
		t.Fatal("an unprivileged system-level unit without --supervised must not advertise safe updates")
	}
	if reason != systemdSystemUnsupervised {
		t.Fatalf("Capability() reason = %q, want %q", reason, systemdSystemUnsupervised)
	}
	if _, err := m.Begin(spec(nil, "next")); err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("Begin() error = %v, want an error containing the capability reason %q", err, reason)
	}
}

func TestNewManagerSystemLevelUnitSelectsIndependentWatchdog(t *testing.T) {
	old, _ := fixtures(t)
	dir := t.TempDir()
	exe := dir + "/personad"
	if err := copyFile(old, exe); err != nil {
		t.Fatal(err)
	}

	t.Run("root system unit is capable with the system transient unit", func(t *testing.T) {
		withSystemdFacts(t, systemdScopeSystem, 0)
		m := NewForTest("old", exe, func(string) {}, Options{})
		t.Cleanup(m.Close)
		if ok, reason := m.Capability(); !ok {
			t.Fatalf("root system-level unit should be update-capable: %s", reason)
		}
	})

	t.Run("unprivileged system unit with explicit supervisor is capable", func(t *testing.T) {
		withSystemdFacts(t, systemdScopeSystem, 1001)
		m := NewForTest("old", exe, func(string) {}, Options{Supervised: true})
		t.Cleanup(m.Close)
		if ok, reason := m.Capability(); !ok {
			t.Fatalf("explicitly supervised system-level unit should be update-capable: %s", reason)
		}
	})
}
