package extmgr

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

// A plugin may take over one of the hub's own connectors while it moves out of the hub (connector.MigratableConnectors:
// Feishu through the Lark extension, docs/plans/plan-extensions.md "Step 3"). The id stays (the knowledge base's chats
// lark-<feed>, the inbox's source and mutes, Settings › Connectors all go by it): while the plugin's connector is
// registered the hub's own is out of the registry, and the hub's own loops for it stand down (h.migrated holds it);
// when the plugin is switched off or removed, the hub's comes back.

// yieldOwnConnector takes the hub's own connector id out of the registry for a plugin's (a migratable id only).
func (h *Manager) yieldOwnConnector(id string) {
	if !slices.Contains(connector.MigratableConnectors, id) {
		return
	}
	own := h.connectors.Get(id)
	if own == nil {
		return
	}
	if _, isExtension := own.(*proc.Conn); isExtension {
		return
	}
	h.migrated.Store(id, own)
	h.connectors.Remove(id)
	h.logf("connector %s: a plugin takes it over", id)
}

// restoreOwnConnector puts the hub's own connector id back (the plugin's is gone, or could not be added).
// The caller holds connectorChange(id).mu.
func (h *Manager) restoreOwnConnector(id string) {
	v, ok := h.migrated.LoadAndDelete(id)
	if !ok || h.connectors.Get(id) != nil {
		return
	}
	ctx := context.Background()
	own := v.(connector.Connector)
	cs, readErr := h.readConnectorSettings(ctx)
	if readErr != nil {
		h.logf("connectors: settings: %v", readErr)
	}
	h.connectors.StartOff(id)
	if err := h.addConnector(own); err != nil {
		h.logf("connector %s: back to the hub's own: %v", id, err)
		return
	}
	h.restoreConnectorPreferences(own, cs, readErr, h.connectorChange(id))
	h.logf("connector %s: back to the hub's own", id)
}

// removeExtensionConnector takes a plugin's connector out, and gives a migratable id back to the hub.
func (h *Manager) removeExtensionConnector(id string) {
	ch := h.connectorChange(id)
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if id == mailID {
		h.connectors.RemoveAndWait(id)
	} else if id == githubwire.ID {
		h.connectors.RemoveAndWait(id)
		h.clearGitHubExtToken()
	} else if id == imessagewire.ID {
		// Keep the stopped slot visible until Replace publishes its successor.
		// A disabled or uninstalled reader has no successor.
		row := h.imessageRow()
		if h.trustedIMessageReader(row) && h.imessageMachine(row) != "" {
			h.applyIMessageHoldLocked(context.Background(), ch, nil)
			return
		}
		h.connectors.Remove(id)
		h.applyIMessageHoldLocked(context.Background(), ch, nil)
	} else {
		h.connectors.Remove(id)
	}
	h.restoreOwnConnector(id)
}

// hasOwnConnector says whether the hub has a connector of its own with id (running, or set aside for a plugin's).
func (h *Manager) hasOwnConnector(id string) bool {
	// A compiled GitHub module keeps the shared sign-in and preferences across an extension uninstall
	// even when the module is switched off and the registry slot is empty.
	if id == mailID {
		return true
	}
	if id == githubwire.ID {
		_, compiled := builtinext.LookupProgram(id)
		return compiled
	}
	if _, ok := h.migrated.Load(id); ok {
		return true
	}
	c := h.connectors.Get(id)
	if c == nil {
		return false
	}
	_, isExtension := c.(*proc.Conn)
	return !isExtension
}
