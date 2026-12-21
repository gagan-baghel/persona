package node

import (
	"path/filepath"

	usagemeterlocal "github.com/nwverse/persona/server/internal/usagemeter/local"
)

// The live meter uses the node's scoped discovery, registered homes and cached rollouts.
func (n *Node) usageAdapters() []usagemeterlocal.UsageSource {
	return usagemeterlocal.Sources(n.home, n.sessionScope != nil, n.projectTranscripts,
		n.meteredCodexHomes, n.traexHome(), recentUsageRollouts, n.agyUsageRoots)
}

func recentUsageRollouts(home string) []string {
	var paths []string
	for _, r := range rolloutSegments(home) {
		paths = append(paths, r.path)
	}
	return paths
}

// usageAgents are the agents this node meters, by file and by query.
func (n *Node) usageAgents() []string {
	var out []string
	for _, ad := range n.usageAdapters() {
		out = append(out, ad.Agent())
	}
	for _, q := range n.usageQueries() {
		out = append(out, q.agent())
	}
	return out
}

// meteredCodexHomes are the Codex homes whose usage is metered: every one (usageCodexHomes), or a session scope's own.
func (n *Node) meteredCodexHomes() []string {
	if n.sessionScope != nil {
		return n.readableUsageCodexHomes([]string{n.codexHome()})
	}
	return n.readableUsageCodexHomes(n.usageCodexHomes())
}

// codexUsageSource uses the registry's public ID for a live report. Two
// registered homes can contain the same raw thread ID. As in the session
// list the header takes precedence over a continued segment's filename.
func codexUsageSource(path, legacy string) string {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if base := filepath.Base(dir); base == "sessions" || base == "archived_sessions" {
			home := canonicalCodexHome(filepath.Dir(dir), "")
			if id := rolloutThreadID(home, path); id != "" && home != "" {
				return codexSourceID(home, id, legacy)
			}
			break
		}
	}
	return ""
}

// agyUsageRoots adds the roots learned from live accounts after T3 profiles.
func (n *Node) agyUsageRoots() []string {
	n.agyRoots.mu.Lock()
	extra := append([]string(nil), n.agyRoots.extra...)
	n.agyRoots.mu.Unlock()
	return usagemeterlocal.AgyRoots(n.agyDataRoot(), t3codeHome(), extra, n.dirProbes.ListBudget(), n.dirReadable)
}
