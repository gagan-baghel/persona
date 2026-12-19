package node

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/node/secgate/inboxpolicy"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	originInbox = "inbox"
	// inboxLarkRefusal is deliberately actionable: the model has a supported way to finish its turn without sending.
	inboxLarkRefusal = "Inbox conversations cannot make outbound Lark calls directly; use inbox_suggest so the owner can confirm the action."
	// inboxMemoryWriteRefusal tells an Inbox AI twin to record durable conclusions in the knowledge base instead of
	// shared auto-memory, without blocking on an approval card (#21454).
	inboxMemoryWriteRefusal = "Inbox conversations do not write to shared auto-memory; record conclusions in the knowledge base with kb_update instead."
)

// inboxPermissionMode accepts only the manager's dedicated AI-twin field. The pure rule lives
// in inboxpolicy; this wrapper preserves the node call sites.
func inboxPermissionMode(configured, current string, keepCurrent bool) string {
	return inboxpolicy.PermissionMode(configured, current, keepCurrent)
}

// assistantOrigin is the manager-recorded origin for a model call. Session state covers Claude from before process
// start and every resumed conversation; the process record covers Codex while its proc-* key is becoming a thread id.
func (n *Node) assistantOrigin(id string) string {
	origin, _ := n.assistantOriginCwd(id)
	return origin
}

// assistantOriginCwd also returns the trusted directory the assistant process started in. A hook's current cwd may
// have changed since then and must not inherit directory-local assumptions made for the original assistant directory.
func (n *Node) assistantOriginCwd(id string) (string, string) {
	if n.state != nil {
		if st, ok := n.state.get(id); ok && st.Origin != "" {
			return st.Origin, st.Cwd
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	read := func(p *assistantProc) (string, string) {
		if p == nil {
			return "", ""
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.origin, p.cwd
	}
	if p := n.processes.Session(id); p != nil {
		return read(p)
	}
	if p := n.processes.Provisional(id); p != nil {
		return read(p)
	}
	if p := n.spare; p != nil && p.id == id {
		return read(p)
	}
	for _, p := range n.processes.Keys() {
		if p != nil && (p.id == id || p.cx != nil && p.cx.key == id) {
			return read(p)
		}
	}
	return "", ""
}

// inboxReadRules lets an Inbox investigation read the owner's installed Skills and knowledge base. Claude Code checks
// both a requested symlink path and its resolved target, so a linked Skills root or direct child Skill needs both rules.
// Nested links keep the usual permission flow. A comma cannot be carried by the comma-joined --allowedTools value.
func (n *Node) inboxReadRules() []string {
	var skillRoots []string
	if n.home != "" {
		skillRoots = append(skillRoots, filepath.Join(n.home, ".claude", "skills"))
	}
	if n.dir != "" {
		skillRoots = append(skillRoots, filepath.Join(n.dir, "skills"))
	}
	roots := slices.Clone(skillRoots)
	if n.dir != "" {
		roots = append(roots, filepath.Join(n.dir, "data"))
	}
	var rules []string
	add := func(path string) {
		if path == "" || strings.Contains(path, ",") {
			return
		}
		path = filepath.ToSlash(filepath.Clean(path))
		if path[0] != '/' {
			path = "/" + path // a Windows drive path
		}
		rule := "Read(/" + path + "/**)"
		if !slices.Contains(rules, rule) {
			rules = append(rules, rule)
		}
	}
	for _, root := range roots {
		if strings.Contains(root, ",") {
			continue
		}
		add(root)
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			add(resolved)
		}
	}
	// Installed Skills are commonly one symlink per Skill. Resolve just this bounded level rather than walking a Skill's
	// contents: its files may contain unrelated links, which retain the normal approval boundary.
	for _, root := range skillRoots {
		if strings.Contains(root, ",") {
			continue
		}
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			resolved, err := filepath.EvalSymlinks(filepath.Join(root, entry.Name()))
			if err != nil {
				continue
			}
			if info, err := os.Stat(resolved); err == nil && info.IsDir() {
				add(resolved)
			}
		}
	}
	return rules
}

// inboxSecretEntry is one secret file/glob or secret directory denied for origin:inbox. The
// node keeps this shape (with unexported fields) for its white-box tests; it maps to
// inboxpolicy.SecretEntry at the rule-engine boundary.
type inboxSecretEntry struct {
	path      string
	directory bool
}

// agySecretNames / agyInboxPolicyDirName are the canonical rule data owned by inboxpolicy.
var agySecretNames = inboxpolicy.AgySecretNames

const agyInboxPolicyDirName = inboxpolicy.AgyInboxPolicyDirName

// inboxRuntimePolicy is the node-computed isolation policy delivered to the verified built-in
// Antigravity companion. It is an alias so JSON field names stay identical.
type inboxRuntimePolicy = inboxpolicy.RuntimePolicy

// inboxOwnSteps is the asking conversation's own spilled-steps exception.
type inboxOwnSteps = inboxpolicy.OwnSteps

// inboxOwnStepsFor grants the exception to a read or in-file search asked by the Antigravity
// conversation itself. Runtime/session parsing stays Node-specific; the path decision is in
// inboxpolicy.
func inboxOwnStepsFor(runtimeID, sessionID, toolName string) inboxOwnSteps {
	if runtimeID != agyRuntimeID {
		return inboxOwnSteps{}
	}
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "read", "view_file", "read_file", "grep", "grep_search":
	default:
		return inboxOwnSteps{}
	}
	conversation, ok := agyConversationID(sessionID)
	if !ok {
		return inboxOwnSteps{}
	}
	return inboxpolicy.NewOwnSteps(conversation)
}

// inboxAgyRoots are the Antigravity CLI data directories whose credentials and Persona policy folders are closed to
// an Inbox conversation: the configured one and the default under the home directory.
func (n *Node) inboxAgyRoots() []string {
	var roots []string
	add := func(dir string) {
		if dir = proto.ExpandHome(strings.TrimSpace(dir), n.home); dir != "" && filepath.IsAbs(dir) {
			dir = filepath.Clean(dir)
			if !slices.Contains(roots, dir) {
				roots = append(roots, dir)
			}
		}
	}
	add(n.agyDataRoot())
	if n.home != "" {
		add(filepath.Join(n.home, ".gemini", "antigravity-cli"))
	}
	return roots
}

// inboxSecretDenyEntries assembles the node-local secret path entries from the hub data dir,
// the home secret lists and the known agent/Antigravity directories. This is the Node field
// extraction the policy core cannot own.
func (n *Node) inboxSecretDenyEntries(includeAgy bool) []inboxSecretEntry {
	var entries []inboxSecretEntry
	add := func(p string, directory bool) {
		if p != "" {
			entries = append(entries, inboxSecretEntry{path: p, directory: directory})
		}
	}
	if n.dir != "" {
		for _, name := range identity.DataSecrets {
			add(filepath.Join(n.dir, name), false)     // exact rules also make the launch contract explicit
			add(filepath.Join(n.dir, name+"*"), false) // DataSecrets covers backups by their name prefix
		}
		// These primary keys also have exact rules, rather than relying on the suffix globs below.
		for _, name := range []string{"secret.key", "launch.key"} {
			add(filepath.Join(n.dir, name), false)
		}
		for _, glob := range identity.DataCredentialGlobs() {
			add(filepath.Join(n.dir, glob), false)
		}
		for _, dir := range append(slices.Clone(identity.DataSecretDirs), "managers", "run", "extensions/run") {
			add(filepath.Join(n.dir, dir), true)
		}
	}
	if n.home != "" {
		for _, dir := range secretDirs {
			add(filepath.Join(n.home, dir), true)
		}
		for _, name := range secretFiles {
			add(filepath.Join(n.home, name), false)
		}
		// Managed Antigravity profiles keep their OAuth token files in private HOMEs under ~/.persona/agy-profiles,
		// including profiles disabled or deregistered without a purge: close the whole folder regardless of registry
		// state, so both the Claude Read denies and the companion deny_read_paths carry the same fixed rule.
		add(filepath.Join(n.home, identity.AgyManagedProfileDir), true)
	}
	claude, codex := n.knownAgentDirs()
	for _, dir := range claude {
		for _, name := range claudeSecretNames {
			add(filepath.Join(dir, name), false)
		}
	}
	for _, dir := range codex {
		for _, name := range codexSecretNames {
			add(filepath.Join(dir, name), false)
		}
	}
	if includeAgy {
		for _, dir := range n.inboxAgyRoots() {
			for _, name := range agySecretNames {
				add(filepath.Join(dir, name), false)
			}
			for _, sub := range []string{agyInboxPolicyDirName, "persona-supervision", "conversations"} {
				add(filepath.Join(dir, sub), true)
			}
			if parent := filepath.Dir(dir); parent != "" && parent != dir {
				add(filepath.Join(parent, "config"), true)
			}
		}
		if n.home != "" {
			add(filepath.Join(n.home, ".gemini", "config"), true)
		}
	}
	return entries
}

func inboxCoreEntries(entries []inboxSecretEntry) []inboxpolicy.SecretEntry {
	out := make([]inboxpolicy.SecretEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, inboxpolicy.NewSecretEntry(e.path, e.directory))
	}
	return out
}

// inboxSecretDenyRules keeps the bare Inbox Read allow away from credentials. The pure rule
// rendering lives in inboxpolicy.
func (n *Node) inboxSecretDenyRules() []string {
	return inboxpolicy.ReadRulesFromEntries(inboxCoreEntries(n.inboxSecretDenyEntries(false)))
}

// inboxAgySecretDenyPaths extends inboxSecretDenyRules with Antigravity credential/settings
// paths and returns slash-normalized patterns for both companion and node enforcement.
func (n *Node) inboxAgySecretDenyPaths() []string {
	return inboxpolicy.PatternsFromEntries(inboxCoreEntries(n.inboxSecretDenyEntries(true)))
}

func (n *Node) inboxRuntimePolicy(cwds ...string) inboxRuntimePolicy {
	return inboxpolicy.BuildRuntimePolicy(n.inboxAgySecretDenyPaths(), n.inboxSharedMemoryDenyPaths(cwds...))
}

// assistantSharedMemoryDirs returns the assistant's shared auto-memory directories (default profile and any other
// configured profile copies) for the assistant workspace(s) in cwds, n.dir/assistant, and n.home/.persona/assistant.
func (n *Node) assistantSharedMemoryDirs(cwds ...string) []string {
	var dirs []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	var candidates []string
	addCwd := func(c string) {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(candidates, c) {
			candidates = append(candidates, c)
		}
	}
	for _, c := range cwds {
		addCwd(c)
	}
	if n.dir != "" {
		addCwd(filepath.Join(n.dir, "assistant"))
	}
	if n.home != "" {
		addCwd(identity.AssistantDir(n.home))
	}
	for _, cwd := range candidates {
		if !oneMemory(cwd) {
			continue
		}
		key := memoryKey(cwd)
		add(n.memoryDir(cwd))
		for _, p := range n.projectDirs() {
			add(filepath.Join(p, key, "memory"))
		}
	}
	return dirs
}

func (n *Node) inboxSharedMemoryDenyPaths(cwds ...string) []string {
	var patterns []string
	for _, dir := range n.assistantSharedMemoryDirs(cwds...) {
		for _, p := range inboxOriginalAndResolved(dir) {
			pat := filepath.ToSlash(filepath.Clean(p))
			if pat == "" {
				continue
			}
			pat += "/**"
			if !slices.Contains(patterns, pat) {
				patterns = append(patterns, pat)
			}
		}
	}
	return patterns
}

// inboxPolicyEngine builds the pure decision engine bound to this Node's filesystem boundary.
// Node sentinel errors are mapped to the package's fail-closed sentinels so the core can use
// errors.Is without importing internal/node.
func (n *Node) inboxPolicyEngine() *inboxpolicy.Engine {
	return inboxpolicy.NewEngine(
		inboxpolicy.WithHome(n.home),
		inboxpolicy.WithResolver(func(p string) (string, error) {
			real, err := n.realPath(p)
			if err != nil {
				if errors.Is(err, errOffLimits) {
					return real, inboxpolicy.ErrOffLimits
				}
				if errors.Is(err, errTooManyLinks) {
					return real, inboxpolicy.ErrTooManyLinks
				}
				return real, err
			}
			return real, nil
		}),
		inboxpolicy.WithOffLimits(func(p string) error {
			if err := n.offLimits(p); err != nil && errors.Is(err, errOffLimits) {
				return inboxpolicy.ErrOffLimits
			}
			return nil
		}),
		inboxpolicy.WithSecretPatterns(n.inboxAgySecretDenyPaths),
		inboxpolicy.WithAgyRoots(n.inboxAgyRoots),
		inboxpolicy.WithMemoryPatterns(n.inboxSharedMemoryDenyPaths),
	)
}

func (n *Node) isInboxSharedMemoryPath(rawPath, baseCwd string, sessionCwds ...string) bool {
	return n.inboxPolicyEngine().SharedMemoryPath(rawPath, baseCwd, sessionCwds...)
}

func (n *Node) isInboxSharedMemoryWrite(toolName string, toolInput json.RawMessage, baseCwd string, sessionCwds ...string) bool {
	switch toolName {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
	default:
		return false
	}
	p := workspaceToolPath(toolName, toolInput)
	if p == "" {
		return false
	}
	return n.isInboxSharedMemoryPath(p, baseCwd, sessionCwds...)
}

func (n *Node) codexPathsTouchSharedMemory(paths []string, grantRoot, cwd, sessionCwd string) bool {
	for _, p := range paths {
		if n.isInboxSharedMemoryPath(p, cwd, sessionCwd) {
			return true
		}
	}
	return grantRoot != "" && n.isInboxSharedMemoryPath(grantRoot, cwd, sessionCwd)
}

func (n *Node) inboxRuntimePermissionMemoryDenied(toolName string, toolInput json.RawMessage, baseCwd, sessionCwd string) bool {
	return n.inboxPolicyEngine().RuntimePermissionMemoryDenied(toolName, toolInput, baseCwd, sessionCwd)
}

// inboxSecretPathDenied reports whether rawPath (or its resolved symlink target) refers to a credential or secret path
// that origin:inbox conversations must never read or modify.
func (n *Node) inboxSecretPathDenied(rawPath string) bool {
	return n.inboxSecretPathDeniedIn(rawPath, "")
}

// inboxSecretPathDeniedIn is inboxSecretPathDenied resolving relative paths against baseCwd when provided.
func (n *Node) inboxSecretPathDeniedIn(rawPath, baseCwd string) bool {
	return n.inboxSecretPathDeniedWithMode(rawPath, baseCwd, false)
}

func (n *Node) inboxSecretPathDeniedWithMode(rawPath, baseCwd string, recursive bool) bool {
	return n.inboxSecretPathDeniedFor(inboxOwnSteps{}, rawPath, baseCwd, recursive)
}

// inboxSecretPathDeniedFor is inboxSecretPathDeniedWithMode for a caller that knows which conversation asks: own lets
// that conversation read its own spilled tool outputs and nothing else in the policy folder.
func (n *Node) inboxSecretPathDeniedFor(own inboxOwnSteps, rawPath, baseCwd string, recursive bool) bool {
	return n.inboxPolicyEngine().SecretPathDeniedFor(own, rawPath, baseCwd, recursive)
}

func (n *Node) resolveInboxBaseDir(raw, fallbackBase string) ([]string, bool) {
	return n.inboxPolicyEngine().ResolveBaseDir(raw, fallbackBase)
}

func (n *Node) inboxRuntimePermissionSecretDenied(toolName string, toolInput json.RawMessage, baseCwd string) bool {
	return n.inboxRuntimePermissionSecretDeniedFor(inboxOwnSteps{}, toolName, toolInput, baseCwd)
}

// inboxRuntimePermissionSecretDeniedFor is inboxRuntimePermissionSecretDenied with the asking conversation's own
// spilled tool outputs readable (inboxOwnStepsFor decides whether the tool gets that).
func (n *Node) inboxRuntimePermissionSecretDeniedFor(own inboxOwnSteps, toolName string, toolInput json.RawMessage, baseCwd string) bool {
	return n.inboxPolicyEngine().RuntimePermissionSecretDeniedFor(own, toolName, toolInput, baseCwd)
}

// Pure rule functions move to inboxpolicy; these aliases preserve the node package surface and
// the existing white-box call sites and secgate option wiring.
var (
	inboxPathKey                 = inboxpolicy.PathKey
	inboxDecodeFileURI           = inboxpolicy.DecodeFileURI
	inboxJoinUncleaned           = inboxpolicy.JoinUncleaned
	inboxExpandHomeUncleaned     = inboxpolicy.ExpandHomeUncleaned
	inboxLiteralTildePresent     = inboxpolicy.LiteralTildePresent
	inboxUncleanedCandidates     = inboxpolicy.UncleanedCandidates
	inboxSensitiveVirtualRoot    = inboxpolicy.SensitiveVirtualRoot
	inboxPathIsAncestorOfPattern = inboxpolicy.PathIsAncestorOfPattern
	inboxDenyPatternMatches      = inboxpolicy.DenyPatternMatches
	isInboxContentSearchTool     = inboxpolicy.IsContentSearchTool
	isInboxTextEditTool          = inboxpolicy.IsTextEditTool
	isInboxRecursiveSearchTool   = inboxpolicy.IsRecursiveSearchTool
	isInboxFileOrSearchTool      = inboxpolicy.IsFileOrSearchTool
	inboxPatternCheck            = inboxpolicy.PatternCheck
	appendInboxStringOrSlice     = inboxpolicy.AppendStringOrSlice
	collectInboxToolPaths        = inboxpolicy.CollectToolPaths
	inboxOriginalAndResolved     = inboxpolicy.OriginalAndResolved
	inboxReadDenyRule            = inboxpolicy.ReadDenyRule
)

// inboxLarkOutbound says whether a parsed command can make a Lark change or is too opaque to prove read-only. It runs
// before configured allows, bypass-safe bot send/reply, and phone confirmation: none of those is an Inbox confirmation.
func inboxLarkOutbound(cfg proto.AssistantLark, v larkVerdict, command string) bool {
	for _, c := range v.Calls {
		if !larkCallRead(cfg.Gates, c) {
			return true
		}
	}
	if v.CliWrite || v.Unknown {
		return true
	}
	if _, write := gateWrite(cfg.Gates, command); write {
		return true
	}
	// A command substitution or unparsed fragment associated with a gated call cannot be shown to be read-only.
	return (v.Unsure || v.Unparsed) && (len(v.Calls) > 0 || larkCLIRe.MatchString(command))
}
