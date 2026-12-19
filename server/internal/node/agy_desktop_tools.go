package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// desktopAllowedTools is the narrow Phase 1 allowlist of Persona tools open to Antigravity Desktop-opened
// conversations. Enforced unconditionally server-side in node on mcp.tools, mcp.call, cli.call, and runtime RPCs.
var desktopAllowedTools = []string{
	assistantwire.ArtifactToolName,
}

var (
	desktopVerifyTimeout  = 3 * time.Second
	desktopResolveTimeout = 4 * time.Second
	desktopOwnWaitTimeout = 500 * time.Millisecond
	desktopPublishTimeout = 2 * time.Second
)

func isDesktopAllowedTool(name string) bool {
	return slices.Contains(desktopAllowedTools, compat.MCPToolIdentity(name))
}

func desktopDisallowedToolMsg(tool string) string {
	return fmt.Sprintf(
		"%s is not available in Antigravity Desktop conversations (allowed tools: %s). Use Persona Assistant or a Persona-managed Agent session for this tool.",
		tool, strings.Join(desktopAllowedTools, ", "),
	)
}

func desktopCompanionOfflineMsg(tool string) string {
	return fmt.Sprintf(
		"%s is unavailable in Antigravity Desktop: the Antigravity Desktop companion is not connected to the Persona node on this computer. Check that Persona Link / persona-node is running.",
		tool,
	)
}

func desktopSessionUnavailableMsg(tool string) string {
	return fmt.Sprintf(
		"%s is unavailable: this Antigravity Desktop conversation is no longer active or could not be uniquely identified. Continue the conversation in Antigravity Desktop and try again.",
		tool,
	)
}

func webPublishVerifiedSessionRequiredMsg() string {
	return assistantwire.ArtifactToolName + " requires a verified local Persona session: run it from Persona Assistant, a Persona-managed Agent session, or an active Antigravity Desktop conversation with Persona Link / persona-node running on this computer."
}

// filterDesktopMCPTools enforces the Desktop tool allowlist and clears folding/deferred loading so allowed
// Desktop tools are advertised directly without meta-tool folding.
func filterDesktopMCPTools(res *assistantwire.MCPToolsReply) {
	if res == nil {
		return
	}
	res.Folding = false
	if res.Tools == nil {
		return
	}
	kept := make([]proto.Tool, 0, len(res.Tools))
	for _, t := range res.Tools {
		if !isDesktopAllowedTool(t.Name) {
			continue
		}
		t.DeferLoading = false
		kept = append(kept, t)
	}
	res.Tools = kept
}

// canonicalJSONSHA256 hashes JSON arguments after canonicalizing object key order without HTML escaping,
// matching integrations/antigravity/lib/desktop.js's sha256CanonicalArgs byte-for-byte.
func canonicalJSONSHA256(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	var v any
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		v = map[string]any{}
	} else {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			return ""
		}
		if v == nil {
			v = map[string]any{}
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	sum := sha256.Sum256(bytes.TrimRight(buf.Bytes(), "\n"))
	return hex.EncodeToString(sum[:])
}

// detectAgyDesktopLineage reports whether process lineage line descends from an Antigravity Desktop host process.
// When isDesktop is true and conn is nil, a verified live Desktop host PID was found in line but no local
// antigravity-desktop companion is currently connected to vouch for conversations.
func (n *Node) detectAgyDesktopLineage(line []int) (conn *runtimeConn, runtimeIdx int, isDesktop bool) {
	if n == nil || len(line) < 2 {
		return nil, -1, false
	}
	if n.runtimes != nil {
		if h, idx := n.runtimes.localIn(line); h != nil && idx > 0 {
			if h.isAgyDesktopRuntime() {
				return h, idx, true
			}
			return nil, -1, false
		}
	}
	hosts := n.agyDesktopHostPIDs()
	if len(hosts) == 0 {
		return nil, -1, false
	}
	bestIdx := -1
	for _, hp := range hosts {
		if hp <= 1 {
			continue
		}
		if idx := slices.Index(line, hp); idx > 0 && (bestIdx < 0 || idx < bestIdx) {
			bestIdx = idx
		}
	}
	if bestIdx < 0 {
		return nil, -1, false
	}
	if n.runtimes != nil {
		if h, idx := n.runtimes.localAgyDesktopIn(line, hosts); h != nil && idx > 0 {
			return h, idx, true
		}
	}
	return nil, bestIdx, true
}

type desktopCallAuth struct {
	isDesktop  bool
	sessionID  string
	tier       string
	reason     string
	refusalMsg string
}

func (n *Node) logDesktopToolDecision(sessionID, tool, transport, tier, outcome string) {
	if n == nil {
		return
	}
	n.logf("agy desktop tool: session=%s tool=%s transport=%s tier=%s outcome=%s",
		short(sessionID), tool, transport, tier, outcome)
}

func (n *Node) canonicalDesktopSessionCandidate(h *runtimeConn, rawOrID string) string {
	rawOrID = strings.TrimSpace(rawOrID)
	if rawOrID == "" {
		return ""
	}
	if uuidRe.MatchString(rawOrID) {
		lower := strings.ToLower(rawOrID)
		if n.runtimes != nil {
			if live := n.runtimes.uniqueLiveSessionWithSuffix(h, "-"+lower); live != "" {
				return live
			}
		}
		return agyDesktopPrefix + lower
	}
	if raw, ok := strings.CutPrefix(rawOrID, agyDesktopPrefix); ok && uuidRe.MatchString(raw) {
		return agyDesktopPrefix + strings.ToLower(raw)
	}
	if runtimeSessionID(rawOrID) {
		return rawOrID
	}
	return ""
}

func (n *Node) waitForDesktopLiveOwnership(ctx context.Context, h *runtimeConn, sessionID string) bool {
	if n == nil || n.runtimes == nil || h == nil || sessionID == "" {
		return false
	}
	if n.runtimes.ownsLive(h, sessionID) {
		return true
	}
	deadline := time.Now().Add(desktopOwnWaitTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return n.runtimes.ownsLive(h, sessionID)
		case <-time.After(5 * time.Millisecond):
		}
		if n.runtimes.ownsLive(h, sessionID) {
			return true
		}
	}
	return n.runtimes.ownsLive(h, sessionID)
}

func (n *Node) syncDesktopPublishedSessions(ctx context.Context) {
	if n == nil || n.peer == nil {
		return
	}
	done := n.publishSessionsSoon()
	timer := time.NewTimer(desktopPublishTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (n *Node) verifyDesktopSessionLive(ctx context.Context, h *runtimeConn, sessionID string) (string, bool) {
	if n == nil || n.runtimes == nil || h == nil || sessionID == "" {
		return "", false
	}
	wasOwned := n.runtimes.ownsLive(h, sessionID)
	if !h.supportsVerifySession() || h.peer == nil {
		return sessionID, wasOwned
	}
	callCtx, cancel := context.WithTimeout(ctx, desktopVerifyTimeout)
	defer cancel()
	var reply struct {
		Active    bool   `json:"active"`
		SessionID string `json:"session_id"`
	}
	if err := h.peer.Call(callCtx, "session.verify", map[string]any{"session_id": sessionID}, &reply); err != nil {
		return "", false
	}
	if !reply.Active {
		return "", false
	}
	resolved := strings.TrimSpace(reply.SessionID)
	if resolved == "" {
		resolved = sessionID
	}
	if !n.waitForDesktopLiveOwnership(ctx, h, resolved) {
		return "", false
	}
	if !wasOwned {
		n.syncDesktopPublishedSessions(ctx)
	}
	return resolved, true
}

func (n *Node) resolveDesktopCall(ctx context.Context, h *runtimeConn, kind, toolName string, args json.RawMessage) (string, bool) {
	if n == nil || n.runtimes == nil || h == nil || h.peer == nil || !h.supportsResolveCall() {
		return "", false
	}
	params := map[string]any{
		"kind":      kind,
		"tool_name": toolName,
	}
	if kind == "mcp" {
		if digest := canonicalJSONSHA256(args); digest != "" {
			params["args_sha256"] = digest
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, desktopResolveTimeout)
	defer cancel()
	var reply struct {
		SessionID string `json:"session_id"`
		Matches   int    `json:"matches"`
	}
	if err := h.peer.Call(callCtx, "session.resolve_call", params, &reply); err != nil {
		return "", false
	}
	sid := strings.TrimSpace(reply.SessionID)
	if reply.Matches != 1 || sid == "" {
		return "", false
	}
	wasOwned := n.runtimes.ownsLive(h, sid)
	if !n.waitForDesktopLiveOwnership(ctx, h, sid) {
		return "", false
	}
	if !wasOwned {
		n.syncDesktopPublishedSessions(ctx)
	}
	return sid, true
}

// authorizeDesktopCaller checks whether process lineage line belongs to an Antigravity Desktop conversation
// and, if so, enforces the Desktop allowlist and resolves a verified live session fail-closed.
func (n *Node) authorizeDesktopCaller(ctx context.Context, line []int, req sockRequest, claimed, transport string) desktopCallAuth {
	h, runtimeIdx, isDesktop := n.detectAgyDesktopLineage(line)
	if !isDesktop {
		return desktopCallAuth{}
	}
	tool := compat.MCPToolIdentity(req.Name)
	if tool != "" && !isDesktopAllowedTool(tool) {
		n.logDesktopToolDecision("", tool, transport, "", "tool_not_allowed")
		return desktopCallAuth{
			isDesktop:  true,
			reason:     "tool_not_allowed",
			refusalMsg: desktopDisallowedToolMsg(tool),
		}
	}
	if h == nil {
		n.logDesktopToolDecision("", tool, transport, "", "companion_offline")
		return desktopCallAuth{
			isDesktop:  true,
			reason:     "companion_offline",
			refusalMsg: desktopCompanionOfflineMsg(tool),
		}
	}

	sawAnyEnv := false
	envRaw := ""
	envSID := ""
	for i := runtimeIdx - 1; i >= 0; i-- {
		env := paneEnvOfPID(line[i])
		if len(env) == 0 {
			continue
		}
		sawAnyEnv = true
		if raw := strings.TrimSpace(env[agyConversationEnv]); raw != "" {
			envRaw = raw
			break
		}
		if sid := runtimeEnvSessionID(env); sid != "" {
			envSID = sid
			break
		}
	}

	candidate := ""
	tier := ""
	resolvedViaCall := false

	fail := func(reason string) desktopCallAuth {
		n.logDesktopToolDecision(candidate, tool, transport, tier, reason)
		return desktopCallAuth{
			isDesktop:  true,
			tier:       tier,
			reason:     reason,
			refusalMsg: desktopSessionUnavailableMsg(tool),
		}
	}

	if runtimeIdx == 1 && transport == "mcp" {
		if envRaw != "" {
			candidate = n.canonicalDesktopSessionCandidate(h, envRaw)
			tier = "mcp_env"
		} else if envSID != "" {
			candidate = n.canonicalDesktopSessionCandidate(h, envSID)
			tier = "mcp_env"
		}
		if meta := strings.TrimSpace(req.MCPConversationID); meta != "" {
			metaID := n.canonicalDesktopSessionCandidate(h, meta)
			if metaID == "" {
				return fail("session_inactive_or_ambiguous")
			}
			if candidate != "" && candidate != metaID {
				return fail("cross_session_spoof")
			}
			if candidate == "" {
				candidate = metaID
				tier = "mcp_meta"
			}
		} else if candidate == "" && h.supportsResolveCall() {
			tier = "mcp_resolve_call"
			if sid, ok := n.resolveDesktopCall(ctx, h, "mcp", tool, req.Args); ok {
				candidate = sid
				resolvedViaCall = true
			}
		}
	} else {
		if envRaw != "" {
			candidate = n.canonicalDesktopSessionCandidate(h, envRaw)
			tier = "cli_env"
		} else if envSID != "" {
			candidate = n.canonicalDesktopSessionCandidate(h, envSID)
			tier = "cli_env"
		}
		if meta := strings.TrimSpace(req.MCPConversationID); meta != "" {
			if candidate == "" {
				return fail("cross_session_spoof")
			}
			if metaID := n.canonicalDesktopSessionCandidate(h, meta); metaID != candidate {
				return fail("cross_session_spoof")
			}
		} else if candidate == "" && !sawAnyEnv && h.supportsResolveCall() {
			tier = "cli_resolve_call"
			if sid, ok := n.resolveDesktopCall(ctx, h, "cli", tool, nil); ok {
				candidate = sid
				resolvedViaCall = true
			}
		}
	}

	if candidate == "" {
		return fail("session_inactive_or_ambiguous")
	}
	if claimed != "" && claimed != candidate {
		return fail("cross_session_spoof")
	}
	if n.isAssistantSession(candidate) || n.runtimeAssistant(candidate) {
		return fail("session_inactive_or_ambiguous")
	}

	if !resolvedViaCall {
		verified, ok := n.verifyDesktopSessionLive(ctx, h, candidate)
		if !ok {
			return fail("session_inactive_or_ambiguous")
		}
		candidate = verified
		if claimed != "" && claimed != candidate {
			return fail("cross_session_spoof")
		}
	} else if !n.runtimes.ownsLive(h, candidate) {
		return fail("session_inactive_or_ambiguous")
	}

	n.logDesktopToolDecision(candidate, tool, transport, tier, "allowed")
	return desktopCallAuth{
		isDesktop: true,
		sessionID: candidate,
		tier:      tier,
		reason:    "allowed",
	}
}
