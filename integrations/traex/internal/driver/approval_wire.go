package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/nwverse/persona/integrations/codex-sdk-go/appserver"
)

// interactionCreateMethod is the runtime->node request the protocol defines
// for a runtime to ask the owner for a permission/question decision and block
// until it is answered (docs/protocol/protocol.md "interaction.create"). The
// server module owns the authoritative Interaction/Resolution shapes; this
// standalone plugin mirrors only the fields it needs to present a command
// permission card and interpret the answer.
const interactionCreateMethod = "interaction.create"

// wireInteraction is the minimal permission Interaction the plugin presents.
// Field tags mirror server/internal/proto.Interaction; unknown node fields are
// ignored on decode.
type wireInteraction struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	SessionID string          `json:"session_id"`
	Cwd       string          `json:"cwd,omitempty"`
	ToolName  string          `json:"tool_name,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Summary   string          `json:"summary,omitempty"`
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
}

type interactionCreateParams struct {
	Interaction    wireInteraction `json:"interaction"`
	TimeoutSeconds int             `json:"timeout_seconds,omitempty"`
}

// wireResolution mirrors the decision fields of server/internal/proto.Resolution.
type wireResolution struct {
	Allow          *bool           `json:"allow,omitempty"`
	Approve        *bool           `json:"approve,omitempty"`
	Always         bool            `json:"always,omitempty"`
	AlwaysAllow    json.RawMessage `json:"always_allow,omitempty"`
	Cancel         bool            `json:"cancel,omitempty"`
	Dismiss        bool            `json:"dismiss,omitempty"`
	Action         string          `json:"action,omitempty"`
	Message        string          `json:"message,omitempty"`
	Feedback       string          `json:"feedback,omitempty"`
	ReceiptMessage string          `json:"receipt_message,omitempty"`
	Reason         string          `json:"reason,omitempty"`
}

// UseNodeApproval installs the socket-mediated approver that forwards every
// app-server approval request to the node via interaction.create. It is the
// production wiring for the standalone binary; in-process tests inject their
// own Approver. It is safe to call before Start.
func (d *Driver) UseNodeApproval() {
	d.SetApprover(d.nodeApprover)
}

// nodeApprover asks the connected node/owner for a decision. A transport or
// protocol failure returns an error so handleApproval fails closed (explicit
// decline) rather than ever auto-allowing.
func (d *Driver) nodeApprover(ctx context.Context, threadID string, req *appserver.ApprovalRequest) (ApprovalDecision, string, error) {
	if req == nil {
		return DecisionDecline, "", fmt.Errorf("empty approval request")
	}
	nodeSID := d.identity.ResolveNodeID(threadID)
	// Publish the current session snapshot before interaction.create so the
	// node's runtime inventory owns nodeSID even during a fresh session's
	// first turn before handleStart's trailing push or the periodic poll tick.
	_ = d.PushSnapshot(ctx)
	toolInput := approvalToolInput(req)
	ix := wireInteraction{
		ID:        approvalInteractionID(req),
		Kind:      "permission",
		SessionID: nodeSID,
		Cwd:       req.Cwd,
		ToolName:  approvalToolName(req),
		ToolUseID: req.ItemID,
		Summary:   approvalSummary(req),
		ToolInput: toolInput,
	}
	var res wireResolution
	if err := d.rt.Call(ctx, interactionCreateMethod, interactionCreateParams{
		Interaction:    ix,
		TimeoutSeconds: 300,
	}, &res); err != nil {
		return DecisionDecline, "", err
	}
	return mapResolution(res)
}

// mapResolution translates the owner's Resolution into the driver's closed
// decision set. Cancel is distinct from a denial: it answers the app-server
// with its cancel decision. A dismiss/empty outcome is a decline (the owner
// handed it back / expired); nothing here defaults to allow.
func mapResolution(res wireResolution) (ApprovalDecision, string, error) {
	reason := resolutionReason(res)
	switch {
	case res.Cancel:
		return DecisionCancel, reason, nil
	case res.Dismiss:
		return DecisionDecline, reason, nil
	case res.Allow != nil:
		if *res.Allow {
			if res.Always || hasAlwaysAllow(res.AlwaysAllow) {
				return DecisionAcceptSession, reason, nil
			}
			return DecisionAccept, reason, nil
		}
		return DecisionDecline, reason, nil
	case res.Approve != nil:
		if *res.Approve {
			if res.Always || hasAlwaysAllow(res.AlwaysAllow) {
				return DecisionAcceptSession, reason, nil
			}
			return DecisionAccept, reason, nil
		}
		return DecisionDecline, reason, nil
	case strings.EqualFold(strings.TrimSpace(res.Action), "cancel"):
		return DecisionCancel, reason, nil
	default:
		// No decision field: fail closed rather than guessing.
		return DecisionDecline, reason, fmt.Errorf("interaction returned no decision")
	}
}

func resolutionReason(res wireResolution) string {
	for _, s := range []string{res.Message, res.Feedback, res.ReceiptMessage, res.Reason} {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func hasAlwaysAllow(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", "null", "false", `""`, "{}":
		return false
	default:
		return true
	}
}

func approvalInteractionID(req *appserver.ApprovalRequest) string {
	if id := strings.TrimSpace(req.ApprovalID); id != "" {
		return id
	}
	parts := []string{"traex"}
	if req.TurnID != "" {
		parts = append(parts, req.TurnID)
	}
	if req.ItemID != "" {
		parts = append(parts, req.ItemID)
	}
	return strings.Join(parts, "-")
}

func approvalToolName(req *appserver.ApprovalRequest) string {
	if req.Kind != "" {
		return req.Kind
	}
	if req.ServerName != "" {
		return req.ServerName
	}
	if len(req.FileChanges) > 0 || req.GrantRoot != "" {
		return "Edit"
	}
	if rawPerm := strings.TrimSpace(string(req.Permissions)); rawPerm != "" && rawPerm != "null" {
		return "permissions"
	}
	return "command"
}

func approvalSummary(req *appserver.ApprovalRequest) string {
	base := ""
	if cmd, ok := req.CommandString(); ok && cmd != "" {
		base = cmd
	} else if argv, ok := req.CommandArgv(); ok && len(argv) > 0 {
		base = strings.Join(argv, " ")
	} else if len(req.FileChanges) > 0 || req.GrantRoot != "" {
		if paths := sortedFileChangePaths(req); len(paths) > 0 {
			base = strings.Join(paths, "\n")
		} else {
			base = req.GrantRoot
		}
	} else if rawPerm := strings.TrimSpace(string(req.Permissions)); rawPerm != "" && rawPerm != "null" {
		base = rawPerm
	} else if req.Message != "" {
		base = req.Message
	}
	reason := strings.TrimSpace(req.Reason)
	switch {
	case base != "" && reason != "":
		return base + "\n\n" + reason
	case base != "":
		return base
	case reason != "":
		return reason
	default:
		return "TRAE command approval"
	}
}

// approvalToolInput preserves the action payload so the node card can render
// command, file-change, and permission approval requests accurately.
func approvalToolInput(req *appserver.ApprovalRequest) json.RawMessage {
	if rawCmd := strings.TrimSpace(string(req.Command)); rawCmd != "" && rawCmd != "null" {
		raw, err := json.Marshal(struct {
			Command json.RawMessage `json:"command"`
		}{Command: req.Command})
		if err != nil {
			return nil
		}
		return raw
	}
	if len(req.FileChanges) > 0 || req.GrantRoot != "" {
		paths := sortedFileChangePaths(req)
		payload := map[string]any{}
		if len(paths) > 0 {
			payload["paths"] = paths
			payload["file_path"] = paths[0]
		} else if req.GrantRoot != "" {
			payload["file_path"] = req.GrantRoot
		}
		if req.GrantRoot != "" {
			payload["grant_root"] = req.GrantRoot
		}
		if len(req.FileChanges) > 0 {
			payload["file_changes"] = req.FileChanges
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil
		}
		return raw
	}
	if rawPerm := strings.TrimSpace(string(req.Permissions)); rawPerm != "" && rawPerm != "null" {
		return json.RawMessage(rawPerm)
	}
	return nil
}

func sortedFileChangePaths(req *appserver.ApprovalRequest) []string {
	if len(req.FileChanges) == 0 {
		return nil
	}
	paths := make([]string, 0, len(req.FileChanges))
	for p := range req.FileChanges {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}
