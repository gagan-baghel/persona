package inboxpolicy

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// PermissionMode accepts only the manager's dedicated AI-twin field. Missing, Plan and unknown
// values stay in default, preserving the MCP allowlist and rolling-upgrade safety. A live
// process keeps its existing mode; the latest setting applies when a stopped process resumes or
// a new conversation starts.
func PermissionMode(configured, current string, keepCurrent bool) string {
	if keepCurrent {
		return current
	}
	if configured == proto.ModePlan || !slices.Contains(proto.PermissionModes, configured) {
		return proto.ModeDefault
	}
	return configured
}

// SecretEntry is one secret file/glob or secret directory denied for origin:inbox. Its
// fields are unexported so a new library package adds no exported-field record; build it
// with NewSecretEntry.
type SecretEntry struct {
	path      string
	directory bool
}

// NewSecretEntry builds a secret entry.
func NewSecretEntry(path string, directory bool) SecretEntry {
	return SecretEntry{path: path, directory: directory}
}

// Path returns the denied path or glob.
func (e SecretEntry) Path() string { return e.path }

// Directory reports whether the entry is a whole directory tree.
func (e SecretEntry) Directory() bool { return e.directory }

// AgySecretNames are the credential/configuration files inside an Antigravity CLI data
// directory that must never be read or modified by an Inbox conversation.
var AgySecretNames = []string{
	agy.LegacyTokenFile,
	agy.UnifiedTokenFile,
	agy.UnifiedSessionFile,
	"settings.json",
	"mcp_config.json",
	"hooks.json",
	"conversation_summaries.db",
	"conversation_summaries.db-wal",
	"conversation_summaries.db-shm",
	"conversation_summaries.db-journal",
	"conversation_summaries.db*",
}

// RuntimePolicy is the node-computed isolation policy delivered to the verified built-in
// Antigravity companion when starting or resuming an origin:inbox conversation. Fields are
// unexported (a new library package starts with no exported-field records); MarshalJSON keeps
// the exact wire tags and shape.
type RuntimePolicy struct {
	denyReadPaths     []string
	forbidElicitation bool
	forceCommandAsk   bool
}

// MarshalJSON renders the companion policy payload with its fixed JSON field names.
func (p RuntimePolicy) MarshalJSON() ([]byte, error) {
	type wire struct {
		DenyReadPaths     []string `json:"deny_read_paths,omitempty"`
		ForbidElicitation bool     `json:"forbid_elicitation"`
		ForceCommandAsk   bool     `json:"force_command_ask"`
	}
	return json.Marshal(wire{
		DenyReadPaths:     p.denyReadPaths,
		ForbidElicitation: p.forbidElicitation,
		ForceCommandAsk:   p.forceCommandAsk,
	})
}

// BuildRuntimePolicy combines the credential deny patterns with the shared-memory deny patterns
// into the fixed isolation policy payload.
func BuildRuntimePolicy(secretPatterns, memoryPatterns []string) RuntimePolicy {
	patterns := slices.Clone(secretPatterns)
	for _, pat := range memoryPatterns {
		if !slices.Contains(patterns, pat) {
			patterns = append(patterns, pat)
		}
	}
	return RuntimePolicy{
		denyReadPaths:     patterns,
		forbidElicitation: true,
		forceCommandAsk:   true,
	}
}

// AgyInboxPolicyDirName is the folder under an Antigravity data directory where the companion
// writes each Inbox conversation's isolated settings.
const AgyInboxPolicyDirName = "persona-inbox-policy"

// agyInboxPolicyDirRe is one conversation's folder under AgyInboxPolicyDirName.
var agyInboxPolicyDirRe = lazyre.New(`^inbox-[A-Za-z0-9_.-]{1,120}$`)

// OwnSteps is the one read an Inbox Antigravity conversation has inside the policy folder:
// the tool outputs agy cut short and spilled for it. The zero value grants nothing. Its field
// is unexported; build a non-empty one with NewOwnSteps.
type OwnSteps struct {
	conversation string
}

// NewOwnSteps names the asking conversation whose spilled steps may be read.
func NewOwnSteps(conversation string) OwnSteps { return OwnSteps{conversation: conversation} }

// Conversation returns the asking conversation id.
func (o OwnSteps) Conversation() string { return o.conversation }

// ReadRulesFromEntries renders Claude Code Read deny rules from secret entries, expanding each
// path to its written and resolved forms.
func ReadRulesFromEntries(entries []SecretEntry) []string {
	var rules []string
	for _, entry := range entries {
		for _, p := range OriginalAndResolved(entry.path) {
			rule := ReadDenyRule(p, entry.directory)
			if rule != "" && !slices.Contains(rules, rule) {
				rules = append(rules, rule)
			}
		}
	}
	return rules
}

// PatternsFromEntries renders slash-normalized original and resolved deny patterns (with /**
// for directories) for both the companion-side settings and the node-side hard-deny enforcement.
func PatternsFromEntries(entries []SecretEntry) []string {
	var patterns []string
	for _, entry := range entries {
		for _, p := range OriginalAndResolved(entry.path) {
			pat := filepath.ToSlash(filepath.Clean(p))
			if pat == "" {
				continue
			}
			if entry.directory {
				pat += "/**"
			}
			if !slices.Contains(patterns, pat) {
				patterns = append(patterns, pat)
			}
		}
	}
	return patterns
}

// OpenOwnSteps returns the deny patterns that close the policy folder when every candidate
// (written and resolved form of one requested path) stays inside this conversation's own steps
// directory. A path that leaves by "..", names another conversation, or reaches anything else
// through a link has a form outside it and yields nothing, so the caller refuses it as before.
func OpenOwnSteps(own OwnSteps, candidates []string, agyRoots []string) []string {
	if own.conversation == "" || len(candidates) == 0 {
		return nil
	}
	steps := "/brain/" + own.conversation + "/.system_generated/steps/"
	var realDirs, policyDirs []string
	for _, root := range agyRoots {
		for _, r := range OriginalAndResolved(root) {
			realDirs = append(realDirs, PathKey(r)+steps)
			policyDirs = append(policyDirs, PathKey(filepath.Join(r, AgyInboxPolicyDirName)))
		}
	}
	inReal := func(cand string) bool {
		for _, dir := range realDirs {
			if strings.HasPrefix(cand, dir) && len(cand) > len(dir) {
				return true
			}
		}
		return false
	}
	inPolicy := func(cand string) bool {
		for _, dir := range policyDirs {
			rest, ok := strings.CutPrefix(cand, dir+"/")
			if !ok {
				continue
			}
			name, rest, ok := strings.Cut(rest, "/")
			if !ok || !agyInboxPolicyDirRe.MatchString(name) {
				continue
			}
			if file, ok := strings.CutPrefix(rest, "gemini/antigravity-cli"+steps); ok && file != "" {
				return true
			}
		}
		return false
	}
	reached := false
	for _, cand := range candidates {
		key := PathKey(cand)
		switch {
		case inReal(key):
			reached = true
		case inPolicy(key):
		default:
			return nil
		}
	}
	if !reached {
		return nil
	}
	patterns := make([]string, 0, len(policyDirs))
	for _, dir := range policyDirs {
		patterns = append(patterns, strings.ToLower(dir)+"/**")
	}
	return patterns
}
