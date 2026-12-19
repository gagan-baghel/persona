package fallback

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	replacementPriorityAgy    = 0
	replacementPriorityClaude = 1
	replacementPriorityOther  = 2
	replacementPriorityCodex  = 3
)

// ReplacementAgentKind normalizes a launcher's resolved agent metadata or built-in launcher name.
func ReplacementAgentKind(name, agent string) string {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "agy", "antigravity":
		return "agy"
	case "claude", "claude-code":
		return "claude"
	case "codex", "openai", "gpt":
		return "codex"
	case "":
	default:
		return strings.ToLower(strings.TrimSpace(agent))
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "agy", "antigravity":
		return "agy"
	case "claude", "claude-code":
		return "claude"
	case "codex", "codex-app", "codex_app":
		return "codex"
	case "pi", "cursor", "opencode", "omp", "traex":
		return strings.ToLower(strings.TrimSpace(name))
	default:
		return ""
	}
}

// ReplacementPriority returns the default automatic replacement rank (lower wins).
func ReplacementPriority(name, agent string) int {
	switch ReplacementAgentKind(name, agent) {
	case "agy":
		return replacementPriorityAgy
	case "claude", "":
		return replacementPriorityClaude
	case "codex":
		return replacementPriorityCodex
	default:
		return replacementPriorityOther
	}
}

// IsCodexReplacement reports whether a launcher runs Codex/GPT.
func IsCodexReplacement(name, agent string) bool {
	return ReplacementAgentKind(name, agent) == "codex"
}

// RunbookOpsTokens identify tiers or tasks explicitly scoped to mechanical runbook/deployment/ops work.
var RunbookOpsTokens = []string{
	"deploy", "deployment", "ops", "operation", "operations",
	"runbook", "playbook", "release", "infra", "sre",
	"maintenance", "oncall", "patrol", "mechanical",
}

// DevWorkTokens identify development, debugging, design, or research work.
var DevWorkTokens = []string{
	"dev", "development", "code", "coding", "debug", "debugging",
	"design", "architect", "architecture", "research", "implement",
	"implementation", "core", "feature", "refactor", "review",
	"investigate", "investigation", "fix", "bug",
}

// IsRunbookOpsTask reports whether a task is explicitly scoped to mechanical runbook/ops execution.
func IsRunbookOpsTask(tier, tierDesc string, readonly bool, title, why string) bool {
	if strings.TrimSpace(tier) != "" {
		return IsRunbookOpsTier(tier, tierDesc)
	}
	return !readonly && IsRunbookOpsTaskText(title, why)
}

// IsRunbookOpsTaskText reports whether a task's title/why text explicitly describes mechanical runbook/ops execution.
func IsRunbookOpsTaskText(title, why string) bool {
	combined := strings.ToLower(strings.TrimSpace(title + " " + why))
	if combined == "" {
		return false
	}
	if ContainsWordToken(combined, DevWorkTokens) ||
		ContainsAnySubstring(combined, "开发", "研发", "编码", "排查", "调试", "设计", "架构", "研究") { // i18n-ignore
		return false
	}
	return ContainsWordToken(combined, RunbookOpsTokens) ||
		ContainsAnySubstring(combined, "运维", "部署", "照手册", "按手册", "手册执行", "巡检", "值守") // i18n-ignore
}

// IsRunbookOpsTier reports whether a tier's name or description explicitly scopes it to mechanical runbook/ops work.
func IsRunbookOpsTier(name, description string) bool {
	nameLower := strings.ToLower(strings.TrimSpace(name))
	descLower := strings.ToLower(strings.TrimSpace(description))
	if ContainsWordToken(nameLower, DevWorkTokens) || ContainsWordToken(descLower, DevWorkTokens) {
		return false
	}
	if ContainsWordToken(nameLower, RunbookOpsTokens) || ContainsWordToken(descLower, RunbookOpsTokens) {
		return true
	}
	if ContainsAnySubstring(descLower, "开发", "研发", "编码", "排查", "调试", "设计", "架构", "研究") { // i18n-ignore
		return false
	}
	return ContainsAnySubstring(descLower, "运维", "部署", "照手册", "按手册", "手册执行", "巡检", "值守") // i18n-ignore
}

// ContainsWordToken reports whether text contains any alphanumeric word matching tokens.
func ContainsWordToken(text string, tokens []string) bool {
	if text == "" {
		return false
	}
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	for _, f := range fields {
		if slices.Contains(tokens, f) {
			return true
		}
	}
	return false
}

// ContainsAnySubstring reports whether text contains any of subs.
func ContainsAnySubstring(text string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(text, sub) {
			return true
		}
	}
	return false
}

// ReplacementReadonlyCompatible reports whether a launcher with the given agent and source can run a read-only task.
func ReplacementReadonlyCompatible(name, agent, source string) bool {
	switch ReplacementAgentKind(name, agent) {
	case "claude", "":
		return true
	case "agy":
		return compat.Source(source) == proto.HostAgy
	case "codex":
		return true
	default:
		return false
	}
}

// SortReplacementOrder stably orders items by default replacement priority.
func SortReplacementOrder[T any](items []T, key func(T) (name, agent string)) {
	slices.SortStableFunc(items, func(a, b T) int {
		na, aa := key(a)
		nb, ab := key(b)
		pa, pb := ReplacementPriority(na, aa), ReplacementPriority(nb, ab)
		if pa != pb {
			if pa < pb {
				return -1
			}
			return 1
		}
		return 0
	})
}

// SelectReplacementCandidates filters and orders automatic replacement candidates.
func SelectReplacementCandidates[T any](items []T, key func(T) (name, agent string), allowCodexWithOthers bool) []T {
	if len(items) == 0 {
		return nil
	}
	out := slices.Clone(items)
	SortReplacementOrder(out, key)
	if !allowCodexWithOthers {
		var nonCodex []T
		for _, item := range out {
			name, agent := key(item)
			if !IsCodexReplacement(name, agent) {
				nonCodex = append(nonCodex, item)
			}
		}
		if len(nonCodex) > 0 {
			return nonCodex
		}
	}
	return out
}
