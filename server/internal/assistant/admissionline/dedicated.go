package admissionline

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	// DedicatedHitKey is the placement hit key recorded when a dedicated computer is skipped because the task
	// did not request any matching capability or explicitly target that computer.
	DedicatedHitKey = "dedicated_machine"
	// MaxDedicatedCapabilities bounds how many dedicated capability tags one computer may declare.
	MaxDedicatedCapabilities = 16
	// MaxCapabilityTagRunes bounds the rune length of one dedicated capability tag.
	MaxCapabilityTagRunes = 64
)

// ValidateDedicatedCapabilities rejects too many tags, blank/whitespace-only tags, and overly long tags.
func ValidateDedicatedCapabilities(tags []string, field string) error {
	if len(tags) > MaxDedicatedCapabilities {
		return fmt.Errorf("%s accepts at most %d items", field, MaxDedicatedCapabilities)
	}
	for _, raw := range tags {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			return fmt.Errorf("%s entries must not be empty", field)
		}
		if utf8.RuneCountInString(v) > MaxCapabilityTagRunes {
			return fmt.Errorf("%s entry exceeds %d characters", field, MaxCapabilityTagRunes)
		}
	}
	return nil
}

// NormalizeDedicatedCapabilities trims, lowercases, and deduplicates capability tags while preserving order.
func NormalizeDedicatedCapabilities(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, raw := range tags {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// DedicatedCapabilitiesFor resolves the normalized dedicated capability tags configured for machineID in cfg.
// An exact map key wins; otherwise canonical (when non-nil) matches aliased machine IDs deterministically.
func DedicatedCapabilitiesFor(cfg assistantwire.AdmissionSettings, machineID string, canonical func(string) string) []string {
	if len(cfg.Machines) == 0 || strings.TrimSpace(machineID) == "" {
		return nil
	}
	if m, ok := cfg.Machines[machineID]; ok {
		return NormalizeDedicatedCapabilities(m.DedicatedCapabilities)
	}
	if canonical == nil {
		return nil
	}
	target := canonical(machineID)
	for id, m := range cfg.Machines {
		if canonical(id) == target {
			return NormalizeDedicatedCapabilities(m.DedicatedCapabilities)
		}
	}
	return nil
}

// CheckDedicatedMachine enforces opt-in dedicated-machine capability isolation using intersection unlock:
//   - computers with no dedicated capabilities stay open to all tasks;
//   - dedicated computers require the task to request at least one matching capability (case-insensitive);
//   - callers handle explicit machine or candidate_machines exemptions before calling this check.
func CheckDedicatedMachine(machineLabel string, dedicatedCaps, requestedCaps []string) (string, i18n.Args, error) {
	dedicated := NormalizeDedicatedCapabilities(dedicatedCaps)
	if len(dedicated) == 0 {
		return "", nil, nil
	}
	if len(requestedCaps) > 0 {
		req := make(map[string]bool, len(requestedCaps))
		for _, raw := range requestedCaps {
			if v := strings.ToLower(strings.TrimSpace(raw)); v != "" {
				req[v] = true
			}
		}
		for _, capTag := range dedicated {
			if req[capTag] {
				return "", nil, nil
			}
		}
	}
	capsList := strings.Join(dedicated, ", ")
	return DedicatedHitKey, i18n.Args{"capabilities": capsList},
		fmt.Errorf("computer %q is dedicated to capabilities (%s)", machineLabel, capsList)
}

// CheckTaskDedicatedMachine enforces dedicated-machine isolation for one task constraint set.
// Tasks that explicitly list candidate_machines bypass dedicated isolation; otherwise CheckDedicatedMachine applies.
func CheckTaskDedicatedMachine(machineLabel string, cfg assistantwire.AdmissionSettings, machineID string, canonical func(string) string, c *assistantwire.PlacementConstraints) (string, i18n.Args, error) {
	if c != nil && len(c.CandidateMachines) > 0 {
		return "", nil, nil
	}
	var reqCaps []string
	if c != nil {
		reqCaps = c.Capabilities
	}
	return CheckDedicatedMachine(machineLabel, DedicatedCapabilitiesFor(cfg, machineID, canonical), reqCaps)
}

// NormalizeCandidateMachines trims, resolves (via resolve when non-nil), and deduplicates candidate machine entries.
func NormalizeCandidateMachines(candidates []string, maxCandidates int, resolve func(string) string) ([]string, error) {
	if len(candidates) > maxCandidates {
		return nil, fmt.Errorf("placement_constraints.candidate_machines accepts at most %d items", maxCandidates)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, raw := range candidates {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if resolve != nil {
			v = resolve(v)
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out, nil
}

// MatchesCandidateMachine reports whether machine (id/name) appears in candidates.
func MatchesCandidateMachine(candidates []string, id, name string, canonical func(string) string) bool {
	if len(candidates) == 0 {
		return true
	}
	canon := id
	if canonical != nil {
		canon = canonical(id)
	}
	for _, cand := range candidates {
		if cand == id || cand == canon || cand == name || (canonical != nil && canonical(cand) == canon) {
			return true
		}
	}
	return false
}
