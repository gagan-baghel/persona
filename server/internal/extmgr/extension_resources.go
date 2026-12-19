package extmgr

import (
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extension/sandbox"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Extension memory isolation and Linux OOM eviction priority defaults.
// Extensions vary in memory use and batch/rollup extensions need headroom;
// a 512 MiB soft GOMEMLIMIT avoids hurting healthy extensions while keeping runaway Go
// allocations bounded inside small shared container cgroups.
const (
	DefaultExtensionOOMScoreAdj = sandbox.DefaultOOMScoreAdj
	DefaultExtensionMemoryMB    = 512
	MinExtensionBudgetShareMB   = 128
	MinExtensionGoMemLimitMB    = 64
	manifestGoMemLimitPct       = 85
)

// Environment variables overriding ExtensionResourcesConfig defaults (useful in Docker Compose).
const (
	envExtensionOOMScoreAdj     = "PERSONA_EXTENSION_OOM_SCORE_ADJ"
	envExtensionMemoryMB        = "PERSONA_EXTENSION_MEMORY_MB"
	envExtensionMaxMemoryMB     = "PERSONA_EXTENSION_MAX_MEMORY_MB"
	envExtensionMemoryBudgetMB  = "PERSONA_EXTENSION_MEMORY_BUDGET_MB"
	envExtensionMemoryOverrides = "PERSONA_EXTENSION_MEMORY_OVERRIDES"
)

// extensionResourcesConfig configures host-wide and per-extension memory protection and Linux OOM priority.
type extensionResourcesConfig struct {
	// DefaultMemoryMB is the default per-extension soft memory limit (MiB) injected as GOMEMLIMIT
	// when an extension does not set GOMEMLIMIT itself. nil uses DefaultExtensionMemoryMB (512 MiB);
	// 0 disables default injection.
	DefaultMemoryMB *int `json:"default_memory_mb,omitempty"`
	// MaxMemoryMB is an optional host-wide ceiling (MiB) clamping default and manifest-declared
	// memory budgets (useful in small containers). 0 disables extra clamping.
	MaxMemoryMB int `json:"max_memory_mb,omitempty"`
	// TotalBudgetMB is an optional total memory budget (MiB) shared across enabled local process
	// extensions; when > 0, the default per-extension soft limit is bounded by TotalBudgetMB / N
	// with a safe floor of MinExtensionBudgetShareMB (128 MiB).
	TotalBudgetMB int `json:"total_budget_mb,omitempty"`
	// OOMScoreAdj sets Linux /proc/<pid>/oom_score_adj (0..1000) for extension processes so
	// kernel/cgroup OOM and earlyoom evict runaway extensions before persona-hub and persona-manager.
	// nil uses DefaultExtensionOOMScoreAdj (+500); 0 disables adjustment.
	OOMScoreAdj *int `json:"oom_score_adj,omitempty"`
	// Extensions defines per-extension overrides keyed by extension ID or storage key.
	Extensions map[string]extensionResourceOverride `json:"extensions,omitempty"`
}

// extensionResourceOverride overrides memory or OOM priority settings for one extension.
type extensionResourceOverride struct {
	// MemoryMB overrides the soft memory limit (MiB) for this extension.
	// nil inherits manifest/default; 0 disables GOMEMLIMIT injection for this extension.
	MemoryMB *int `json:"memory_mb,omitempty"`
	// OOMScoreAdj overrides Linux oom_score_adj (0..1000) for this extension.
	OOMScoreAdj *int `json:"oom_score_adj,omitempty"`
}

type resolvedExtensionResources struct {
	OOMScoreAdj  int
	GoMemLimitMB int
}

// applyResourcePolicy sets OOMScoreAdj and injects GOMEMLIMIT onto s for local managed extension processes.
// Explicit GOMEMLIMIT set by the extension itself (manifest runtime.env or legacy hub.json env) is preserved.
func (ps *extensions) applyResourcePolicy(p *extension.Extension, s *host.Spec) {
	if p == nil || s == nil || s.Command == "" || s.Attached {
		return
	}
	var cfg extensionResourcesConfig
	if ps.h != nil && ps.h.cfg != nil {
		cfg = ps.h.cfg.ExtensionResources
	}
	res := resolveExtensionResources(cfg, os.LookupEnv, p, ps.enabledLocalProcessCount(), ps.logf)
	s.OOMScoreAdj = res.OOMScoreAdj
	if res.GoMemLimitMB > 0 && !p.Manifest.Runtime.IsDeno() && !hasEnvKey(s.Env, "GOMEMLIMIT") {
		s.Env = append(s.Env, "GOMEMLIMIT="+strconv.Itoa(res.GoMemLimitMB)+"MiB")
	}
}

func (ps *extensions) enabledLocalProcessCount() int {
	if ps == nil || ps.reg == nil {
		return 1
	}
	n := 0
	for _, item := range ps.reg.List() {
		if item == nil || !item.Record.Enabled || item.Problem != "" || item.Record.Remote != nil || item.Manifest == nil || item.Manifest.Runtime == nil {
			continue
		}
		if item.Manifest.Runtime.IsDeno() {
			continue
		}
		n++
	}
	if n < 1 {
		return 1
	}
	return n
}

func resolveExtensionResources(cfg extensionResourcesConfig, lookupEnv func(string) (string, bool), p *extension.Extension, activeCount int, logf func(string, ...any)) resolvedExtensionResources {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if lookupEnv == nil {
		lookupEnv = func(string) (string, bool) { return "", false }
	}
	if activeCount < 1 {
		activeCount = 1
	}

	// 1. Resolve OOMScoreAdj: default (+500) -> config -> env -> per-extension override.
	oomAdj := DefaultExtensionOOMScoreAdj
	if cfg.OOMScoreAdj != nil {
		oomAdj = sandbox.ClampOOMScoreAdj(*cfg.OOMScoreAdj)
	}
	if raw, ok := lookupEnv(envExtensionOOMScoreAdj); ok && strings.TrimSpace(raw) != "" {
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || v < 0 || v > sandbox.MaxOOMScoreAdj {
			logf("extension_resources: ignoring invalid %s=%q (want 0..%d)", envExtensionOOMScoreAdj, raw, sandbox.MaxOOMScoreAdj)
		} else {
			oomAdj = v
		}
	}

	// 2. Resolve host-wide memory settings.
	defaultMB := DefaultExtensionMemoryMB
	if cfg.DefaultMemoryMB != nil {
		if *cfg.DefaultMemoryMB <= 0 {
			defaultMB = 0
		} else {
			defaultMB = *cfg.DefaultMemoryMB
		}
	}
	if raw, ok := lookupEnv(envExtensionMemoryMB); ok && strings.TrimSpace(raw) != "" {
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || v < 0 {
			logf("extension_resources: ignoring invalid %s=%q (want >= 0)", envExtensionMemoryMB, raw)
		} else {
			defaultMB = v
		}
	}

	maxMB := max(cfg.MaxMemoryMB, 0)
	if raw, ok := lookupEnv(envExtensionMaxMemoryMB); ok && strings.TrimSpace(raw) != "" {
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || v < 0 {
			logf("extension_resources: ignoring invalid %s=%q (want >= 0)", envExtensionMaxMemoryMB, raw)
		} else {
			maxMB = v
		}
	}

	totalBudgetMB := max(cfg.TotalBudgetMB, 0)
	if raw, ok := lookupEnv(envExtensionMemoryBudgetMB); ok && strings.TrimSpace(raw) != "" {
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || v < 0 {
			logf("extension_resources: ignoring invalid %s=%q (want >= 0)", envExtensionMemoryBudgetMB, raw)
		} else {
			totalBudgetMB = v
		}
	}

	// 3. Apply per-extension overrides from config and env.
	var extOverride extensionResourceOverride
	if p != nil && len(cfg.Extensions) > 0 {
		if ov, ok := cfg.Extensions[p.Record.ID]; ok {
			extOverride = ov
		} else if sk := p.Record.StorageKey(); sk != "" && sk != p.Record.ID {
			if ov, ok := cfg.Extensions[sk]; ok {
				extOverride = ov
			}
		}
	}
	if extOverride.OOMScoreAdj != nil {
		oomAdj = sandbox.ClampOOMScoreAdj(*extOverride.OOMScoreAdj)
	}

	envOverrides := parseExtensionMemoryOverrides(lookupEnv, logf)
	var envExtMB *int
	if p != nil && len(envOverrides) > 0 {
		if v, ok := envOverrides[p.Record.ID]; ok {
			envExtMB = &v
		} else if sk := p.Record.StorageKey(); sk != "" && sk != p.Record.ID {
			if v, ok := envOverrides[sk]; ok {
				envExtMB = &v
			}
		}
	}

	// 4. Compute effective Go soft memory limit (MiB).
	goMemMB := 0
	switch {
	case envExtMB != nil:
		goMemMB = max(*envExtMB, 0)
	case extOverride.MemoryMB != nil:
		goMemMB = max(*extOverride.MemoryMB, 0)
	case p != nil && p.Manifest != nil && p.Manifest.Runtime != nil && p.Manifest.Runtime.Resources != nil && p.Manifest.Runtime.Resources.MemoryMB > 0:
		base := p.Manifest.Runtime.Resources.MemoryMB
		if maxMB > 0 && base > maxMB {
			base = maxMB
		}
		goMemMB = max(MinExtensionGoMemLimitMB, (base*manifestGoMemLimitPct)/100)
	default:
		limit := defaultMB
		if totalBudgetMB > 0 {
			share := max(MinExtensionBudgetShareMB, totalBudgetMB/activeCount)
			if limit == 0 || share < limit {
				limit = share
			}
		}
		if limit > 0 && maxMB > 0 && limit > maxMB {
			limit = maxMB
		}
		if limit > 0 && limit < MinExtensionGoMemLimitMB {
			limit = MinExtensionGoMemLimitMB
		}
		goMemMB = limit
	}

	return resolvedExtensionResources{
		OOMScoreAdj:  oomAdj,
		GoMemLimitMB: goMemMB,
	}
}

func parseExtensionMemoryOverrides(lookupEnv func(string) (string, bool), logf func(string, ...any)) map[string]int {
	raw, ok := lookupEnv(envExtensionMemoryOverrides)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	out := map[string]int{}
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		id, val, ok := strings.Cut(entry, "=")
		id, val = strings.TrimSpace(id), strings.TrimSpace(val)
		if !ok || id == "" {
			logf("extension_resources: ignoring malformed %s entry %q (want id=mb)", envExtensionMemoryOverrides, entry)
			continue
		}
		mb, err := strconv.Atoi(val)
		if err != nil || mb < 0 {
			logf("extension_resources: ignoring invalid %s entry %q (want non-negative integer MiB)", envExtensionMemoryOverrides, entry)
			continue
		}
		out[id] = mb
	}
	return out
}

func hasEnvKey(env []string, key string) bool {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) && len(kv) > len(prefix) {
			return true
		}
	}
	return false
}

// restart stops and starts an enabled extension immediately, clearing any OOM/crash backoff or circuit-breaker pause.
func (ps *extensions) restart(ctx context.Context, p *extension.Extension, who string) error {
	if p == nil {
		return errNoExtension
	}
	if !p.Record.Enabled {
		return i18n.Err("extension-status.restart_disabled", i18n.Args{"id": p.Record.ID})
	}
	ps.reg.Audit(ctx, p.Record.ID, "restart", who, nil)
	ps.logf("extension %s: restarted (by %s)", p.Record.ID, who)
	ps.apply(ps.runtimeContext(ctx), p.Record.ID)
	return nil
}
