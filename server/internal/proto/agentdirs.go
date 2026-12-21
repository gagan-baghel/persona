package proto

import (
	"path"
	"path/filepath"
	"strings"
)

// Agent folder rules: per computer, two parallel lists of folder patterns with one syntax and one matcher
// (DirPatternMatchedBy). Blocked Claude config folders (claudedirs.go) keep a CLAUDE_CONFIG_DIR out of collection:
// the node never scans it. Agent folder rules (HiddenAgentDir) act on the sessions whose working folder matches, for
// every runtime: a Block rule keeps them out of collection (the node lists nothing and sends nothing of them), a Hide
// rule leaves collection alone and only takes them out of Agents and the assistant's view
// (docs/protocol/protocol.md "Agent directory visibility").

// ValidDirPattern: a pattern filepath.Match understands (plus recursive "**" path segments), rooted at /, ~/
// (that computer's home), or starting with * (a folder name or name glob anywhere in the path). A Windows computer's
// folder may also be rooted at a drive or a share (C:\work, D:/repos/*, \\server\share\bots), the paths
// DirPatternMatchedBy reads in that computer's syntax (#27781, #32635).
func ValidDirPattern(p string) bool {
	if root, rest, ok := windowsRoot(p); ok {
		return validWindowsDirPattern(root, rest)
	}
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, "*") {
		return false
	}
	for seg := range strings.SplitSeq(filepath.ToSlash(p), "/") {
		if seg == "**" {
			continue
		}
		if _, err := filepath.Match(seg, ""); err != nil {
			return false
		}
	}
	_, err := filepath.Match(p, "")
	return err == nil
}

// validWindowsDirPattern checks a drive- or share-rooted pattern on its slash form with path.Match, the glob syntax
// the Windows matcher uses (dirGlobMatchSlash), whichever system the hub runs on: there a backslash is a separator,
// never an escape. The drive or share itself is a name, not a glob.
func validWindowsDirPattern(root, rest string) bool {
	if strings.ContainsAny(root, "*?[]") {
		return false
	}
	for seg := range strings.SplitSeq(strings.ReplaceAll(rest, `\`, "/"), "/") {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false
		}
	}
	return true
}

// CleanDirPattern trims spaces and trailing slashes; false when nothing is left or the pattern would cover
// everything (home, the root, or above home, however it is spelled, or a glob every folder matches: "*", "**",
// "/*", "/**", "~/**", or multi-segment recursive wildcards such as "/**/**" and "/**/*"). A Windows drive or share
// pattern is held to the same: its root (C:\, \\server\share) and C:\*, C:\**, C:\**\* are refused, and it keeps its
// spelling without trailing separators of either kind.
func CleanDirPattern(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if _, _, ok := windowsRoot(p); ok {
		_, rest, _ := windowsRoot(NodeClean(p))
		bare := strings.ReplaceAll(rest, `\`, "/")
		if strings.Trim(bare, "*") == "" || (strings.Contains(bare, "**") && strings.Trim(bare, "/*") == "") {
			return "", false
		}
		return strings.TrimRight(p, `/\`), true
	}
	clean := filepath.Clean(p)
	slash := filepath.ToSlash(clean)
	bare := strings.TrimPrefix(slash, "/")
	if blocksEverything(p) || strings.Trim(bare, "*") == "" ||
		(strings.Contains(bare, "**") && strings.Trim(bare, "/*") == "") {
		return "", false
	}
	if rest, ok := strings.CutPrefix(slash, "~/"); ok && strings.Contains(rest, "**") && strings.Trim(rest, "/*") == "" {
		return "", false
	}
	return strings.TrimRight(p, "/"), true
}

// dirGlobMatch matches candidate against pattern, supporting recursive "**" path segments (matching zero or
// more path segments) in addition to filepath.Match syntax on individual segments.
func dirGlobMatch(pattern, candidate string) bool {
	pSlash := filepath.ToSlash(pattern)
	if !strings.Contains(pSlash, "**") {
		ok, _ := filepath.Match(pattern, candidate)
		return ok
	}
	patSegs := strings.Split(pSlash, "/")
	hasDoublestar := false
	for _, s := range patSegs {
		if s == "**" {
			hasDoublestar = true
			break
		}
	}
	if !hasDoublestar {
		ok, _ := filepath.Match(pattern, candidate)
		return ok
	}
	pathSegs := strings.Split(filepath.ToSlash(candidate), "/")
	dp := make([]bool, len(pathSegs)+1)
	dp[0] = true
	for _, ps := range patSegs {
		next := make([]bool, len(pathSegs)+1)
		if ps == "**" {
			next[0] = dp[0]
			for j := 1; j <= len(pathSegs); j++ {
				next[j] = dp[j] || next[j-1]
			}
		} else {
			for j := 1; j <= len(pathSegs); j++ {
				if dp[j-1] {
					if ok, _ := filepath.Match(ps, pathSegs[j-1]); ok {
						next[j] = true
					}
				}
			}
		}
		dp = next
	}
	return dp[len(pathSegs)]
}

// DirPatternMatchedBy is the first pattern ("" when none) that matches dir or a folder above it, as the user wrote
// it. dir is "~/…" or absolute. A pattern is a path ("~/work"), a filepath.Match glob ("~/.automation/*",
// "~/workspaces_*/**/codex-home") or a folder name / name glob ("*workspaces*").
func DirPatternMatchedBy(dir, home string, patterns []string) string {
	if dir == "" || len(patterns) == 0 {
		return ""
	}
	dExpanded := ExpandHome(dir, home)
	if WindowsPath(dExpanded) || WindowsPath(home) {
		return dirPatternMatchedWindows(dExpanded, home, patterns)
	}
	d := filepath.Clean(dExpanded)
	for _, raw := range patterns {
		p := filepath.Clean(ExpandHome(raw, home))
		for c := d; ; {
			if dirGlobMatch(p, c) {
				return raw
			}
			if ok, _ := filepath.Match(p, filepath.Base(c)); ok {
				return raw
			}
			parent := filepath.Dir(c)
			if parent == c || parent == "." || parent == "/" || parent == "~" {
				break
			}
			c = parent
		}
	}
	return ""
}

func dirGlobMatchSlash(pattern, candidate string) bool {
	if !strings.Contains(pattern, "**") {
		ok, _ := path.Match(pattern, candidate)
		return ok
	}
	patSegs := strings.Split(pattern, "/")
	hasDoublestar := false
	for _, s := range patSegs {
		if s == "**" {
			hasDoublestar = true
			break
		}
	}
	if !hasDoublestar {
		ok, _ := path.Match(pattern, candidate)
		return ok
	}
	pathSegs := strings.Split(candidate, "/")
	dp := make([]bool, len(pathSegs)+1)
	dp[0] = true
	for _, ps := range patSegs {
		next := make([]bool, len(pathSegs)+1)
		if ps == "**" {
			next[0] = dp[0]
			for j := 1; j <= len(pathSegs); j++ {
				next[j] = dp[j] || next[j-1]
			}
		} else {
			for j := 1; j <= len(pathSegs); j++ {
				if dp[j-1] {
					if ok, _ := path.Match(ps, pathSegs[j-1]); ok {
						next[j] = true
					}
				}
			}
		}
		dp = next
	}
	return dp[len(pathSegs)]
}

func windowsSlashForm(p string) (slash, rootSlash string, ok bool) {
	clean := NodeClean(p)
	root, rest, ok := windowsRoot(clean)
	if !ok {
		return "", "", false
	}
	if strings.HasSuffix(root, `\`) {
		rootSlash = strings.ToLower(strings.TrimSuffix(root, `\`) + "/")
		if rest == "" {
			return rootSlash, rootSlash, true
		}
		return rootSlash + strings.ToLower(strings.ReplaceAll(rest, `\`, "/")), rootSlash, true
	}
	rootSlash = strings.ToLower(strings.ReplaceAll(root, `\`, "/"))
	if rest == "" {
		return rootSlash, rootSlash, true
	}
	return rootSlash + "/" + strings.ToLower(strings.ReplaceAll(rest, `\`, "/")), rootSlash, true
}

func dirPatternMatchedWindows(dExpanded, home string, patterns []string) string {
	dSlash, dRoot, dRooted := windowsSlashForm(dExpanded)
	if !dRooted {
		dSlash = strings.ToLower(path.Clean(strings.ReplaceAll(dExpanded, `\`, "/")))
	}
	for _, raw := range patterns {
		pExpanded := ExpandHome(raw, home)
		var pSlash string
		if s, _, ok := windowsSlashForm(pExpanded); ok {
			pSlash = s
		} else {
			pSlash = strings.ToLower(path.Clean(strings.ReplaceAll(pExpanded, `\`, "/")))
		}
		for c := dSlash; ; {
			if dirGlobMatchSlash(pSlash, c) {
				return raw
			}
			if !dRooted || c != dRoot {
				base := c
				if i := strings.LastIndexByte(c, '/'); i >= 0 {
					base = c[i+1:]
				}
				if ok, _ := path.Match(pSlash, base); ok {
					return raw
				}
			}
			if dRooted {
				if c == dRoot {
					break
				}
				i := strings.LastIndexByte(c, '/')
				if i < 0 || i < len(dRoot) || c[:i] == dRoot {
					break
				}
				c = c[:i]
				continue
			}
			parent := path.Dir(c)
			if parent == c || parent == "." || parent == "/" || parent == "~" {
				break
			}
			c = parent
		}
	}
	return ""
}

// DirPatternMatchedOn is DirPatternMatchedBy on a machine whose home may be reached through a link (real, the home
// with its links followed; "" when it is none): a dir or pattern written under either name of the home is the same
// folder. Runtimes record a session's working folder either way (Codex resolves links, a shell's $PWD keeps them).
func DirPatternMatchedOn(dir, home, real string, patterns []string) string {
	d := HomeNamed(dir, home, real)
	for _, p := range patterns {
		if DirPatternMatchedBy(d, home, []string{HomeNamed(p, home, real)}) != "" {
			return p
		}
	}
	return ""
}

// HiddenAgentDir is one Agent folder rule of a computer: its sessions are blocked (Action AgentDirBlock: not collected,
// nothing about them reaches the hub) or hidden (AgentDirHide: collected, left out of the views). A rule switched off
// stays listed and does nothing. The list keeps the name it had when hiding was its only action (#8578, #10053).
type HiddenAgentDir struct {
	Pattern string `json:"pattern"`
	Enabled bool   `json:"enabled"`
	// Action is AgentDirBlock or AgentDirHide. A rule saved without one (before blocking, or by an older client) is
	// AgentDirHide: what it did then. A new rule is AgentDirBlock unless Hide is chosen (the apps, persona_settings).
	Action string `json:"action,omitempty"`
}

// The actions of an Agent folder rule.
const (
	AgentDirBlock = "block"
	AgentDirHide  = "hide"
)

// Blocks: the rule blocks its sessions (switched on, action block).
func (r HiddenAgentDir) Blocks() bool { return r.Enabled && r.Action == AgentDirBlock }

// CleanAgentDirAction is action as stored: "" is AgentDirHide; false when it is neither.
func CleanAgentDirAction(action string) (string, bool) {
	switch action {
	case "", AgentDirHide:
		return AgentDirHide, true
	case AgentDirBlock:
		return AgentDirBlock, true
	}
	return "", false
}

// HiddenAgentDirs is what GET / PUT /api/v1/machines/{mid}/agent-dirs/hidden answer: the computer's rules, in the
// order the user added them, and its home for showing "~" (empty before its node first said).
type HiddenAgentDirs struct {
	SupportsExpectedRules bool             `json:"supports_expected_rules,omitempty"`
	Rules                 []HiddenAgentDir `json:"rules"`
	Home                  string           `json:"home,omitempty"`
}

// MaxHiddenAgentDirs bounds one computer's rules.
const MaxHiddenAgentDirs = 100

// BlockedAgentDirPatterns are the patterns of the rules that block (Blocks): what the node is told to keep out
// (node.configure agent_dirs_blocked).
func BlockedAgentDirPatterns(rules []HiddenAgentDir) []string {
	out := []string{}
	for _, r := range rules {
		if r.Blocks() {
			out = append(out, r.Pattern)
		}
	}
	return out
}

// HiddenAgentDirPatterns are the patterns of the rules switched on, blocking ones included: the manager leaves all of
// their sessions out of the views, so a node that does not take agent_dirs_blocked yet only hides what it should block.
func HiddenAgentDirPatterns(rules []HiddenAgentDir) []string {
	var out []string
	for _, r := range rules {
		if r.Enabled {
			out = append(out, r.Pattern)
		}
	}
	return out
}
