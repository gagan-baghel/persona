package larkxdm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/guestworkspace"
	"github.com/nwverse/persona/server/internal/proto"
)

// MaxConsecutiveWorkspaceFailures opens the circuit after this many failed reads in one request. The model then
// cannot keep burning the per-request call budget on a broken provider or malformed repeated calls.
const MaxConsecutiveWorkspaceFailures = 3

// WorkspaceHost is the root surface needed by the native workspace research path. The base Host covers the reply
// flow; these extra methods are implemented by the root adapter and asserted only when a workspace request runs.
type WorkspaceHost interface {
	Host
	// AppCall performs a hub app/plugin RPC (the workspace provider lives behind AppPlugins).
	AppCall(ctx context.Context, app, method string, params, out any) error
	// StopGuestSession stops the guest node process; true also when the session is already gone.
	StopGuestSession(ctx context.Context, machine, session string) bool
}

func (r *record) workspaceBinding() assistantwire.LarkxWorkspaceBinding {
	return assistantwire.LarkxWorkspaceBinding{
		SenderID: assistantwire.LarkxDMSenderID(r.SenderID), ChatID: assistantwire.LarkxDMRequestChatID(r.ChatID),
		RequestID: assistantwire.LarkxDMRequestID(r.RequestID), Revision: r.WorkspaceRevision,
	}
}

func (s *Service) workspaceHost() (WorkspaceHost, bool) {
	wh, ok := s.host.(WorkspaceHost)
	return wh, ok
}

func (s *Service) workspaceCheck(ctx context.Context, binding assistantwire.LarkxWorkspaceBinding) bool {
	wh, ok := s.workspaceHost()
	if !ok {
		return false
	}
	return wh.AppCall(ctx, assistantwire.AppPlugins, guestworkspace.Method,
		assistantwire.LarkxWorkspaceRequest{LarkxWorkspaceBinding: binding, Action: "check"}, nil) == nil
}

// WorkspaceTools returns the tools a live larkx DM guest may discover: the reply tool, the curated standard
// read-only tier when the turn enabled it, and the granted bounded workspace reads when a revision binding is
// valid. A stale or revoked workspace binding drops only the workspace tools; the read-only tier stays usable.
func (s *Service) WorkspaceTools(ctx context.Context, key, session string) []proto.Tool {
	h := s.host
	b := s.larkxDMBook()
	b.mu.Lock()
	if err := b.load(ctx, h); err != nil {
		b.mu.Unlock()
		return nil
	}
	rec := b.records[key]
	if rec == nil || !h.KnowsSession(ctx, key, rec.SessionID, session) {
		b.mu.Unlock()
		return nil
	}
	binding := rec.workspaceBinding()
	active := rec.State == stateAsked && time.Now().Before(rec.ExpiresAt)
	readOnly := rec.ReadOnly
	b.mu.Unlock()
	out := Tools()
	if readOnly {
		out = append(out, ReadOnlyProtoTools()...)
	}
	if binding.Revision == "" {
		return out
	}
	if !active || !s.workspaceCheck(ctx, binding) {
		return out
	}
	return append(out, guestworkspace.Tools()...)
}

// WorkspaceRead executes one bounded workspace tool for the native guest and enforces budget/circuit/revision.
func (s *Service) WorkspaceRead(ctx context.Context, key, session, name string, args json.RawMessage) proto.ToolResult {
	const unavailable = "workspace read is unavailable for this request"
	const circuitOpen = "workspace read circuit is open after repeated failures; stop calling workspace tools and answer from the evidence you have or say the research is unavailable"
	h := s.host
	wh, ok := s.workspaceHost()
	if !ok {
		return proto.TextResult(unavailable, true)
	}
	b := s.larkxDMBook()
	b.mu.Lock()
	if err := b.load(ctx, h); err != nil {
		b.mu.Unlock()
		return proto.TextResult(unavailable, true)
	}
	rec := b.records[key]
	if rec == nil || rec.WorkspaceRevision == "" || rec.State != stateAsked ||
		!time.Now().Before(rec.ExpiresAt) || !h.KnowsSession(ctx, key, rec.SessionID, session) ||
		rec.Answering || rec.WorkspaceReading || rec.WorkspaceCalls >= guestworkspace.MaxCalls {
		b.mu.Unlock()
		return proto.TextResult(unavailable, true)
	}
	if rec.WorkspaceFailures >= MaxConsecutiveWorkspaceFailures {
		b.mu.Unlock()
		return proto.TextResult(circuitOpen, true)
	}
	binding, expires := rec.workspaceBinding(), rec.ExpiresAt
	rec.WorkspaceCalls++
	if err := b.save(ctx, h); err != nil {
		b.mu.Unlock()
		return proto.TextResult(unavailable, true)
	}
	rec.WorkspaceReading = true
	b.mu.Unlock()
	succeed := false
	defer func() {
		b.mu.Lock()
		rec.WorkspaceReading = false
		if rec != nil && rec.State == stateAsked {
			if succeed {
				rec.WorkspaceFailures = 0
			} else {
				rec.WorkspaceFailures++
			}
			_ = b.save(context.WithoutCancel(ctx), h)
		}
		b.mu.Unlock()
	}()

	query, err := guestworkspace.Parse(name, args)
	if err != nil || query.RequestID != binding.RequestID {
		reason := classifyReadReject(err)
		h.Audit(ctx, "workspace_read", reason, auditTurn(string(binding.RequestID), string(binding.ChatID), string(binding.SenderID)), session)
		return proto.TextResult("workspace tool arguments are outside the allowed scope", true)
	}
	readCtx, cancel := context.WithDeadline(ctx, expires)
	defer cancel()
	var response assistantwire.LarkxWorkspaceResponse
	req := assistantwire.LarkxWorkspaceRequest{LarkxWorkspaceBinding: binding, Action: "read", Tool: name, Args: args}
	if err := wh.AppCall(readCtx, assistantwire.AppPlugins, guestworkspace.Method, req, &response); err != nil ||
		response.Text == "" || len(response.Text) > guestworkspace.MaxResult || guestworkspace.Restricted(response.Text) {
		return proto.TextResult(unavailable, true)
	}
	b.mu.Lock()
	if readCtx.Err() != nil || rec != b.records[key] || rec.State != stateAsked ||
		rec.WorkspaceBytes+len(response.Text) > guestworkspace.MaxTotal {
		b.mu.Unlock()
		return proto.TextResult(unavailable, true)
	}
	rec.WorkspaceBytes += len(response.Text)
	if err := b.save(ctx, h); err != nil {
		b.mu.Unlock()
		return proto.TextResult(unavailable, true)
	}
	b.mu.Unlock()
	succeed = true
	return proto.TextResult(response.Text, false)
}

// classifyReadReject maps a parse failure to a stable audit reason.
func classifyReadReject(err error) string {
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

// RevokeWorkspace stops native guest research whose live revision no longer checks out.
func (s *Service) RevokeWorkspace(ctx context.Context, revoke assistantwire.LarkxWorkspaceRevoke) error {
	h := s.host
	wh, ok := s.workspaceHost()
	if !ok {
		return errors.New("workspace host unavailable")
	}
	b := s.larkxDMBook()
	b.mu.Lock()
	if err := b.load(ctx, h); err != nil {
		b.mu.Unlock()
		return err
	}
	type target struct {
		key, machine, session string
		binding               assistantwire.LarkxWorkspaceBinding
	}
	var targets []target
	for k, rec := range b.records {
		if rec == nil || rec.WorkspaceRevision == "" || rec.State != stateAsked {
			continue
		}
		if revoke.SenderID != "" || revoke.ChatID != "" {
			if k != key(string(revoke.SenderID), string(revoke.ChatID)) {
				continue
			}
		}
		if revoke.Request != "" && rec.RequestID != string(revoke.Request) {
			continue
		}
		targets = append(targets, target{key: k, machine: rec.MachineID, session: rec.SessionID, binding: rec.workspaceBinding()})
	}
	b.mu.Unlock()
	for _, t := range targets {
		if s.workspaceCheck(ctx, t.binding) {
			continue
		}
		b.mu.Lock()
		rec := b.records[t.key]
		if rec != nil && rec.State == stateAsked {
			rec.State, rec.Reason = stateDeclined, "workspace_revoked"
			rec.Question, rec.Draft = "", ""
			_ = b.save(ctx, h)
		}
		b.mu.Unlock()
		if !wh.StopGuestSession(ctx, t.machine, t.session) {
			s.markStopPending(t.key)
		}
	}
	return nil
}

func (s *Service) markStopPending(k string) {
	h := s.host
	b := s.larkxDMBook()
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(context.Background(), h); err != nil {
		return
	}
	if rec := b.records[k]; rec != nil {
		rec.WorkspaceStopPending = true
		_ = b.save(context.Background(), h)
	}
}

// ReconcileWorkspaceStops retries durable revocation stops after restart/reconnect; machine filters to one node.
func (s *Service) ReconcileWorkspaceStops(ctx context.Context, machine string) error {
	h := s.host
	wh, ok := s.workspaceHost()
	if !ok {
		return nil
	}
	b := s.larkxDMBook()
	b.mu.Lock()
	if err := b.load(ctx, h); err != nil {
		b.mu.Unlock()
		return err
	}
	type pendingStop struct{ key, machine, session string }
	var pending []pendingStop
	for k, rec := range b.records {
		if rec == nil || !rec.WorkspaceStopPending || rec.MachineID == "" || rec.SessionID == "" {
			continue
		}
		if machine != "" && rec.MachineID != machine {
			continue
		}
		pending = append(pending, pendingStop{key: k, machine: rec.MachineID, session: rec.SessionID})
	}
	b.mu.Unlock()
	for _, p := range pending {
		if wh.StopGuestSession(ctx, p.machine, p.session) {
			b.mu.Lock()
			if rec := b.records[p.key]; rec != nil {
				rec.WorkspaceStopPending = false
				_ = b.save(ctx, h)
			}
			b.mu.Unlock()
		}
	}
	return nil
}
