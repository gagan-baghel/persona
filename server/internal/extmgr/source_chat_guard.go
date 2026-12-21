package extmgr

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Same-source /agent duplicate-send guard.
//
// A /agent turn's final answer is posted back to the source Feishu chat as the
// owner themselves (in the source topic when there is one). When the same
// conversation then calls larkx_send/larkx_send_dm at that destination, the
// recipient gets the answer twice and the owner gets one more phone approval.
// callConnector refuses those calls before PrepareCall, so no approval card is
// opened and every runtime (Claude Code, Antigravity, Codex) is covered at the
// one convergence point. A missing/unreadable source fails open to the normal
// connector gate.

const (
	sourceGuardToolSend   = "larkx_send"
	sourceGuardToolSendDM = "larkx_send_dm"
)

// sourceGuardRefusalKey is the trilingual model-facing instruction
// (connector-gate.same_source_reply). It is deliberately a direct imperative
// so every runtime complies; the catalog keeps it in zh-Hans/en/ja.
const sourceGuardRefusalKey = "connector-gate.same_source_reply"

// channelAnchorState is the subset of assistant.channelsState the guard reads
// from the shared "channels.state" setting (channelsStateKey in this package).
type channelAnchorState struct {
	ChannelAnchor map[string]channelAnchorEntry `json:"channel_anchor,omitempty"`
}

type channelAnchorEntry struct {
	Contribution string `json:"contribution"`
	ChatID       string `json:"chat_id,omitempty"`
	TopicID      string `json:"topic_id,omitempty"`
}

type sourceChatTarget struct {
	chatID     string
	peerUserID string
}

// sourceChatSendRefusal returns the model-facing refusal when this connector
// send would duplicate the current /agent turn's automatic reply.
func (h *Manager) sourceChatSendRefusal(ctx context.Context, by asker, name string, args json.RawMessage) (proto.ToolResult, bool) {
	tool, callArgs, ok := normalizeSourceGuardCall(name, args)
	if !ok || by.session == "" || h.store == nil {
		return proto.ToolResult{}, false
	}
	sources := h.sourceChatTargets(ctx, by.session)
	if len(sources) == 0 {
		return proto.ToolResult{}, false
	}
	chatID, userID := sourceGuardTarget(tool, callArgs)
	for _, src := range sources {
		if sourceGuardBlocks(tool, chatID, userID, src) {
			text := i18n.T(i18n.From(ctx), sourceGuardRefusalKey)
			return proto.TextResult(text, true), true
		}
	}
	return proto.ToolResult{}, false
}

// normalizeSourceGuardCall recognizes the send tools in every wire form the
// runtimes use: bare connector names, mcp__<server>__<tool>, Antigravity's
// flattened mcp_<server>_<tool>, and fold envelopes (persona_tool_call/
// persona_call).
func normalizeSourceGuardCall(name string, args json.RawMessage) (tool string, inner json.RawMessage, ok bool) {
	if innerName, innerArgs, folded := compat.FoldInnerCall(name, args); folded {
		name, args = innerName, innerArgs
	}
	name = normalizeSourceGuardToolName(name)
	switch name {
	case sourceGuardToolSend, sourceGuardToolSendDM:
		return name, args, true
	default:
		return "", nil, false
	}
}

func normalizeSourceGuardToolName(name string) string {
	name = strings.TrimSpace(name)
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if i := strings.LastIndex(rest, "__"); i > 0 {
			name = rest[i+2:]
		}
	}
	for _, prefix := range []string{"mcp_larkx_", "mcp__larkx__"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			return rest
		}
	}
	return name
}

func sourceGuardTarget(tool string, args json.RawMessage) (chatID, userID string) {
	var in struct {
		Chat   string `json:"chat"`
		ChatID string `json:"chat_id"`
		User   string `json:"user"`
		UserID string `json:"user_id"`
	}
	_ = json.Unmarshal(args, &in)
	chatID = strings.TrimSpace(firstNonEmptySource(in.Chat, in.ChatID))
	userID = strings.TrimSpace(firstNonEmptySource(in.User, in.UserID))
	return chatID, userID
}

func sourceGuardBlocks(tool, chatID, userID string, src sourceChatTarget) bool {
	switch tool {
	case sourceGuardToolSend:
		return src.chatID != "" && chatID == src.chatID
	case sourceGuardToolSendDM:
		// The DM tool addresses a person id, which differs from the p2p chat id;
		// match only once the source peer is known. Unknown mappings fail open.
		return src.chatID != "" && src.peerUserID != "" && userID != "" && userID == src.peerUserID
	default:
		return false
	}
}

// sourceChatTargets reads the current (latest) larkx destination the
// conversation's anchor names and resolves the direct-chat peer when the
// concrete Postgres store is available. Only the latest anchor is matched:
// that is the destination the turn's final answer is auto-posted to. Older
// destinations in Previous belong to earlier re-targets of the same
// conversation; a manual send to one of those is a legitimate cross-chat send
// and must stay on the normal approval gate rather than be hard-refused.
// Previous entries that share the current chat id are already covered by it.
func (h *Manager) sourceChatTargets(ctx context.Context, session string) []sourceChatTarget {
	var state channelAnchorState
	found, err := h.store.Setting(ctx, channelsStateKey, &state)
	if err != nil || !found {
		return nil
	}
	var out []sourceChatTarget
	seen := map[string]bool{}
	for key, entry := range state.ChannelAnchor {
		if !anchorKeyNamesSession(key, session) {
			continue
		}
		if entry.Contribution != "larkx" || entry.ChatID == "" || seen[entry.ChatID] {
			continue
		}
		seen[entry.ChatID] = true
		out = append(out, sourceChatTarget{chatID: entry.ChatID})
	}
	resolvePeer := h.larkxPeerUser
	if resolvePeer == nil {
		if database, ok := h.store.(*db.DB); ok {
			resolvePeer = database.LarkxPeerUserForChat
		}
	}
	if resolvePeer != nil {
		for i := range out {
			if peer, found, err := resolvePeer(ctx, out[i].chatID); err == nil && found {
				out[i].peerUserID = peer
			}
		}
	}
	return out
}

// anchorKeyNamesSession reports whether a persisted "<machine>/<session>"
// anchor key's session component equals session. Session ids are globally
// unique, so the session component is authoritative.
func anchorKeyNamesSession(key, session string) bool {
	decoded, err := url.PathUnescape(key)
	if err != nil {
		decoded = key
	}
	_, sKey, ok := strings.Cut(decoded, "/")
	if !ok {
		return false
	}
	return sKey == session
}

func firstNonEmptySource(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
