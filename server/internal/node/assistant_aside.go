package node

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionorigin"
)

// Side chats of assistant conversations (docs/assistant/assistant.md "Side chats"; the manager's aside.go). The owner
// asks a question beside an assistant conversation (the main chat, a direction's lead, an ordinary chat) without
// interrupting it. Its history stays separate while its model, permission mode and tools match the source. The manager
// attributes its Persona tool calls to the source; the prompt requests read-only behavior unless the user asks to act.
//
// The node makes the side's starting point; the manager starts and names it:
//   - a Claude Code conversation is copied as a Branch is (fork.go), up to its last finished turn when one is running,
//     under the id the manager chose and noted first, with the side's origin and its link (sessionState.SideOf);
//   - any other (Codex, and an Antigravity runtime with caps.assistant) gets a read-only record of the conversation,
//     which the manager puts in the first message of a new conversation of the same launcher, then links
//     (assistant.aside_link). Other runtime engines still use their existing unsupported response.

// These are the manager's origin values, shared through sessionorigin.
const (
	originAside          = sessionorigin.OriginAside
	originSettingsAssist = sessionorigin.OriginSettingsAssist
)

// asideToolSet marks discovery before a new Codex id has reached the manager's origin book. It no longer narrows tools.
const asideToolSet = "aside"

func init() {
	nodeRPC("assistant.aside", (*Node).assistantAsideRPC)
	nodeRPC("assistant.aside_link", (*Node).assistantAsideLinkRPC)
}

type assistantAsideParams struct {
	SessionID    string `json:"session_id"`     // the conversation the side is opened from (its current segment)
	NewSessionID string `json:"new_session_id"` // the copy's id for a Claude Code conversation
	Title        string `json:"title"`          // the copy's name
	Origin       string `json:"origin"`         // aside or settings_assist; "" keeps ordinary aside
}

// assistantAsideResult: a copy (SessionID, MidTurn when it ends before a turn still running) or, when the conversation
// cannot be copied, its record and what it runs on, for the manager to start the side with.
type assistantAsideResult struct {
	SessionID      string `json:"session_id,omitempty"`
	MidTurn        bool   `json:"mid_turn,omitempty"`
	Record         string `json:"record,omitempty"`
	Agent          string `json:"agent,omitempty"`
	Launcher       string `json:"launcher,omitempty"`
	Model          string `json:"model,omitempty"`
	Parent         string `json:"parent,omitempty"` // the conversation's segment the side was made from, which its link names
	Cwd            string `json:"cwd,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	Effort         string `json:"effort,omitempty"`
	ConfigDir      string `json:"config_dir,omitempty"`
}

func (n *Node) assistantAsideRPC(ctx context.Context, p assistantAsideParams) (assistantAsideResult, error) {
	if err := n.awaitStateLoaded(ctx); err != nil {
		return assistantAsideResult{}, err
	}
	parent, ok := n.sideParent(ctx, p.SessionID)
	if !ok {
		return assistantAsideResult{}, refusal("aside_unsupported", "This conversation is not on this computer's list", nil)
	}
	agent, reason := n.asideRefusal(parent)
	if reason != "" {
		return assistantAsideResult{}, refusal("aside_unsupported", reason, nil)
	}
	origin := p.Origin
	if origin == "" {
		origin = originAside
	}
	if !sessionorigin.IsAsideOrigin(origin) {
		return assistantAsideResult{}, refusal("aside_unsupported", "Unknown side-chat origin", nil)
	}
	if agent == "claude" {
		id, midTurn, err := n.forkWith(ctx, parent.SessionID, "", forkOptions{newID: p.NewSessionID, title: strings.TrimSpace(p.Title), asideOf: parent.SessionID, origin: origin})
		if err == nil {
			n.notifySessions()
			return assistantAsideResult{SessionID: id, MidTurn: midTurn, Agent: agent, Parent: parent.SessionID}, nil
		}
		if code := rpcCode(err); code != "fork_unsupported" && code != "fork_turn_running" {
			return assistantAsideResult{}, err
		}
		// Its only turn still running, or a transcript the copy cannot read: a record instead, below.
	}
	var st sessionState
	if n.state != nil {
		st, _ = n.state.get(parent.SessionID)
	}
	n.mu.Lock()
	m := n.modes[parent.SessionID]
	n.mu.Unlock()
	mode := firstValidMode(agent, n.assistantModeOf(parent.SessionID), parent.PermissionMode)
	if agent == "codex" {
		mode = firstValidMode(agent, n.codexPermissionMode(parent.SessionID), parent.PermissionMode)
	}
	launcher := firstNonEmpty(parent.Launcher, st.Launcher)
	model := firstNonEmpty(st.Model, parent.Model)
	if agent == agyAgent {
		model = firstNonEmpty(parent.Model, st.Model)
	}
	cwd := firstNonEmpty(parent.Cwd, st.Cwd)
	notedEffort := ""
	if m.Effort != "" && (m.agyEffortModel == "" || model == "" || agySameModel(model, m.agyEffortModel)) {
		notedEffort = m.Effort
	}
	modelEffort := st.ModelEffort
	if model != "" && st.Model != "" && !agySameModel(model, st.Model) {
		modelEffort = ""
	}
	effort := ""
	if !proto.IsOrchestratorModelID(model) {
		effort = firstValidEffort(agent, parent.Effort, notedEffort, st.AppEffort, modelEffort)
	}
	if agent == agyAgent {
		// A runtime's listed row may name neither its launcher nor its directory; the manager needs both to start the
		// side on the same engine, so take them from the runtime and the node's own record.
		if h := n.agyAsideRuntime(parent); h != nil {
			launcher = firstNonEmpty(launcher, h.helloLauncher(), agyAgent)
		}
	}
	return assistantAsideResult{Record: n.sideRecord(ctx, parent), Agent: agent, Launcher: launcher, Model: model,
		Parent: parent.SessionID, Cwd: cwd, PermissionMode: mode, Effort: effort, ConfigDir: st.ConfigDir}, nil
}

// asideRefusal is the agent of assistant conversation s, or why it cannot have a side chat.
func (n *Node) asideRefusal(s proto.Session) (agent, reason string) {
	id := s.SessionID
	isGuest, _, _, _, _ := n.guestSessionInfo(id, s.Cwd)
	switch {
	case !s.Assistant && !n.isAssistantSession(id):
		return "", "Side chats of this kind are for assistant conversations"
	case isGuest:
		return "", "A guest conversation cannot have a side chat"
	case s.Archived:
		return "", "This conversation is archived"
	case s.Starting:
		return "", "This conversation is still starting"
	}
	if n.assistantOrigin(id) == originInbox {
		return "", "An Inbox conversation cannot have a side chat"
	}
	if sessionorigin.IsAsideOrigin(n.assistantOrigin(id)) {
		return "", "A side chat cannot have a side chat of its own"
	}
	if s.SourceKind == proto.SourceRuntime || n.runtimeAssistant(id) {
		if n.agyAsideRuntime(s) == nil {
			return "", "Side chats are not available yet for conversations on this engine"
		}
		return agyAgent, ""
	}
	agent = s.Agent
	if agent == "" {
		agent = "claude"
	}
	if agent == agyAgent {
		// An Antigravity conversation the node reaches through its runtime: only an assistant-capable one can start
		// the side's new conversation on the same engine.
		if n.agyAsideRuntime(s) == nil {
			return "", "Side chats are not available yet for conversations on this engine"
		}
		return agyAgent, ""
	}
	if agent != "claude" && agent != "codex" {
		return "", "Side chats are not available yet for conversations on this engine"
	}
	return agent, ""
}

// agyAsideRuntime is the assistant-capable Antigravity runtime behind conversation s, when it can run a side chat's
// new conversation; nil for another engine, or an Antigravity runtime without caps.assistant.
func (n *Node) agyAsideRuntime(s proto.Session) *runtimeConn {
	h, _, _ := n.runtimes.belongs(s.SessionID)
	if h == nil && s.Launcher != "" {
		h = n.assistantRuntime(s.Launcher)
	}
	if h == nil || !h.assistant() || h.agent() != agyAgent {
		return nil
	}
	return h
}

type assistantAsideLinkParams struct {
	SessionID string `json:"session_id"` // the side chat the manager started
	SideOf    string `json:"side_of"`    // the conversation it was opened from
}

// assistantAsideLinkRPC links a side chat the manager started (a Codex one, under the id Codex chose) to its
// conversation, so the list folds it there. Only a conversation the node runs as a side chat is linked.
func (n *Node) assistantAsideLinkRPC(_ context.Context, p assistantAsideLinkParams) (map[string]bool, error) {
	if p.SessionID == "" || p.SideOf == "" || p.SessionID == p.SideOf {
		return nil, refusal("aside_unsupported", "A side chat and its conversation are needed", nil)
	}
	if !sessionorigin.IsAsideOrigin(n.assistantOrigin(p.SessionID)) {
		return nil, refusal("aside_unsupported", "That conversation is not a side chat", nil)
	}
	n.markSide(p.SessionID, p.SideOf)
	return map[string]bool{"ok": true}, nil
}

// Shared refusal for guest and closed-worker socket commands.
const asideScriptRefusal = "this conversation cannot use this command"
