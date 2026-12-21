package node

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/node/agysubagent"
	"github.com/nwverse/persona/server/internal/proto"
)

// A runtime that runs the Antigravity CLI itself (Paseo, docs/integrations/paseo.md) has sessions whose conversation
// also lives in the local Antigravity CLI store (~/.gemini/antigravity-cli). The local Antigravity companion
// (runtime "agy") lists that conversation on its own as agy-<conversation>, producing a duplicate row alongside the
// runtime's own session (#31599). When the runtime's row names the conversation (runtime.sessions' agy_conversation:
// the conversation UUID), the node lists it once, as the runtime's session: the companion's agy-<conversation> row is
// suppressed, and any Antigravity subagents of that conversation hang off the runtime's session.
//
// While the runtime's session is offline (for example Paseo closed an idle agent with wake-on-send, or retained an
// archived Persona-started agent), the companion's resting agy-<conversation> row stays suppressed so the conversation
// remains a single row under the runtime's title and workspace. If the Antigravity companion itself is actively driving
// agy-<conversation> while the runtime's session is offline, both rows are listed and subagents stay on the active
// companion row until the runtime runs again. Not for a daemon's sessions: their conversations are not on this machine.

// parseAgyConversation validates a runtime session row naming an Antigravity CLI conversation UUID, normalizing the
// UUID to lowercase. A row whose own session id is already agy-<conversation> is ignored so it cannot suppress itself.
func parseAgyConversation(id, conv string) (string, bool) {
	if !runtimeIDRe.MatchString(id) || !rolloutUUID(conv) {
		return "", false
	}
	norm := strings.ToLower(conv)
	if id == agyAgent+"-"+norm {
		return "", false
	}
	return norm, true
}

// runtimeAgyConversations reads the agy_conversation of each session in a runtime.sessions push: session → conversation.
func runtimeAgyConversations(params json.RawMessage) map[string]string {
	var p struct {
		Sessions []struct {
			SessionID       string `json:"session_id"`
			AgyConversation string `json:"agy_conversation"`
		} `json:"sessions"`
	}
	if json.Unmarshal(params, &p) != nil {
		return nil
	}
	var out map[string]string
	for _, s := range p.Sessions {
		if conv, ok := parseAgyConversation(s.SessionID, s.AgyConversation); ok {
			if out == nil {
				out = map[string]string{}
			}
			out[s.SessionID] = conv
		}
	}
	return out
}

// setAgyConversations replaces the Antigravity conversations this runtime's sessions are (nil: none).
func (h *runtimeConn) setAgyConversations(m map[string]string) {
	h.mu.Lock()
	h.agyConversations = m
	h.mu.Unlock()
}

// agyClaim is the local runtime session an Antigravity conversation is listed as, and whether that session runs
// (is not offline).
type agyClaim struct {
	session string
	live    bool
}

// agyConversations is the session each named Antigravity conversation is, as the local runtime answering for the
// session lists it: conversation → claim; nil when no local runtime session names one. Daemons and the Antigravity
// companion itself are excluded. Two sessions naming one conversation: the one that is not offline, then the one used
// last, then the lower id, so the answer does not change from list to list.
func (b *runtimeRegistry) agyConversations() map[string]agyClaim {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out map[string]agyClaim
	var used map[string]time.Time
	for _, h := range b.conns {
		h.mu.Lock()
		if h.daemon == "" && h.hello.Runtime != agyRuntimeID && len(h.agyConversations) > 0 {
			for i := range h.sessions {
				s := &h.sessions[i]
				conv := h.agyConversations[s.SessionID]
				if conv == "" || b.owner[s.SessionID] != h {
					continue
				}
				if out == nil {
					out, used = map[string]agyClaim{}, map[string]time.Time{}
				}
				c := agyClaim{session: s.SessionID, live: s.Status != proto.StatusOffline}
				if p, ok := out[conv]; !ok || runsAgyBefore(c, s.UpdatedAt, p, used[conv]) {
					out[conv], used[conv] = c, s.UpdatedAt
				}
			}
		}
		h.mu.Unlock()
	}
	return out
}

// runsAgyBefore: of two sessions naming one Antigravity conversation, a (last used at) is the one it is listed as.
func runsAgyBefore(a agyClaim, at time.Time, b agyClaim, bt time.Time) bool {
	if a.live != b.live {
		return a.live
	}
	if !at.Equal(bt) {
		return at.After(bt)
	}
	return a.session < b.session
}

// agyCompanionRowDriving reports whether the local Antigravity companion itself is actively driving s (rather than
// merely reflecting external CLI or Paseo activity from the local conversation store).
func (n *Node) agyCompanionRowDriving(s *proto.Session, owner *runtimeConn, source agyCompanionRow) bool {
	if s.Starting || len(s.Queued) > 0 || s.PendingInteractions > 0 {
		return true
	}
	if source.acpActive || n.runtimes.agyTurnActive(owner, s.SessionID) {
		return true
	}
	// A native row with agy_acp_active=false reflects external CLI/Paseo state, not companion-driven work.
	// Older companions (acpKnown=false) and persona-driven rows (native=false) fall back to row status.
	return (s.Status == proto.StatusWorking || s.Status == proto.StatusBlocked) && (!source.acpKnown || source.acpActive)
}

// agyClaimedByRuntime reports whether a local Antigravity companion row should be suppressed in favor of a local
// runtime session claiming its conversation through agy_conversation.
func (n *Node) agyClaimedByRuntime(s *proto.Session, claims map[string]agyClaim, companion map[string]agyCompanionRow, pass *codexListPass) bool {
	if len(claims) == 0 || s == nil || s.PaneID != "" || s.Assistant || s.SourceKind != proto.SourceRuntime || s.SourceInstanceID != agyRuntimeID {
		return false
	}
	conv, ok := agyConversationID(s.SessionID)
	if !ok {
		return false
	}
	claim := claims[conv]
	if claim.session == "" || claim.session == s.SessionID {
		return false
	}
	source, ok := companion[s.SessionID]
	if !ok || n.runtimeAssistantIn(s.SessionID, pass) {
		return false
	}
	owner := n.runtimes.ownerOf(s.SessionID)
	if owner == nil || owner.isDaemon() || owner.remoteAgent() || owner.id() != agyRuntimeID {
		return false
	}
	if claim.live {
		return true
	}
	return !n.agyCompanionRowDriving(s, owner, source)
}

// reparentClaimedAgy redirects Antigravity subagent links (ParentSessionID, RootSessionID, and AskingParentSessionID)
// from a suppressed agy-<conversation> row to the live herdr pane or runtime session owning that conversation, before
// hierarchy resolution propagates RootSessionID and space metadata.
func reparentClaimedAgy(sessions []proto.Session, claims map[string]agyClaim, agyRuntimeIDs map[string]string) {
	if (len(claims) == 0 && len(agyRuntimeIDs) == 0) || len(sessions) == 0 {
		return
	}
	var mapped map[string]agysubagent.Claim
	if len(claims) > 0 {
		mapped = make(map[string]agysubagent.Claim, len(claims))
		for conv, claim := range claims {
			mapped[conv] = agysubagent.NewClaim(claim.session, claim.live)
		}
	}
	agysubagent.ReparentSessions(sessions, mapped, agyRuntimeIDs)
}
