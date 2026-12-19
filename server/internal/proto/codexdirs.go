package proto

import "slices"

// Blocked Codex home directories (#24650): per machine, patterns of CODEX_HOME directories kept out of Persona —
// the node neither discovers, remembers, hooks, scans nor lists sessions from a matching directory, and the hub
// prunes and refuses to remember matching homes or servers in codex_inventory. Shares the pattern syntax and matcher
// of blocked Claude config directories (claudedirs.go) and hidden Agent folders (agentdirs.go).

// CleanCodexDirPatterns trims spaces and trailing slashes, drops empty patterns, catch-all patterns that would block
// everything, and duplicates, keeping order.
func CleanCodexDirPatterns(in []string) []string {
	var out []string
	for _, raw := range in {
		p, ok := CleanDirPattern(raw)
		if !ok {
			continue
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// ValidCodexDirPattern reports whether p is a valid Codex directory block pattern (ValidDirPattern).
func ValidCodexDirPattern(p string) bool { return ValidDirPattern(p) }

// CodexDirBlocked reports whether dir (a CODEX_HOME value, "~/…" or absolute) matches a blocked pattern, or sits
// under a directory that does.
func CodexDirBlocked(dir, home string, patterns []string) bool {
	return CodexDirBlockedBy(dir, home, patterns) != ""
}

// CodexDirBlockedBy returns the first pattern that blocks dir ("" when none does), as the user wrote it.
func CodexDirBlockedBy(dir, home string, patterns []string) string {
	return DirPatternMatchedBy(dir, home, patterns)
}

// CodexDir is one Codex home directory of a machine as GET /api/v1/machines/{mid}/codex-dirs lists it.
type CodexDir struct {
	Path    string `json:"path"`              // as Codex was given it ("~/…" or absolute)
	Default bool   `json:"default,omitempty"` // the node's own default (~/.codex / legacy_home): never blocked
	Blocked bool   `json:"blocked,omitempty"`
	// BlockedBy: the pattern that blocks it, as written (a glob, or its own path).
	BlockedBy string `json:"blocked_by,omitempty"`
	// Source: "default"; "config" (hub.json machines[].codex_homes); "found" (discovered from a running codex or
	// remembered in codex_inventory).
	Source   string `json:"source"`
	Running  int    `json:"running"`            // codex processes observed in this home now (0 when unknown)
	Sessions int    `json:"sessions,omitempty"` // rollouts in it (0 for blocked homes: never scanned)
}
