package node

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node/localext"
)

func mcpToolsParams(input json.RawMessage, session string, assistant, guest bool) assistantwire.MCPToolsQuery {
	return localext.Query(input, session, assistant, guest)
}

// Read the launch snapshot under the same lock as runner handover.
func (p *assistantProc) startupCatalog() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.catalogDigest
}

func (n *Node) staleCatalog(ctx context.Context, p *assistantProc) bool {
	digest := localext.Probe(ctx, n.discoverMCP, n.guestMCPSessionID(p.id), p.cwd, p.toolSet, p.guest)
	return digest != "" && digest != p.startupCatalog()
}

// Every launch, including retries and cold compactions, starts with a fresh snapshot.
// No predecessor still owns the session when the launch path reaches this point.
func (n *Node) launchCatalog(ctx context.Context, id, cwd, set string, guest, claudePrewarm bool) string {
	return localext.ProbePrepareAndWarm(ctx, &n.toolVisibility, n.discoverMCP, n.guestMCPSessionID(id), id, cwd, set, guest, func() {
		if claudePrewarm && !guest {
			n.prewarmMCPDiscovery(id, true, localext.ClaudePrewarmQuery(id, cwd, set))
		}
	})
}
