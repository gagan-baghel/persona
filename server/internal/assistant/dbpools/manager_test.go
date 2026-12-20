package dbpools

import (
	"strings"
	"testing"
)

func TestManagerPoolLimits(t *testing.T) {
	t.Setenv("PERSONA_MANAGER_DB_FOREGROUND_CONNS", "")
	t.Setenv("PERSONA_MANAGER_DB_BACKGROUND_CONNS", "")
	t.Setenv("PERSONA_MANAGER_DB_CONTROL_CONNS", "")
	t.Setenv("PERSONA_MANAGER_DB_LEASE_CONNS", "")
	defaults := managerLimits{foreground: 12, background: 6, control: 2, lease: 1}
	if got, err := LoadManagerLimits(); err != nil || got != defaults {
		t.Fatalf("default pool limits = %+v, %v; want %+v", got, err, defaults)
	}

	t.Setenv("PERSONA_MANAGER_DB_FOREGROUND_CONNS", " 6 ")
	t.Setenv("PERSONA_MANAGER_DB_BACKGROUND_CONNS", "3")
	t.Setenv("PERSONA_MANAGER_DB_CONTROL_CONNS", "1")
	t.Setenv("PERSONA_MANAGER_DB_LEASE_CONNS", "2")
	want := managerLimits{foreground: 6, background: 3, control: 1, lease: 2}
	if got, err := LoadManagerLimits(); err != nil || got != want {
		t.Fatalf("overridden pool limits = %+v, %v; want %+v", got, err, want)
	}
}

func TestManagerPoolLimitsRejectInvalidOverride(t *testing.T) {
	const setting = "PERSONA_MANAGER_DB_CONTROL_CONNS"
	for _, value := range []string{"0", "-1", "1.5", "invalid", "2147483648"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(setting, value)
			if _, err := LoadManagerLimits(); err == nil || !strings.Contains(err.Error(), setting) {
				t.Fatalf("error = %v; want an error identifying %s", err, setting)
			}
		})
	}
}
