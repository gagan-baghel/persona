// Package guestdm is the domain-neutral port between the extension manager root
// and the private one-to-one visitor-DM guest component.
//
// The root extmgr package depends only on these interfaces and constants; the
// concrete policy and state live in the extmgr/larkxdm component, which implements
// Service and is wired at the composition root (server/internal/assistant/main.go).
// Keeping the port here lets the manager stay free of any one business module's
// glue while the business component keeps its own semantics.
//
//persona:layer library
package guestdm

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Channel is the visitor-DM channel contribution id.
const Channel = "larkx"

// WorkspaceProviderID is the private read-only adapter extension id.
const WorkspaceProviderID = "guest-workspace"

// WorkspaceProviderTool is the MCP tool the read-only adapter exposes.
const WorkspaceProviderTool = "guestworkspace_query"

// ErrWorkspaceUnavailable reports that a workspace read cannot be authorized
// or executed against the live grant revision.
var ErrWorkspaceUnavailable = errors.New("workspace access is unavailable")

// Host is the manager surface the visitor-DM admission and hand-over path needs.
type Host interface {
	ConfigRaw() json.RawMessage
	Audit(action, reason string, fields map[string]any)
	CallAssistant(ctx context.Context, turn assistantwire.LarkxDMGuestTurn) error
}

// WorkspaceHost is the manager surface the workspace read/send path needs. The
// root package implements it with its registry, MCP caller and channel sender.
type WorkspaceHost interface {
	Host
	WorkspaceConfigRaw() json.RawMessage
	WorkspaceRevision(ctx context.Context) (revision string, ok bool)
	InvokeWorkspaceRead(ctx context.Context, profile, tool string, q assistantwire.LarkxWorkspaceQuery) (string, error)
	SendWorkspaceAnswer(ctx context.Context, chatID, requestID, text string) error
	NotifyWorkspaceRevoked(ctx context.Context)
}

// Service is the visitor-DM component surface the manager root calls. The
// concrete implementation is extmgr/larkxdm.Service.
type Service interface {
	Receive(ctx context.Context, h Host, raw json.RawMessage) (bool, error)
	WorkspaceCall(ctx context.Context, h WorkspaceHost, req assistantwire.LarkxWorkspaceRequest) (assistantwire.LarkxWorkspaceResponse, error)
	CancelWorkspace(id string)
}

// HasGuestMarker selects the separate visitor path before ordinary owner
// receive can reject or accept a message.
func HasGuestMarker(raw json.RawMessage) bool {
	var in struct {
		Message struct {
			Guest json.RawMessage `json:"guest"`
		} `json:"message"`
	}
	return json.Unmarshal(raw, &in) == nil && len(in.Message.Guest) > 0 && string(in.Message.Guest) != "null"
}

// Audit forwards assistant metadata with the fixed visitor-DM prefix. No
// question or draft content is accepted.
func Audit(h Host, a assistantwire.LarkxDMGuestAudit) {
	if a.Action == "" || len(a.Action) > 40 {
		return
	}
	h.Audit(a.Action, a.Reason, map[string]any{"chat_id": a.ChatID, "sender_id": a.SenderID,
		"request_id": a.Request, "session_id": a.Session})
}

// NopService is the fail-closed default for managers assembled without the
// visitor-DM component (tests, non-built-in relayed managers).
type NopService struct{}

func (NopService) Receive(context.Context, Host, json.RawMessage) (bool, error) {
	return false, nil
}

func (NopService) WorkspaceCall(context.Context, WorkspaceHost, assistantwire.LarkxWorkspaceRequest) (assistantwire.LarkxWorkspaceResponse, error) {
	return assistantwire.LarkxWorkspaceResponse{}, ErrWorkspaceUnavailable
}

func (NopService) CancelWorkspace(string) {}
