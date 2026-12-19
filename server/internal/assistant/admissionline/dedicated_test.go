package admissionline

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestDedicatedCapabilitiesValidationAndNormalization(t *testing.T) {
	got := NormalizeDedicatedCapabilities([]string{" GPU ", "release-signing", "gpu", "Release-Signing"})
	want := []string{"gpu", "release-signing"}
	if !slices.Equal(got, want) {
		t.Fatalf("NormalizeDedicatedCapabilities = %v, want %v", got, want)
	}
	if NormalizeDedicatedCapabilities(nil) != nil {
		t.Fatal("expected nil for empty input")
	}

	if err := ValidateDedicatedCapabilities([]string{" GPU ", "release-signing"}, "machines.m1.dedicated_capabilities"); err != nil {
		t.Fatalf("valid tags rejected: %v", err)
	}
	for _, tc := range []struct {
		name string
		tags []string
	}{
		{"empty tag", []string{""}},
		{"whitespace-only tag", []string{"gpu", "   "}},
		{"too many tags", make([]string, MaxDedicatedCapabilities+1)},
		{"too long tag", []string{strings.Repeat("a", MaxCapabilityTagRunes+1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "too many tags" {
				for i := range tc.tags {
					tc.tags[i] = "cap"
				}
			}
			if err := ValidateDedicatedCapabilities(tc.tags, "machines.m1.dedicated_capabilities"); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestCheckDedicatedMachineIntersectionUnlock(t *testing.T) {
	// Shared machine (empty dedicated_capabilities) accepts any task.
	if key, args, err := CheckDedicatedMachine("Shared", nil, nil); err != nil || key != "" || args != nil {
		t.Fatalf("shared machine rejected: key=%q args=%v err=%v", key, args, err)
	}

	dedicated := []string{"GPU", "release-signing"}

	// General task with no capabilities is refused.
	key, args, err := CheckDedicatedMachine("GPUBox", dedicated, nil)
	if err == nil || key != DedicatedHitKey || args["capabilities"] != "gpu, release-signing" {
		t.Fatalf("expected dedicated refusal, got key=%q args=%v err=%v", key, args, err)
	}

	// Task requesting only unrelated capabilities (e.g. built-in OS) is refused.
	key, args, err = CheckDedicatedMachine("GPUBox", dedicated, []string{"linux", "amd64"})
	if err == nil || key != DedicatedHitKey || args["capabilities"] != "gpu, release-signing" {
		t.Fatalf("expected dedicated refusal for non-matching caps, got key=%q args=%v err=%v", key, args, err)
	}

	// Intersection unlock: requesting any matching capability (case-insensitive) alongside built-in tags unlocks.
	for _, req := range [][]string{
		{"gpu"},
		{"GPU"},
		{"linux", "Release-Signing"},
		{"gpu", "release-signing"},
	} {
		if key, args, err := CheckDedicatedMachine("GPUBox", dedicated, req); err != nil || key != "" || args != nil {
			t.Fatalf("req=%v should unlock dedicated machine, got key=%q args=%v err=%v", req, key, args, err)
		}
	}
}

func TestCheckTaskDedicatedMachineAndCanonicalLookup(t *testing.T) {
	cfg := assistantwire.AdmissionSettings{
		Machines: map[string]assistantwire.MachineAdmission{
			"gpu-alias": {DedicatedCapabilities: []string{"GPU"}},
		},
	}
	canon := func(id string) string {
		if id == "gpu-alias" || id == "gpu-canon" {
			return "gpu-canon"
		}
		return id
	}
	if got := DedicatedCapabilitiesFor(cfg, "gpu-canon", canon); !slices.Equal(got, []string{"gpu"}) {
		t.Fatalf("DedicatedCapabilitiesFor canonical lookup = %v, want [gpu]", got)
	}
	// General task refused.
	if key, _, err := CheckTaskDedicatedMachine("GPU", cfg, "gpu-canon", canon, nil); err == nil || key != DedicatedHitKey {
		t.Fatalf("expected dedicated refusal, got key=%q err=%v", key, err)
	}
	// Explicit candidate_machines bypasses dedicated isolation.
	if key, _, err := CheckTaskDedicatedMachine("GPU", cfg, "gpu-canon", canon, &assistantwire.PlacementConstraints{CandidateMachines: []string{"gpu-canon"}}); err != nil || key != "" {
		t.Fatalf("candidate_machines must bypass dedicated isolation, got key=%q err=%v", key, err)
	}
	// Matching capability unlocks.
	if key, _, err := CheckTaskDedicatedMachine("GPU", cfg, "gpu-canon", canon, &assistantwire.PlacementConstraints{Capabilities: []string{"gpu"}}); err != nil || key != "" {
		t.Fatalf("matching capability must unlock, got key=%q err=%v", key, err)
	}
}

func TestFreeDiskZeroOptOutAndSettingsValidation(t *testing.T) {
	const gib = int64(1) << 30
	zero := int64(0)
	neg := int64(-1)
	fifty := 50 * gib
	ten := 10 * gib

	// Global 0 and per-machine 0 are valid; negative values are rejected; windows still require positive values.
	for _, valid := range []assistantwire.AdmissionSettings{
		{MinFreeDiskBytes: &zero},
		{MinFreeDiskBytes: &fifty, Machines: map[string]assistantwire.MachineAdmission{"small": {MinFreeDiskBytes: &zero}}},
		{Machines: map[string]assistantwire.MachineAdmission{"gpu": {DedicatedCapabilities: []string{"GPU", "signing"}}}},
	} {
		if err := ValidateSettings(valid); err != nil {
			t.Fatalf("expected valid settings %+v, got %v", valid, err)
		}
	}
	for _, invalid := range []assistantwire.AdmissionSettings{
		{MinFreeDiskBytes: &neg},
		{Machines: map[string]assistantwire.MachineAdmission{"small": {MinFreeDiskBytes: &neg}}},
		{Windows: []assistantwire.AdmissionWindow{{Start: "09:00", End: "18:00", MinFreeDiskBytes: &zero}}},
		{Machines: map[string]assistantwire.MachineAdmission{"small": {Windows: []assistantwire.AdmissionWindow{{Start: "09:00", End: "18:00", MinFreeDiskBytes: &zero}}}}},
		{Machines: map[string]assistantwire.MachineAdmission{"gpu": {DedicatedCapabilities: []string{"gpu", "  "}}}},
	} {
		if err := ValidateSettings(invalid); err == nil {
			t.Fatalf("expected error for invalid settings %+v", invalid)
		}
	}

	// EffectiveLimits: per-machine 0 opts out of both global static floor and global active window.
	cfg := assistantwire.AdmissionSettings{
		MinFreeDiskBytes: &fifty,
		Windows:          []assistantwire.AdmissionWindow{{Name: "day", Start: "09:00", End: "18:00", MinFreeDiskBytes: &ten}},
		Machines: map[string]assistantwire.MachineAdmission{
			"exempt": {MinFreeDiskBytes: &zero},
			"normal": {},
			"win-override": {
				MinFreeDiskBytes: &zero,
				Windows:          []assistantwire.AdmissionWindow{{Name: "busy", Start: "09:00", End: "18:00", MinFreeDiskBytes: &ten}},
			},
		},
	}
	daytime := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	nighttime := time.Date(2026, 1, 5, 22, 0, 0, 0, time.UTC)

	if got := EffectiveLimits(cfg, "exempt", "linux", false, "UTC", daytime, time.UTC).Limits().MinFreeDisk(); got != 0 {
		t.Fatalf("exempt machine during global window got %d, want 0", got)
	}
	if got := EffectiveLimits(cfg, "exempt", "linux", false, "UTC", nighttime, time.UTC).Limits().MinFreeDisk(); got != 0 {
		t.Fatalf("exempt machine outside global window got %d, want 0", got)
	}
	if got := EffectiveLimits(cfg, "normal", "linux", false, "UTC", daytime, time.UTC).Limits().MinFreeDisk(); got != ten {
		t.Fatalf("normal machine during global window got %d, want %d", got, ten)
	}
	if got := EffectiveLimits(cfg, "normal", "linux", false, "UTC", nighttime, time.UTC).Limits().MinFreeDisk(); got != fifty {
		t.Fatalf("normal machine outside global window got %d, want %d", got, fifty)
	}
	if got := EffectiveLimits(cfg, "win-override", "linux", false, "UTC", daytime, time.UTC).Limits().MinFreeDisk(); got != ten {
		t.Fatalf("machine window over machine 0 opt-out got %d, want %d", got, ten)
	}
	if got := EffectiveLimits(cfg, "win-override", "linux", false, "UTC", nighttime, time.UTC).Limits().MinFreeDisk(); got != 0 {
		t.Fatalf("machine 0 opt-out outside machine window got %d, want 0", got)
	}

	// Localized dedicated hit renders cleanly across all shipped locales.
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		text := PlacementHitText(lang, NewPlacementHitView(DedicatedHitKey, i18n.Args{"capabilities": "gpu, signing"}))
		if text == "" || strings.ContainsAny(text, "{}") || !strings.Contains(text, "gpu, signing") {
			t.Fatalf("locale %s rendered unexpected dedicated hit text: %q", lang, text)
		}
	}
}
