package node

import (
	"os"

	"github.com/nwverse/persona/server/internal/host"
)

// Restore directory reporting from the node's existing index, independently
// of the hub version. The index is only needed here, away from inventory polling.
func (n *Node) restoreBackendOrcaStarts(sessions map[string]sessionState) {
	for id, state := range sessions {
		if host.ParsePane(state.Pane).Kind != host.Orca {
			continue
		}
		index, err := n.localWorkspace().BackendSessionIndex(id)
		if err != nil {
			continue
		}
		if info, err := os.Lstat(index); err == nil && info.Mode().IsRegular() {
			state.OrcaBackendWorkspace = true
			sessions[id] = state
		}
	}
}
