package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hub/rewind"
)

// POST /api/v1/sessions/{mid}/{sid}/rewind (#2436): go back in a Claude session to before one of its messages — the node
// types Claude Code's /rewind into the session's terminal and walks its screens (node/rewind.go). That restores files
// and removes the conversation after the message, so only a full device may ask; an answer-only device (the watch) and
// the tokens an extension holds are refused here and by the lists of what they may call. The handler and its body
// validation live in internal/hub/rewind; this binding supplies the hub's request context and node call.

// rewindMaxPrompt bounds the prompt text in tests that build an oversized body.
const rewindMaxPrompt = rewind.MaxPrompt

// rewindSession is the route's hub binding.
func (h *Hub) rewindSession(w http.ResponseWriter, r *http.Request, m *Machine) {
	rewind.Handler(rewindPort{h: h, m: m})(w, r)
}

// rewindPort is one request's access to the hub.
type rewindPort struct {
	h *Hub
	m *Machine
}

func (p rewindPort) FullDevice(ctx context.Context) bool { return principalOf(ctx).Role == roleFull }

func (p rewindPort) PaneAddress(id string) bool { return paneAddress(id) }

func (p rewindPort) Decode(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	return decodeJSONBody(w, r, dst, limit)
}

func (p rewindPort) CallNode(w http.ResponseWriter, r *http.Request, method string, params any, timeout time.Duration, outdated string, onErr func(error) bool) (json.RawMessage, bool) {
	var handle []func(error) bool
	if onErr != nil {
		handle = append(handle, onErr)
	}
	out, ok := p.h.callNode(w, r, p.m, method, params, timeout, outdated, nil, handle...)
	if ok && method == assistantwire.DeviceSessionRewind {
		p.h.sessionCache.Invalidate(p.m.cfg.ID, r.PathValue("sid"))
	}
	return out, ok
}

func (p rewindPort) WriteErr(w http.ResponseWriter, status int, err error) { writeErr(w, status, err) }

func (p rewindPort) WriteBodyErr(w http.ResponseWriter, err, bad error) { writeBodyErr(w, err, bad) }

func (p rewindPort) WriteErrCode(w http.ResponseWriter, status int, code string, err error) {
	writeErrCode(w, status, code, err)
}

func (p rewindPort) WriteRawJSON(w http.ResponseWriter, out json.RawMessage) { writeRawJSON(w, out) }

func (p rewindPort) WriteJSON(w http.ResponseWriter, v any) { writeJSON(w, v) }
