package node

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/node/secgate"
)

// visualizationMaxBytes is the hard cap for one visualization fragment (1 MiB).
const visualizationMaxBytes = secgate.MaxBytes

// visualizationHTML reads one visualization item's HTML/SVG fragment after strict session-scoped
// containment, symlink, extension, and size checks in secgate.
func (n *Node) visualizationHTML(sessionID, itemID string) (string, error) {
	f, err := n.file(sessionID)
	if err != nil {
		return "", n.readErr(sessionID, err)
	}
	n.refresh(sessionID, f)
	it, err := f.Full(itemID)
	if err != nil {
		return "", fmt.Errorf("session %s: %w", sessionID, err)
	}
	if it.Visualization == nil {
		return "", fmt.Errorf("no visualization %s in session %s", itemID, sessionID)
	}
	if !f.Meta().Codex {
		return secgate.ReadClaude(f.Where(), sessionID, it.Visualization.Path)
	}
	home, ownerID := n.codexHome(), sessionID
	if n.sessionScope == nil {
		home = n.legacyCodexHome()
	}
	if src, ok := n.codexSource(sessionID); ok {
		if n.sessionScope == nil && src.home != "" {
			home = src.home
		}
		if src.thread != "" {
			ownerID = src.thread
		}
	}
	return secgate.ReadCodex(home, ownerID, mainThread(home, ownerID), it.Visualization.Path, validID)
}
