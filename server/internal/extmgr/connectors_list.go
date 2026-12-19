package extmgr

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// legacyConnectors had rows of their own in Settings › Connectors before the app drew them from GET /api/v1/connectors
// (migration M6): an app from before draws every connector listed as a row of its own, so they are listed only when
// asked for (?all=1), or it would show them twice.
var legacyConnectors = map[string]bool{"lark": true, "mail": true}

func (h *Manager) listedConnectors(ctx context.Context, all bool) []connector.Info {
	h.requestLarkCLIRecovery(ctx)
	h.retryConnectorPreferences(ctx)
	out := []connector.Info{}
	for _, info := range h.connectors.Infos(ctx) {
		if info.ID == "github" && info.Options != nil {
			info.Options = h.withGitHubMutes(ctx, info.Options)
		}
		if info.ID == "mail" {
			info.SyncHealth = h.projectMailSync(h.mailSync(ctx), info.Enabled, info.Inbox, info.Archive)
		} else {
			info.SyncHealth = h.projectConnectorSync(info.ID, info.SyncHealth, info.Inbox, info.Archive)
		}
		h.enrichConnectorInfo(&info)
		h.presentIMessageHold(ctx, &info)
		if all || !legacyConnectors[info.ID] {
			out = append(out, info)
		}
	}
	return out
}

// Show the owner's saved switch and Mac status while sharing is paused.
func (h *Manager) presentIMessageHold(_ context.Context, info *connector.Info) {
	if info == nil || info.ID != imessagewire.ID {
		return
	}
	rec := h.imessageSwitch.Load()
	if rec == nil || rec.regime != imessageRegimePackage || rec.effective || !h.connectorSwitchShown(info.ID) {
		return
	}
	p := h.imessageProvider.Load()
	if p == nil || !h.imessageHeldBy(p) {
		return
	}
	status, errText, guide, via := p.lastCheck()
	info.Enabled = true
	info.Status = status
	info.Error = errText
	info.Guide = guide
	info.Via = via
	info.Account = p.name
}

// enrichConnectorInfo populates authoritative config_source and auth_mode from the live connector
// and its owning extension manifest (when any), so clients share a single source of truth.
func (h *Manager) enrichConnectorInfo(info *connector.Info) {
	if h == nil || h.connectors == nil || info == nil {
		return
	}
	c := h.connectors.Get(info.ID)
	if c == nil {
		return
	}
	var extID, extSource string
	if owner := h.extensions.ownerOf(c); owner != nil {
		extID = owner.id
	} else if ic, ok := c.(connector.IdentifiedConnector); ok {
		if ident, has := ic.ExtensionIdentity(); has {
			extID, extSource = ident.Extension, ident.Source
		}
	}
	extID = strings.TrimSpace(extID)
	if extID != "" {
		// The hosting extension, so a client lists this connector once under it (a tools-only extension's connector
		// often has an id of its own, such as an extension "example-phone" hosting connector "examplephone").
		info.ExtensionID = wireids.ExtensionID(extID)
		var ext *extension.Extension
		if h.extensions != nil && h.extensions.reg != nil {
			ext = h.extensions.reg.Snapshot(extID)
		}
		if ext != nil {
			extSource = ext.Record.Source
		}
		if extSource == extension.SourceHubJSON {
			info.ConfigSource = connector.ConfigSourceHubConfig
		} else {
			info.ConfigSource = connector.ConfigSourceExtension
		}
		if info.ID == imessagewire.ID && h.trustedIMessageReader(ext) {
			// The embedded program has no machines.read grant. Resolve its
			// selected Mac locally just as the owner routes do.
			if p := h.imessageProvider.Load(); p != nil && info.Account == p.machineID {
				info.Account = p.name
			}
			info.AuthMode = connector.AuthModeNone
			return
		}
		hasManifestAuth := ext != nil && ext.Full != nil && ext.Full.Auth != nil
		hasLogin := slices.Contains(info.Capabilities, string(connector.CapLogin))
		if hasManifestAuth || hasLogin || strings.TrimSpace(info.Account) != "" || info.Status == connector.StateNotSignedIn {
			info.AuthMode = connector.AuthModeAccount
		} else {
			info.AuthMode = connector.AuthModeNone
		}
		return
	}

	info.ConfigSource = connector.ConfigSourceHubConfig
	info.AuthMode = connector.AuthModeAccount
}
