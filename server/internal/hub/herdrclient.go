package hub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
)

// Each full-device connection owns its terminal views. Nodes receive hub-generated client IDs.
type fullRelays struct {
	mu     sync.Mutex
	byNode map[string]*fullRelay // the id the node knows it by -> the view
}

type terminalCommand struct {
	view   *fullRelay
	event  string
	params map[string]any
	size   int
}

// One app reader orders commands for all its views. The sender only lives
// while there is work; a full queue backpressures the reader until there is room.
type terminalQueue struct {
	pending []terminalCommand
	bytes   int
	space   chan struct{}
}

func (q *terminalQueue) wake() {
	if q.space != nil {
		close(q.space)
		q.space = nil
	}
}

type fullRelay struct {
	pending           int // commands already accepted for this view
	stopAfterCommands func()
	c                 *client
	machineID         string
	id                string // the browser's id
	nodeID            string
	sent              int64 // bytes given to the browser
	acked             int64 // bytes the browser said it parsed
}

const (
	// fullPerClient: views one browser connection may have open.
	fullPerClient = 4
	// fullHubWindow bounds output outstanding to a single view.
	fullHubWindow = 1 << 20
	// fullInputMax: the largest herdr_input the hub forwards.
	fullInputMax = 1 << 20
	// fullMaxCols and fullMaxRows bound the grid a browser may ask for (the node checks again).
	fullMaxCols, fullMaxRows = 500, 300
)

func fullEndMessage(id, why, code string, unsupported bool) map[string]any {
	msg := map[string]any{"type": "herdr_end", "id": id}
	if why != "" {
		msg["error"] = why
	}
	if code != "" {
		msg["code"] = code
	}
	if unsupported {
		msg["unsupported"] = true
	}
	return msg
}

// herdrOpen starts a view for an app. Anything wrong ends it with herdr_end.
func (h *Hub) herdrOpen(ctx context.Context, c *client, machineID, id, sessionID string, cols, rows int, focus bool) {
	end := func(why, code string) { c.sendJSON(fullEndMessage(id, why, code, false)) }
	if c.role != roleFull {
		end("forbidden: the full herdr view needs a full device", "forbidden")
		return
	}
	if id == "" || len(id) > 64 || cols < 1 || rows < 1 || cols > fullMaxCols || rows > fullMaxRows {
		end("bad request", "bad_request")
		return
	}
	m := h.localMachine(machineID)
	if m == nil {
		end("unknown machine", "")
		return
	}
	// Key the relay by the resolved machine so node events find views opened through an alias.
	r := &fullRelay{c: c, machineID: m.cfg.ID, id: id, nodeID: "hc_" + randomHex(8)}
	t := &h.fulls
	t.mu.Lock()
	for ready := c.endingViews[id]; ready != nil; ready = c.endingViews[id] {
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		t.mu.Lock()
	}
	if c.fullViews[id] != nil {
		t.mu.Unlock()
		end("this view id is in use", "bad_request")
		return
	}
	if len(c.fullViews)+len(c.endingViews) >= fullPerClient {
		t.mu.Unlock()
		end("too many full herdr views on this connection", "too_many")
		return
	}
	putEntry(&c.fullViews, id, r)
	putEntry(&t.byNode, r.nodeID, r) // before the call: the client's first bytes can come ahead of its answer
	t.mu.Unlock()

	go func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		params := map[string]any{"client_id": r.nodeID, "cols": cols, "rows": rows}
		if sessionID != "" {
			params["session_id"], params["focus"] = sessionID, focus
		}
		err := m.call(cctx, "herdr.client.open", params, nil)
		if err != nil {
			if h.fullRemove(r) {
				msg := err.Error()
				c.sendJSON(fullEndMessage(id, msg, rpcCodeOf(err), strings.Contains(msg, "unknown method") || strings.Contains(msg, "unsupported")))
			}
			return
		}
		t.mu.Lock()
		live := t.byNode[r.nodeID] == r
		if live {
			c.sendJSON(map[string]any{"type": "herdr_state", "id": id, "state": "open", "cols": cols, "rows": rows})
		}
		t.mu.Unlock()
		if !live {
			// The first close may have reached the node before it created this PTY.
			h.fullStopNode(r)
		}
	}()
}

// fullRemove takes the view out; false when it was already gone.
func (h *Hub) fullRemove(r *fullRelay) bool {
	t := &h.fulls
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byNode[r.nodeID] != r {
		return false
	}
	t.remove(r)
	return true
}

func (t *fullRelays) remove(r *fullRelay) {
	delete(t.byNode, r.nodeID)
	delete(r.c.fullViews, r.id)
	r.c.terminalCommands.wake()
}

// fullOf is an app's own view by the id it chose: nothing else of another app's is reachable through it.
func (h *Hub) fullOf(c *client, id string) *fullRelay {
	t := &h.fulls
	t.mu.Lock()
	defer t.mu.Unlock()
	return c.fullViews[id]
}

// herdrInput forwards keys in order with the other commands for this view.
func (h *Hub) herdrInput(c *client, id, data, b64 string) {
	r := h.fullOf(c, id)
	if r == nil || len(data)+len(b64) > fullInputMax || data == "" && b64 == "" {
		return
	}
	p := map[string]any{"client_id": r.nodeID}
	if b64 != "" {
		p["b64"] = b64
	} else {
		p["data"] = data
	}
	h.queueTerminalCommand(r, "herdr.client.input", p, len(data)+len(b64))
}

func (h *Hub) herdrResize(c *client, id string, cols, rows int) {
	r := h.fullOf(c, id)
	if r == nil || cols < 1 || rows < 1 || cols > fullMaxCols || rows > fullMaxRows {
		return
	}
	h.queueTerminalCommand(r, "herdr.client.resize", map[string]any{"client_id": r.nodeID, "cols": cols, "rows": rows}, 0)
}

// herdrAck grants output credit only for bytes this view has received.
func (h *Hub) herdrAck(c *client, id string, bytes int64) {
	t := &h.fulls
	t.mu.Lock()
	r := c.fullViews[id]
	if r == nil {
		t.mu.Unlock()
		return
	}
	if bytes > r.acked && bytes <= r.sent {
		r.acked = bytes
	}
	bytes = r.acked
	t.mu.Unlock()
	h.queueTerminalCommand(r, "herdr.client.ack", map[string]any{"client_id": r.nodeID, "bytes": bytes}, 0)
}

// herdrClose ends an app's view at its request.
func (h *Hub) herdrClose(c *client, id string) {
	if r := h.fullOf(c, id); r != nil && h.fullRemove(r) {
		h.fullStopNode(r)
	}
}

func (h *Hub) queueTerminalCommand(r *fullRelay, event string, params map[string]any, size int) {
	t, q := &h.fulls, &r.c.terminalCommands
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.byNode[r.nodeID] == r {
		if len(q.pending) < 64 && q.bytes+size <= fullHubWindow {
			q.pending = append(q.pending, terminalCommand{r, event, params, size})
			q.bytes += size
			r.pending++
			if len(q.pending) == 1 {
				go h.drainTerminalCommands(q)
			}
			return
		}
		if q.space == nil {
			q.space = make(chan struct{})
		}
		space := q.space
		t.mu.Unlock()
		select {
		case <-space:
		case <-r.c.done:
			t.mu.Lock()
			return
		}
		t.mu.Lock()
	}
}

func (h *Hub) drainTerminalCommands(q *terminalQueue) {
	t := &h.fulls
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(q.pending) > 0 {
		cmd := q.pending[0]
		t.mu.Unlock()
		if m := h.localMachine(cmd.view.machineID); m != nil {
			_ = m.notify(cmd.event, cmd.params)
		}
		t.mu.Lock()
		cmd.view.pending--
		if cmd.view.pending == 0 && cmd.view.stopAfterCommands != nil {
			go cmd.view.stopAfterCommands()
			cmd.view.stopAfterCommands = nil
		}
		q.bytes -= cmd.size
		q.pending[0] = terminalCommand{}
		q.pending = q.pending[1:]
		q.wake()
	}
	q.pending = nil
}

// fullStopNode tells the node to end a view's client.
func (h *Hub) fullStopNode(r *fullRelay) {
	if m := h.localMachine(r.machineID); m != nil {
		stop := func() { _ = m.notify("herdr.client.close", map[string]any{"client_id": r.nodeID}) }
		h.fulls.mu.Lock()
		defer h.fulls.mu.Unlock()
		if r.pending == 0 {
			go stop()
		} else {
			r.stopAfterCommands = stop
		}
	}
}

// fullDrop ends every view of an app that went away.
func (h *Hub) fullDrop(c *client) {
	t := &h.fulls
	t.mu.Lock()
	var gone []*fullRelay
	for _, r := range c.fullViews {
		gone = append(gone, r)
		t.remove(r)
	}
	t.mu.Unlock()
	for _, r := range gone {
		h.fullStopNode(r)
	}
}

// herdrDataPush preserves sorted legacy keys without allocating a map per output chunk.
type herdrDataPush struct {
	Data string `json:"data"`
	ID   string `json:"id"`
	Type string `json:"type"`
}

// onHerdrClientData gives a node's client output to the view's app.
func (h *Hub) onHerdrClientData(machineID string, params json.RawMessage) {
	var p struct {
		ClientID string `json:"client_id"`
		Data     string `json:"data"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	t := &h.fulls
	t.mu.Lock()
	r := t.byNode[p.ClientID]
	if r == nil || r.machineID != machineID { // a node reaches only the views on its own machine
		t.mu.Unlock()
		return
	}
	r.sent += int64(max(0, base64.StdEncoding.DecodedLen(len(p.Data))-strings.Count(p.Data[max(0, len(p.Data)-2):], "=")))
	over := r.sent-r.acked > fullHubWindow
	t.mu.Unlock()
	if over {
		h.fullAbort(r, "the browser fell too far behind the terminal")
		return
	}
	b, err := json.Marshal(herdrDataPush{Data: p.Data, ID: r.id, Type: "herdr_data"})
	if err != nil {
		return
	}
	select {
	case r.c.out <- b:
	default: // the app's queue is full: its view ends rather than the whole connection
		h.fullAbort(r, "the browser is too slow")
	}
}

// fullAbort ends a view from here: the app is told, the node's client is stopped.
func (h *Hub) fullAbort(r *fullRelay, why string) {
	t, c := &h.fulls, r.c
	t.mu.Lock()
	if t.byNode[r.nodeID] != r {
		t.mu.Unlock()
		return
	}
	t.remove(r)
	b, _ := json.Marshal(fullEndMessage(r.id, why, "", false))
	b = compat.ProjectJSON(b, c.canonical())
	select {
	case c.out <- b:
	default:
		// Keep this ID and its view slot until the end follows the preceding
		// output. At most fullPerClient senders can wait on this connection.
		ready := make(chan struct{})
		putEntry(&c.endingViews, r.id, ready)
		go func() {
			select {
			case c.out <- b:
			case <-c.done:
			case <-time.After(20 * time.Second):
				c.dropSlow()
			}
			t.mu.Lock()
			delete(c.endingViews, r.id)
			close(ready)
			t.mu.Unlock()
		}()
	}
	t.mu.Unlock()
	h.fullStopNode(r)
}

// onHerdrClientEnd: the node's client ended on its own (it quit, its lease ran out, the browser stopped reading).
func (h *Hub) onHerdrClientEnd(machineID string, params json.RawMessage) {
	var p struct {
		ClientID string `json:"client_id"`
		Error    string `json:"error"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	t := &h.fulls
	t.mu.Lock()
	r := t.byNode[p.ClientID]
	if r == nil || r.machineID != machineID {
		t.mu.Unlock()
		return
	}
	t.remove(r)
	t.mu.Unlock()
	r.c.sendJSON(fullEndMessage(r.id, p.Error, "", false))
}

// fullsOffline ends every view on a machine whose node connection went away (its clients went with it).
func (h *Hub) fullsOffline(machineID string) {
	for _, r := range h.fulls.machineViews(machineID, true) {
		r.c.sendJSON(fullEndMessage(r.id, "电脑离线", "offline", false))
	}
}

func (t *fullRelays) machineViews(machineID string, remove bool) []*fullRelay {
	t.mu.Lock()
	defer t.mu.Unlock()
	var views []*fullRelay
	for _, r := range t.byNode {
		if r.machineID == machineID {
			views = append(views, r)
			if remove {
				t.remove(r)
			}
		}
	}
	return views
}

// keepaliveEvery: how often the node hears that the hub still has its views (its lease is 75 s).
var keepaliveEvery = 20 * time.Second

// fullKeepalive renews the node's lease on the views it runs; a node that stops hearing this closes the clients.
func (h *Hub) fullKeepalive(ctx context.Context) {
	tick := time.NewTicker(keepaliveEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		byMachine := map[string][]string{}
		t := &h.fulls
		t.mu.Lock()
		for _, r := range t.byNode {
			byMachine[r.machineID] = append(byMachine[r.machineID], r.nodeID)
		}
		t.mu.Unlock()
		for mid, ids := range byMachine {
			if m := h.localMachine(mid); m != nil {
				_ = m.notify("herdr.client.keepalive", map[string]any{"client_ids": ids})
			}
		}
	}
}

// herdrFocus changes the shared host focus only through the requesting full device's own view.
func (h *Hub) herdrFocus(c *client, id, sessionID string) {
	if c.role != roleFull || sessionID == "" || len(sessionID) > 256 {
		return
	}
	r := h.fullOf(c, id)
	if r == nil {
		return
	}
	h.queueTerminalCommand(r, "herdr.client.focus", map[string]any{"client_id": r.nodeID, "session_id": sessionID}, 0)
}

// onHerdrFocus tells the views on a machine that herdr's focus moved, each whether the change is its own.
func (h *Hub) onHerdrFocus(machineID string, params json.RawMessage) {
	var p struct {
		WorkspaceID string `json:"workspace_id"`
		TabID       string `json:"tab_id"`
		PaneID      string `json:"pane_id"`
		SessionID   string `json:"session_id"`
		Source      string `json:"source"`
		ClientID    string `json:"client_id"`
	}
	if json.Unmarshal(params, &p) != nil || p.PaneID == "" {
		return
	}
	switch p.Source {
	case "client", "persona":
	default:
		p.Source, p.ClientID = "other", ""
	}
	for _, r := range h.fulls.machineViews(machineID, false) {
		msg := map[string]any{"type": "herdr_focus", "id": r.id, "machine_id": machineID, "workspace_id": p.WorkspaceID,
			"tab_id": p.TabID, "pane_id": p.PaneID, "source": p.Source, "mine": p.ClientID != "" && p.ClientID == r.nodeID}
		if p.SessionID != "" {
			msg["session_id"] = p.SessionID
		}
		r.c.sendJSON(msg)
	}
}
