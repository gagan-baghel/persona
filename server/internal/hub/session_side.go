package hub

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

// forkSession is POST /api/v1/sessions/{mid}/{sid}/fork: "Branch to new chat" (node/fork.go), with `side` a side chat
// of the session (#19005, node/fork_side.go) and with `promote_side` that side made a chat of its own. Each carries the
// session's conversation into a new one, so its manager is asked first (forks); a new session the node makes (not a
// promotion: the side keeps its id) is the owner's start under way there until its end is reported with the id the
// node answered (none: refused; a timeout says nothing, as it may come still). A node without session_side would take
// a side request for a plain branch and drop the question: refused with 409 side_unsupported until it is updated.
func (h *Hub) forkSession(w http.ResponseWriter, r *http.Request, m *Machine) {
	p, ok := optionalObject(w, r, 32<<20)
	if !ok {
		return
	}
	p["session_id"] = r.PathValue("sid")
	// Resuming an offline session can take a while (shell + agent startup); a side also starts one.
	method, params, wait := "session.fork", any(p), 90*time.Second
	if promote, _ := p["promote_side"].(bool); promote { // a distinct method lets old nodes refuse it, not make a plain fork
		method, params, wait = "session.side_promote", map[string]any{"session_id": r.PathValue("sid")}, 30*time.Second
	} else if side, _ := p["side"].(bool); side && !m.takesSides() {
		writeErrCode(w, http.StatusConflict, "side_unsupported", i18n.Err("hub-session_side.node_outdated"))
		return
	}
	starting := method == "session.fork"
	if !h.forks(w, r, m, starting) {
		return
	}
	err := errors.New("refused") // unless callNode reads the node's error
	out, ok := h.callNode(w, r, m, method, params, wait, "", nil, func(e error) bool { err = e; return false })
	if starting {
		var made assistantwire.AgentStartResult // the node's answer: {"session_id"}
		_ = json.Unmarshal(out, &made)
		h.startEnded(h.sessionOwner(m.cfg.ID, r.PathValue("sid")), nil, assistantwire.StartEnded{MachineID: m.cfg.ID, OK: ok,
			Result: &assistantwire.AgentStartResult{SessionID: made.SessionID}}, map[bool]error{false: err}[ok]) // no ID: no launcher's to count
	}
	if ok {
		writeRawJSON(w, out)
	}
}

// forks: m's session sid may be carried into a new session, as its manager says (not a private-DM visitor's, nor one
// whose tree cannot be told, #33523), which notes one starting (the hub makes it now) as the owner's start under way;
// else, also while no manager can be asked, 409 visitor_session. An older manager, which keeps no visitor's tree from
// these (no agent_forks), is not asked.
func (h *Hub) forks(w http.ResponseWriter, r *http.Request, m *Machine, starting bool) bool {
	ref := assistantwire.SessionRef{MachineID: m.cfg.ID, SessionID: r.PathValue("sid")}
	if conn, asks := h.startConnection(h.sessionOwner(ref.MachineID, ref.SessionID), assistantwire.CapabilityAgentForks); conn != nil && !asks {
		return true
	}
	res, err := callAssistant(r.Context(), h.asstOf(h.sessionOwner(ref.MachineID, ref.SessionID)), assistantwire.AgentForksMethod,
		assistantwire.AgentForksParams{SessionRef: ref, Starting: starting})
	if err != nil || !res.Forks {
		writeErrCode(w, http.StatusConflict, "visitor_session", i18n.Err("hub-session_side.visitor_session"))
	}
	return err == nil && res.Forks
}

// takesSides: the machine's node opens side chats (capability session_side), as its manager reported it; not before
// the manager reported the node at all (switchesLaunchers says why).
func (m *Machine) takesSides() bool {
	m.mu.Lock()
	reported := m.info.Protocol > 0 || m.info.Version != ""
	m.mu.Unlock()
	return reported && m.hasCapability(nodeproto.SessionSide)
}
