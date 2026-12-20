package node

import (
	"path/filepath"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/codex/codexhistory"
)

// codexTranscriptGlob is the test-injectable rollout glob seam. It is also
// taken by the home-index block helper in codex_home_index_test.go.
var codexTranscriptGlob = filepath.Glob

const (
	oldCodexLookupFor = codexhistory.OpaqueLookupTTL
	oldCodexLookupMax = codexhistory.OpaqueLookupMax
)

// oldCodexLookup is the node-root alias for the node-free cache entry shape.
// node.go's oldCache field keeps this map type; the decision rules live in
// agentexec/codex/codexhistory.
type oldCodexLookup = codexhistory.OpaqueEntry

// oldCodexTranscript resolves an opaque identity after its rollout has aged out
// of discovery and the node has restarted. This is a read lookup, not inventory:
// do not register the source, which would advertise old or archived conversations.
func (n *Node) oldCodexTranscript(id string) string {
	return n.oldCodexTranscriptIn(id, nil)
}

func (n *Node) oldCodexTranscriptIn(id string, pass *codexListPass) string {
	if n.codices == nil || len(id) != len("c0de-")+32 || !validID(id) {
		return ""
	}
	cfg := n.codexInventory()
	var homes []string
	skippedUnavailable := false
	for _, configured := range cfg.Homes {
		home := canonicalCodexHome(configured, n.home)
		if home == "" || home == cfg.LegacyHome {
			continue
		}
		if pass.homeUnavailable(home) || pass.refreshingRollouts(home) || n.codexHomeStalled(home) {
			skippedUnavailable = true
			continue
		}
		if n.codexHomeKnownAbsent(home) {
			continue
		}
		homes = append(homes, home)
	}
	lookup := n.opaqueTranscriptLookup()
	deadline := time.Now().Add(n.codexHomeListBudget())
	scan := func(home string) ([]string, bool) {
		paths, failure := n.codices.index.probeWithFailure(home, deadline, func() []string {
			return lookup.ScanPatterns(home)
		})
		if failure.reason != "" {
			pass.markHomeUnavailable(home, failure)
			return nil, true
		}
		return paths, false
	}
	return lookup.Resolve(id, cfg.LegacyHome, homes, scan, !skippedUnavailable)
}

// opaqueTranscriptLookup binds the node's shared oldCache map and mutex to the
// node-free state machine. The map is initialized here so the engine and the
// node field always share one map instance.
func (n *Node) opaqueTranscriptLookup() *codexhistory.OpaqueLookup {
	if n.oldCache == nil {
		n.oldCache = map[string]oldCodexLookup{}
	}
	return codexhistory.NewOpaqueLookup(n.oldCache, &n.mu,
		codexhistory.WithOpaqueGlob(func(pattern string) ([]string, error) { return codexTranscriptGlob(pattern) }),
		codexhistory.WithOpaqueLog(n.logf),
		codexhistory.WithOpaqueThreadID(rolloutThreadID),
	)
}
