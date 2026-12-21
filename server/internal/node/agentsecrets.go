package node

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/writeboundary"
)

// Agent runtimes keep their credentials in their own config directories, which a launcher may move: Claude Code in
// $CLAUDE_CONFIG_DIR (else ~/.claude), Codex in $CODEX_HOME (else ~/.codex). A launcher's gateway token also sits in the
// `env` of Claude Code's settings. The file guard refuses these files in every such directory the node knows, not only
// the default ones (#1959); the rest of the directory (projects, transcripts, sessions) stays readable.

// claudeSecretNames are the files of a Claude Code config directory that hold credentials.
var claudeSecretNames = []string{".credentials.json", "settings.json", "settings.local.json"}

// codexSecretNames are the files of a Codex home that hold credentials.
var codexSecretNames = []string{"auth.json"}

// agyCredentialNames are the files of an Antigravity CLI data directory that hold credentials or settings.
var agyCredentialNames = []string{agy.LegacyTokenFile, agy.UnifiedTokenFile, agy.UnifiedSessionFile, "settings.json"}

// agentSecret says whether path (absolute, clean) is a credential of an agent config directory the node knows. It
// reads only what is already known (no process scan) and compares by name as written and by the directories' real
// paths, so a link to such a directory is refused as the directory is.
func (n *Node) agentSecret(path string) bool {
	dir, base := filepath.Dir(path), strings.ToLower(filepath.Base(path))
	claude, codex := n.knownAgentDirs()
	return secretIn(dir, base, claude, claudeSecretNames) ||
		secretIn(dir, base, codex, codexSecretNames) ||
		secretIn(dir, base, n.knownAgyDirs(), agyCredentialNames) ||
		n.managedAgyProfileSecret(path)
}

// managedAgyProfileSecret refuses the whole managed Antigravity profiles folder (~/.persona/agy-profiles), not only
// the profiles the registry still lists: a disabled profile or one deregistered without a purge leaves its OAuth
// token files on disk, so the rule matches the fixed home-relative folder instead of reading the registry. A link
// into the folder is refused too, because realPath checks every resolved component with offLimits.
func (n *Node) managedAgyProfileSecret(path string) bool {
	rel, ok := homeRel(fold(path), n.home)
	if !ok {
		return false
	}
	return identity.AgyManagedProfilePath(rel)
}

func (n *Node) knownAgyDirs() []string {
	return writeboundary.KnownAgyDirs(n.agyDataRoot(), n.home)
}

func secretIn(dir, base string, dirs, names []string) bool {
	if !slices.Contains(names, base) {
		return false
	}
	d := fold(dir)
	for _, c := range dirs {
		if fold(c) == d {
			return true
		}
		if real := evalExistingPrefix(c); real != "" && fold(real) == d {
			return true
		}
	}
	return false
}

// knownAgentDirs lists the Claude Code config directories and Codex homes the node knows of now, expanded and
// absolute: the defaults, the session scope's, those seen in running processes and those the hub configured.
func (n *Node) knownAgentDirs() (claude, codex []string) {
	add := func(list []string, p string) []string {
		if p = proto.ExpandHome(strings.TrimSpace(p), n.home); p != "" && filepath.IsAbs(p) {
			p = filepath.Clean(p)
			if !slices.Contains(list, p) {
				list = append(list, p)
			}
		}
		return list
	}
	if n.sessionScope != nil {
		claude = add(claude, n.sessionScope.claude)
		codex = add(codex, n.sessionScope.codex)
	}
	claude = add(claude, os.Getenv("CLAUDE_CONFIG_DIR"))
	codex = add(codex, os.Getenv("CODEX_HOME"))
	if n.home != "" {
		claude = add(claude, claudeDirOf(n.home))
		claude = add(claude, filepath.Join(n.home, ".claude"))
		codex = add(codex, filepath.Join(n.home, ".codex"))
	}
	if d := n.cdirs; d != nil {
		d.mu.Lock()
		for _, c := range append(slices.Clone(d.found), d.known...) {
			claude = add(claude, c)
		}
		for _, c := range d.byPID {
			claude = add(claude, c)
		}
		d.mu.Unlock()
	}
	if r := n.codices; r != nil {
		r.mu.Lock()
		for _, h := range r.config.Homes {
			codex = add(codex, h)
		}
		for _, s := range r.config.Servers {
			codex = add(codex, s.Home)
		}
		if r.config.LegacyHome != "" {
			codex = add(codex, r.config.LegacyHome)
		}
		for _, s := range r.threads {
			codex = add(codex, s.home)
		}
		r.mu.Unlock()
	}
	return claude, codex
}
