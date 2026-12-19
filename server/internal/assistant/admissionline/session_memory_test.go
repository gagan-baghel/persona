package admissionline

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestSessionMemoryValidation(t *testing.T) {
	valid := int64(3 << 30)
	if err := ValidateSettings(assistantwire.AdmissionSettings{SessionMemoryBytes: &valid}); err != nil {
		t.Fatalf("positive global session budget rejected: %v", err)
	}
	if err := ValidateSettings(assistantwire.AdmissionSettings{Machines: map[string]assistantwire.MachineAdmission{
		"worker": {SessionMemoryBytes: &valid},
	}}); err != nil {
		t.Fatalf("positive machine session budget rejected: %v", err)
	}
	for _, value := range []int64{0, -1} {
		err := ValidateSettings(assistantwire.AdmissionSettings{SessionMemoryBytes: &value})
		if err == nil || !strings.Contains(err.Error(), "session_memory_bytes") {
			t.Fatalf("global value %d error = %v", value, err)
		}
		err = ValidateSettings(assistantwire.AdmissionSettings{Machines: map[string]assistantwire.MachineAdmission{
			"worker": {SessionMemoryBytes: &value},
		}})
		if err == nil || !strings.Contains(err.Error(), "machines.session_memory_bytes") {
			t.Fatalf("machine value %d error = %v", value, err)
		}
	}
}

func TestEffectiveSessionMemoryMachineOverridesGlobal(t *testing.T) {
	global := int64(3 << 30)
	machine := int64(5 << 30)
	cfg := assistantwire.AdmissionSettings{SessionMemoryBytes: &global}
	eff := EffectiveLimits(cfg, "worker", "linux", false, "", time.Unix(0, 0), time.UTC)
	if got := eff.Limits().SessionMemoryBytes(); got == nil || *got != global {
		t.Fatalf("global fallback = %v, want %d", got, global)
	}
	view := MachineView("worker", "Worker", "linux", false, eff, nil)
	if view.Effective.SessionMemoryBytes == nil || *view.Effective.SessionMemoryBytes != global {
		t.Fatalf("management view global fallback = %+v", view.Effective.SessionMemoryBytes)
	}
	cfg.Machines = map[string]assistantwire.MachineAdmission{"worker": {SessionMemoryBytes: &machine}}
	eff = EffectiveLimits(cfg, "worker", "linux", false, "", time.Unix(0, 0), time.UTC)
	if got := eff.Limits().SessionMemoryBytes(); got == nil || *got != machine {
		t.Fatalf("machine override = %v, want %d", got, machine)
	}
	view = MachineView("worker", "Worker", "linux", false, eff, nil)
	if view.Effective.SessionMemoryBytes == nil || *view.Effective.SessionMemoryBytes != machine {
		t.Fatalf("management view machine override = %+v", view.Effective.SessionMemoryBytes)
	}
	other := EffectiveLimits(cfg, "other", "linux", false, "", time.Unix(0, 0), time.UTC)
	if got := other.Limits().SessionMemoryBytes(); got == nil || *got != global {
		t.Fatalf("another machine should use global: %v", got)
	}
}

func TestSessionMemoryUnsetPreservesLegacyAndResourceRefusal(t *testing.T) {
	eff := EffectiveLimits(assistantwire.AdmissionSettings{}, "worker", "linux", false, "", time.Unix(0, 0), time.UTC)
	if got := eff.Limits().SessionMemoryBytes(); got != nil {
		t.Fatalf("unset session budget = %v, want nil", got)
	}
	view := MachineView("worker", "Worker", "linux", false, eff, nil)
	if view.Effective.SessionMemoryBytes != nil {
		t.Fatalf("unset effective view should omit the override, got %d", *view.Effective.SessionMemoryBytes)
	}
	if !ResourceRefusal("assistant-tasks.admission_memory_reserve") {
		t.Fatal("startup memory reserve must wake queued admission retries")
	}
}

func TestAdmissionMemoryReserveLocalized(t *testing.T) {
	args := i18n.Args{"available": "6.0 GiB", "limit": "2.0 GiB", "reserved": "0.0 B", "budget": "4.0 GiB"}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		got := i18n.T(lang, "assistant-tasks.admission_memory_reserve", args)
		if got == "" || strings.ContainsAny(got, "{}") {
			t.Fatalf("locale %s rendered an unexpanded message: %q", lang, got)
		}
	}
}
