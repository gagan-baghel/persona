package hub

import (
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

// forkSession is POST /api/v1/sessions/{mid}/{sid}/fork: "Branch to new chat" (node/fork.go), and with `side` a side
// chat of the session (#19005, node/fork_side.go). A node without session_side would take a side request for a plain
// branch of the whole conversation and drop the question, so the side request is refused here with
// 409 side_unsupported until that computer's node is updated. Everything else is relayed as before.
func (h *Hub) forkSession(w http.ResponseWriter, r *http.Request, m *Machine) {
	p, ok := optionalObject(w, r, 32<<20)
	if !ok {
		return
	}
	p["session_id"] = r.PathValue("sid")
	if promote, _ := p["promote_side"].(bool); promote {
		// A distinct method lets old nodes refuse this action rather than silently making a plain fork.
		out, ok := h.callNode(w, r, m, "session.side_promote", map[string]any{"session_id": r.PathValue("sid")}, 30*time.Second, "", nil)
		if ok {
			writeRawJSON(w, out)
		}
		return
	}
	if side, _ := p["side"].(bool); side && !m.takesSides() {
		writeErrCode(w, http.StatusConflict, "side_unsupported", i18n.Err("hub-session_side.node_outdated"))
		return
	}
	// Resuming an offline session can take a while (shell + agent startup); a side also starts one.
	out, ok := h.callNode(w, r, m, "session.fork", p, 90*time.Second, "", nil)
	if !ok {
		return
	}
	writeRawJSON(w, out)
}

// takesSides: the machine's node opens side chats (capability session_side), as its manager reported it; not before
// the manager reported the node at all (switchesLaunchers says why).
func (m *Machine) takesSides() bool {
	m.mu.Lock()
	reported := m.info.Protocol > 0 || m.info.Version != ""
	m.mu.Unlock()
	return reported && m.hasCapability(nodeproto.SessionSide)
}
