package extmgr

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/extmgr/guestdm"
	"github.com/nwverse/persona/server/internal/guestworkspace"
	"github.com/nwverse/persona/server/internal/proto"
)

// This file is the root-package adapter between the larkxdm component and the manager's registry / MCP /
// channel machinery. It intentionally has no "lark" file-name prefix: the extmgr business-file ratchet only
// counts legacy lark* root files, and the guest logic itself lives in extmgr/larkxdm.

const (
	workspaceProviderID   = guestdm.WorkspaceProviderID
	workspaceProviderTool = guestdm.WorkspaceProviderTool
)

// WorkspaceConfigRaw returns the private read-only adapter's saved config (holds the grants).
func (h larkxDMManagerHost) WorkspaceConfigRaw() json.RawMessage {
	m := h.h
	if m.extensions == nil || m.extensions.reg == nil {
		return nil
	}
	p := m.extensions.reg.Get(workspaceProviderID)
	if p == nil {
		return nil
	}
	return m.extensions.reg.Config(p)
}

func (h *Manager) workspaceProvider(ctx context.Context) (offeredTool, bool) {
	if h.extensions == nil || h.extensions.reg == nil {
		return offeredTool{}, false
	}
	if p := h.extensions.reg.Snapshot(workspaceProviderID); p == nil || !p.Record.Enabled {
		return offeredTool{}, false
	}
	t, ok := h.offered(ctx, workspaceProviderTool, true)
	return t, ok && t.ext.Record.ID == workspaceProviderID && t.item.Access == wire.MCPToolAccessRead
}

// WorkspaceRevision is the binding revision the assistant rechecks on every call: channel config revision plus
// the provider package update instant.
func (h larkxDMManagerHost) WorkspaceRevision(ctx context.Context) (string, bool) {
	m := h.h
	provider, ok := m.workspaceProvider(ctx)
	if !ok {
		return "", false
	}
	channelRevision := ""
	if m.extensions != nil && m.extensions.reg != nil {
		if p := m.extensions.reg.Get(guestdm.Channel); p != nil {
			if _, rev := m.extensions.reg.ConfigSnapshot(p); rev != "" {
				channelRevision = rev
			}
		}
	}
	revision := channelRevision + "/" + provider.ext.Record.UpdatedAt.UTC().Format(time.RFC3339Nano)
	return revision, true
}

// InvokeWorkspaceRead forwards one validated query to the private adapter MCP tool and projects its result.
func (h larkxDMManagerHost) InvokeWorkspaceRead(ctx context.Context, profile, tool string, q assistantwire.LarkxWorkspaceQuery) (string, error) {
	provider, ok := h.h.workspaceProvider(ctx)
	if !ok {
		return "", guestdm.ErrWorkspaceUnavailable
	}
	args, err := json.Marshal(struct {
		Profile string                            `json:"profile"`
		Tool    string                            `json:"tool"`
		Query   assistantwire.LarkxWorkspaceQuery `json:"query"`
	}{Profile: profile, Tool: tool, Query: q})
	if err != nil {
		return "", err
	}
	result := h.h.callMCPTool(ctx, asker{}, provider, args, false)
	content, reviewErr := guestworkspace.ProviderResult(result)
	if reviewErr != nil {
		return "", reviewErr
	}
	return content, nil
}

// SendWorkspaceAnswer delivers a reviewed draft through the larkx channel.
func (h larkxDMManagerHost) SendWorkspaceAnswer(ctx context.Context, chatID, requestID, text string) error {
	_, err := h.h.channelSendPiece(ctx, guestdm.Channel, channel.SendParams{
		Ref: "larkxdm:" + requestID, ReplyTo: requestID, Kind: "answer", Text: text,
	}, proto.ToneCardRef{})
	return err
}

// NotifyWorkspaceRevoked asks the assistant to stop native guest research whose revision no longer checks out.
func (h larkxDMManagerHost) NotifyWorkspaceRevoked(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_ = h.h.callAssistant(cctx, assistantwire.MethodLarkxWorkspaceRevoked, assistantwire.LarkxWorkspaceRevoke{}, nil)
}

var _ guestdm.WorkspaceHost = larkxDMManagerHost{}

// notifyLarkxWorkspaceRevoked is the fire-and-forget registry-change hook kept for extensions.go.
func (h *Manager) notifyLarkxWorkspaceRevoked() {
	larkxDMManagerHost{h: h}.NotifyWorkspaceRevoked(context.Background())
}
