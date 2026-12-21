package admissionline

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestExternalSignalsResolveOnlyForTheirMachine(t *testing.T) {
	cfg := assistantwire.AdmissionSettings{ExternalSignals: map[string]assistantwire.ExternalSignalConfig{
		"machine-a": {Enabled: true, HeavyJobsMaxAgeSeconds: 60, HostMemoryMaxAgeSeconds: 15,
			HostMemoryMinAvailableBytes: 3 << 30},
	}}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	eff := EffectiveLimits(cfg, "machine-a", "linux", false, "", now, time.UTC)
	got := eff.Limits().ExternalSignals()
	if got.HeavyJobsMaxAgeSeconds != 60 || got.HostMemoryMaxAgeSeconds != 15 ||
		got.HostMemoryMinAvailableBytes != 3<<30 {
		t.Fatalf("resolved signals = %+v", got)
	}
	other := EffectiveLimits(cfg, "machine-b", "linux", false, "", now, time.UTC).Limits().ExternalSignals()
	if other.HeavyJobsMaxAgeSeconds != 0 || other.HostMemoryMaxAgeSeconds != 0 || other.HostMemoryMinAvailableBytes != 0 {
		t.Fatalf("signals leaked to another machine: %+v", other)
	}
}

func TestResolveExternalSignalsCanonicalAlias(t *testing.T) {
	canonical := assistantwire.ExternalSignalConfig{Enabled: true, HostMemoryMinAvailableBytes: 4 << 30}
	got := ResolveExternalSignals(map[string]assistantwire.ExternalSignalConfig{
		"machine-id": canonical}, "machine-name", "machine-id")
	if !got.Enabled || got.HostMemoryMinAvailableBytes != 4<<30 {
		t.Fatalf("canonical alias resolution = %+v", got)
	}
	if absent := ResolveExternalSignals(nil, "name", "id"); absent.Enabled {
		t.Fatal("nil map returned enabled config")
	}
}

func TestValidateExternalSignals(t *testing.T) {
	valid := assistantwire.ExternalSignalConfig{Enabled: true,
		HeavyJobsMaxAgeSeconds: 60, HostMemoryMaxAgeSeconds: 15, HostMemoryMinAvailableBytes: 3 << 30}
	if err := ValidateSettings(assistantwire.AdmissionSettings{
		ExternalSignals: map[string]assistantwire.ExternalSignalConfig{"machine-a": valid},
	}); err != nil {
		t.Fatalf("valid signals rejected: %v", err)
	}

	cases := []struct {
		name string
		edit func(*assistantwire.ExternalSignalConfig)
	}{
		{"negative heavy max age", func(c *assistantwire.ExternalSignalConfig) { c.HeavyJobsMaxAgeSeconds = -1 }},
		{"excessive heavy max age", func(c *assistantwire.ExternalSignalConfig) { c.HeavyJobsMaxAgeSeconds = 86401 }},
		{"negative host max age", func(c *assistantwire.ExternalSignalConfig) { c.HostMemoryMaxAgeSeconds = -5 }},
		{"negative host threshold", func(c *assistantwire.ExternalSignalConfig) { c.HostMemoryMinAvailableBytes = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.edit(&cfg)
			if err := ValidateSettings(assistantwire.AdmissionSettings{
				ExternalSignals: map[string]assistantwire.ExternalSignalConfig{"machine-a": cfg},
			}); err == nil {
				t.Fatal("invalid signal setting accepted")
			}
		})
	}

	if err := ValidateSettings(assistantwire.AdmissionSettings{
		ExternalSignals: map[string]assistantwire.ExternalSignalConfig{"": valid},
	}); err == nil {
		t.Fatal("empty machine key accepted")
	}
	if !ResourceRefusal("assistant-tasks.admission_host_memory") {
		t.Fatal("host-memory refusal must be re-evaluated as a resource line")
	}
}
