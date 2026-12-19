package larkxdm

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extmgr/guestdm"
	"github.com/nwverse/persona/server/internal/guestworkspace"
)

const (
	// WorkspaceProviderID is the private read-only adapter extension id.
	WorkspaceProviderID = guestdm.WorkspaceProviderID
	// WorkspaceProviderTool is the MCP tool the adapter exposes.
	WorkspaceProviderTool = guestdm.WorkspaceProviderTool
)

// workspaceGrant is one exact sender+chat authorization to a read-only profile.
type workspaceGrant struct {
	Sender     string `json:"sender_id"`
	Chat       string `json:"chat_id"`
	Profile    string `json:"profile"`
	AutoSend   bool   `json:"auto_send"`
	CodeSearch bool   `json:"code_search"`
	CodeRead   bool   `json:"code_read"`
	LogRead    bool   `json:"log_read"`
	RDSRead    bool   `json:"rds_read"`
	HiveRead   bool   `json:"hive_read"`
	DoradoRead bool   `json:"dorado_read"`
}

// Tools returns the granted read-only workspace tool names in canonical order.
func (g workspaceGrant) tools() []string {
	var names []string
	for _, tool := range []struct {
		name    string
		enabled bool
	}{
		{guestworkspace.CodeSearch, g.CodeSearch},
		{guestworkspace.CodeRead, g.CodeRead},
		{guestworkspace.LogRead, g.LogRead},
		{guestworkspace.RDSRead, g.RDSRead},
		{guestworkspace.HiveRead, g.HiveRead},
		{guestworkspace.DoradoRead, g.DoradoRead},
	} {
		if tool.enabled {
			names = append(names, tool.name)
		}
	}
	return names
}

// WorkspaceHost is the manager surface the workspace read/send path needs. It
// aliases the neutral guestdm port; the root package implements it with its
// registry, MCP caller and channel sender.
type WorkspaceHost = guestdm.WorkspaceHost

// ErrWorkspaceUnavailable aliases the neutral port's sentinel.
var ErrWorkspaceUnavailable = guestdm.ErrWorkspaceUnavailable

// withWorkspaceContext registers an in-flight operation so a provider/grant change cancels it.
func (s *Service) withWorkspaceContext(ctx context.Context) (context.Context, func()) {
	s.init()
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if s.workspace == nil {
		s.workspace = map[context.Context]context.CancelFunc{}
	}
	s.workspace[ctx] = cancel
	s.mu.Unlock()
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.workspace, ctx)
		s.mu.Unlock()
	}
}

// CancelWorkspace cancels registered operations for the channel or the workspace provider.
func (s *Service) CancelWorkspace(id string) {
	if id != Channel && id != WorkspaceProviderID {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cancel := range s.workspace {
		cancel()
	}
}

// applyWorkspaceConfig reads the workspace grant block from the same extension config. The legacy backend switch is
// intentionally ignored: research always runs in the native guest session.
func applyWorkspaceConfig(c *config, raw json.RawMessage) {
	var saved struct {
		Enabled bool             `json:"guest_dm_workspace_enabled"`
		Grants  []workspaceGrant `json:"guest_dm_workspace_grants"`
		Backend string           `json:"guest_dm_workspace_backend"`
	}
	if json.Unmarshal(raw, &saved) == nil {
		c.workspaceEnabled = saved.Enabled
		c.workspaceGrants = saved.Grants
	}
}

func (c config) workspaceGrant(sender, chat string) (workspaceGrant, bool) {
	if !c.enabled || !c.workspaceEnabled || c.mode == modeOff ||
		!c.senders[sender] || (len(c.chats) > 0 && !c.chats[chat]) || chat == "" {
		return workspaceGrant{}, false
	}
	var found workspaceGrant
	for _, grant := range c.workspaceGrants {
		if grant.Sender != sender || grant.Chat != chat {
			continue
		}
		if found.Profile != "" || !guestworkspace.Alias(grant.Profile) || len(grant.tools()) == 0 {
			return workspaceGrant{}, false
		}
		found = grant
	}
	return found, found.Profile != ""
}

// workspaceAuthorized resolves the live grant, provider revision and request binding.
// WorkspaceBinding resolves the live grant and provider revision for a new visitor request before any revision is
// known. It returns the revision, granted tools and auto-send flag when an exact pair is authorized.
func (s *Service) WorkspaceBinding(ctx context.Context, h WorkspaceHost, sender, chat, requestID string) (revision string, tools []string, autoSend bool, ok bool) {
	cfg := parseConfig(h.ConfigRaw())
	applyWorkspaceConfig(&cfg, h.WorkspaceConfigRaw())
	grant, granted := cfg.workspaceGrant(sender, chat)
	if !granted || requestID == "" {
		return "", nil, false, false
	}
	revision, providerOK := h.WorkspaceRevision(ctx)
	if !providerOK || revision == "" {
		return "", nil, false, false
	}
	return revision, grant.tools(), grant.AutoSend, true
}

func (s *Service) workspaceAuthorized(ctx context.Context, h WorkspaceHost, req assistantwire.LarkxWorkspaceRequest) (config, workspaceGrant, string, bool) {
	cfg := parseConfig(h.ConfigRaw())
	// Grants live in the private guest-workspace provider config, separate from the larkx channel admission config.
	applyWorkspaceConfig(&cfg, h.WorkspaceConfigRaw())
	grant, ok := cfg.workspaceGrant(string(req.SenderID), string(req.ChatID))
	if !ok || req.Revision == "" || req.RequestID == "" {
		return cfg, grant, "", false
	}
	revision, providerOK := h.WorkspaceRevision(ctx)
	if !providerOK || revision == "" {
		return cfg, grant, "", false
	}
	return cfg, grant, revision, revision == req.Revision
}

func workspaceReadDuration(tool string) time.Duration {
	switch tool {
	case guestworkspace.CodeSearch, guestworkspace.CodeRead:
		return 5 * time.Second
	case guestworkspace.RDSRead:
		return 8 * time.Second
	case guestworkspace.LogRead:
		return 12 * time.Second
	default:
		return 10 * time.Second
	}
}

// WorkspaceCall handles check/send/auto_send/read actions from the assistant's native guest MCP tool.
func (s *Service) WorkspaceCall(ctx context.Context, h WorkspaceHost, req assistantwire.LarkxWorkspaceRequest) (assistantwire.LarkxWorkspaceResponse, error) {
	out := assistantwire.LarkxWorkspaceResponse{}
	_, grant, _, ok := s.workspaceAuthorized(ctx, h, req)
	if !ok {
		return out, ErrWorkspaceUnavailable
	}
	if req.Action != "check" {
		var end func()
		ctx, end = s.withWorkspaceContext(ctx)
		defer end()
		_, _, _, ok = s.workspaceAuthorized(ctx, h, req)
		if !ok || ctx.Err() != nil {
			return out, ErrWorkspaceUnavailable
		}
	}
	switch req.Action {
	case "check":
		return out, nil
	case "send", "auto_send":
		cfg := parseConfig(h.ConfigRaw())
		if cfg.mode != modeAuto && cfg.mode != modeConfirm {
			return out, ErrWorkspaceUnavailable
		}
		if req.Action == "auto_send" && !grant.AutoSend {
			return out, ErrWorkspaceUnavailable
		}
		if strings.TrimSpace(req.Text) == "" || len(req.Text) > 12000 || guestworkspace.Restricted(req.Text) {
			return out, errors.New("workspace answer did not pass review")
		}
		if ctx.Err() != nil {
			return out, ErrWorkspaceUnavailable
		}
		if err := h.SendWorkspaceAnswer(ctx, string(req.ChatID), string(req.RequestID), req.Text); err != nil {
			return out, err
		}
		return out, nil
	case "read":
		if !slices.Contains(grant.tools(), req.Tool) {
			h.Audit("workspace_read", "tool_not_granted", map[string]any{
				"request_id": req.RequestID, "tool": req.Tool, "profile": grant.Profile,
			})
			return out, ErrWorkspaceUnavailable
		}
		q, err := guestworkspace.Parse(req.Tool, req.Args)
		reason := classifyParseError(err, q, req)
		if err != nil || q.RequestID != req.RequestID {
			h.Audit("workspace_read", reason, map[string]any{
				"request_id": req.RequestID, "tool": req.Tool, "profile": grant.Profile,
			})
			return out, ErrWorkspaceUnavailable
		}
		q.RequestID = ""
		readCtx, cancel := context.WithTimeout(ctx, workspaceReadDuration(req.Tool))
		defer cancel()
		start := time.Now()
		content, callErr := h.InvokeWorkspaceRead(readCtx, grant.Profile, req.Tool, q)
		status := "ok"
		if callErr != nil {
			status = "provider_refused"
		}
		if _, _, _, stillAuthorized := s.workspaceAuthorized(ctx, h, req); !stillAuthorized || readCtx.Err() != nil {
			status = "expired_or_revoked"
		}
		h.Audit("workspace_read", status, map[string]any{
			"request_id": req.RequestID, "tool": req.Tool, "resource": q.Resource,
			"profile": grant.Profile, "status": status, "bytes": len(content),
			"elapsed_ms": time.Since(start).Milliseconds(),
		})
		if status != "ok" || callErr != nil {
			return out, ErrWorkspaceUnavailable
		}
		out.Text = content
		return out, nil
	default:
		return out, ErrWorkspaceUnavailable
	}
}

// classifyParseError maps a Parse failure to a stable audit reason.
func classifyParseError(err error, q assistantwire.LarkxWorkspaceQuery, req assistantwire.LarkxWorkspaceRequest) string {
	if err == nil {
		return "parse_request_mismatch"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "window must be at most"):
		return "window_too_wide"
	case strings.Contains(msg, "path is outside"):
		return "path_out_of_scope"
	case strings.Contains(msg, "line range"):
		return "invalid_line_range"
	case strings.Contains(msg, "keyword"):
		return "invalid_keyword"
	case strings.Contains(msg, "template key"):
		return "invalid_template_key"
	case strings.Contains(msg, "parameter is not allowed"), strings.Contains(msg, "missing workspace"):
		return "invalid_parameters"
	case strings.Contains(msg, "tool is not allowed"):
		return "tool_not_allowed"
	default:
		return "parse_invalid"
	}
}
