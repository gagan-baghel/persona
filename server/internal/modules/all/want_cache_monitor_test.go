//go:build !persona_without_cache_monitor && !persona_core_only

package all

func init() { wantStandards = append(wantStandards, "cache-monitor") }
