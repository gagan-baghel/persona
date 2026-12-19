package hub

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

// terminals relays the terminal tab's live streams (docs/integrations/terminal.md). The first app to subscribe to a session's
// terminal makes its node stream it (terminal.watch); every frame fans out to the subscribers, and the frames since the
// latest whole one stay here, so an app that subscribes — or comes back after a dropped connection — starts from a
// whole frame, or continues after the last frame it has when its epoch is still the stream's. The last one to leave
// stops the stream. Any failure (node offline, stream ended, a node or herdr that cannot stream) drops the relay and
// tells its apps, which subscribe again later or read the screen instead (unsupported).
type terminals struct {
	mu     sync.Mutex
	relays map[[2]string]*termRelay
	// What the node is asked about a session's terminal (watch, unwatch) goes one call at a time: each looks at what
	// is wanted when its turn comes, so the last one leaves the node as the hub wants.
	calls map[[2]string]*sync.Mutex
}

func (t *terminals) callLock(key [2]string) *sync.Mutex {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.calls == nil {
		t.calls = map[[2]string]*sync.Mutex{}
	}
	if t.calls[key] == nil {
		t.calls[key] = &sync.Mutex{}
	}
	return t.calls[key]
}

type termRelay struct {
	// Each subscriber with the machine ids it asked by: the computer's own id, or one it absorbed. Everything an app
	// gets carries the id it asked with, which is what its page matches a push by (web/src/views/session/terminal/feed.ts).
	subs   map[*client]map[string]devicewire.TerminalPace
	epoch  string
	frames []termFrame // from the latest whole frame on

	// Local output belongs to the exact acknowledged watch and subscription.
	outputWatch terminalOutputWatch
	outputs     map[terminalOutputSubscriber]*terminalOutputLease
	// A watch that advertises pacing accepts changes in place, keeping its frames and epoch.
	pacing     bool
	syncedPace *devicewire.TerminalPace // nil when the outcome of an update is unknown

	// The app driving the terminal at its size (nil: the stream is of the pane at its own size) and that size. What
	// the node runs follows these: every change starts a sync (terminalSync).
	controller      *client
	controllerID    string // the machine id the controller asked by
	controlNotified termControlTarget
	ctl             termCtl
	takeover        bool
	synced          *termCtl // what the node runs: controlled at that size, or (nil) observing if observing
	observing       bool
	// fit: the controller can drive a terminal the node cannot stream by reading its screen at its own size
	// (terminal_subscribe's fit, feature terminal_fit). fitted: the node drives it so now, at fitSize: no frames come,
	// and every app reads the screen (docs/integrations/terminal.md "32. Orca terminals at the phone's size").
	fit     bool
	fitted  bool
	fitSize termCtl
	// fitFor, fitForID: the device (and the id it asked by) the terminal was fitted for.
	fitFor   *client
	fitForID string

	// Done when the machine's connection ends with the relay on it (terminalsEnded): a watch still on its way to that
	// connection stops waiting, so it does not hold the session's call lock, and the next subscribe's watch goes to the
	// node's new connection at once instead of after the old call's deadline (#6327). Nil in tests that make a relay
	// by hand.
	life context.Context
	end  context.CancelFunc
}

// pace keeps the wire hint. The sync decisions compare gaps so an omitted hint and mobile are equivalent.
func (r *termRelay) pace() devicewire.TerminalPace {
	var fastest devicewire.TerminalPace
	for _, ids := range r.subs {
		for _, pace := range ids {
			if fastest == "" || pace.Gap() < fastest.Gap() {
				fastest = pace
			}
		}
	}
	return fastest
}

// termCtl is a controlled terminal's grid.
type termCtl struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

type termFrame struct {
	Seq  int    `json:"seq"`
	Full bool   `json:"full"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	Data string `json:"data"`
}

// termPush is a terminal frame as the apps get it, typed so a frame costs no map and no key sort. Fields are in sorted
// key order, the bytes the map[string]any it replaced encoded to.
type termPush struct {
	Cols      int    `json:"cols"`
	Data      string `json:"data"`
	Epoch     string `json:"epoch"`
	Full      bool   `json:"full"`
	MachineID string `json:"machine_id"`
	Rows      int    `json:"rows"`
	Seq       int    `json:"seq"`
	SessionID string `json:"session_id"`
	Type      string `json:"type"` // "terminal"
}

func termMessage(machineID, sessionID, epoch string, f termFrame) termPush {
	return termPush{Type: "terminal", MachineID: machineID, SessionID: sessionID, Epoch: epoch,
		Seq: f.Seq, Full: f.Full, Cols: f.Cols, Rows: f.Rows, Data: f.Data}
}

// replay is what a subscriber holding (epoch, after) is missing: the frames after its last when it is on this stream
// and the kept frames still reach back to it, else everything from the whole frame.
func (r *termRelay) replay(epoch string, after int) []termFrame {
	if len(r.frames) == 0 {
		return nil
	}
	if epoch == r.epoch && after >= r.frames[0].Seq {
		for i, f := range r.frames {
			if f.Seq > after {
				return r.frames[i:]
			}
		}
		return nil
	}
	return r.frames
}

// terminalSubscribe adds an app to a session's terminal. ctl: the app wants to drive it at that grid (the phone's
// size); takeover: even if another program holds the terminal's attach slot (after the app asked its user).
func (h *Hub) terminalSubscribe(ctx context.Context, c *client, machineID, sessionID, epoch string, after int, ctl *termCtl, takeover bool) {
	h.terminalSubscribeFit(ctx, c, machineID, sessionID, epoch, after, ctl, takeover, false)
}

// terminalSubscribeFit is terminalSubscribe from an app that says whether it can drive a terminal the node cannot
// stream by reading its screen at its grid (fit): the node then fits the terminal to the app's size, and the app
// hears fitted instead of active.
func (h *Hub) terminalSubscribeFit(ctx context.Context, c *client, machineID, sessionID, epoch string, after int, ctl *termCtl, takeover, fit bool, hint ...devicewire.TerminalPace) {
	m := h.localMachine(machineID)
	if m == nil {
		c.sendJSON(map[string]any{"type": "terminal", "machine_id": machineID, "session_id": sessionID, "error": "unknown machine"})
		return
	}
	// Kept under the computer's own id, which is what its frames and ends carry (a page may have asked by an absorbed
	// one); what goes back to this app carries the id it asked by.
	asked := machineID
	machineID = m.cfg.ID
	key := [2]string{machineID, sessionID}
	t := &h.terms
	t.mu.Lock()
	// Page presence outlives the stream: an unsupported stream keeps being viewed through screen polling.
	// Only terminalLeave (unsubscribe or client disconnect) removes this record.
	c.mu.Lock()
	if c.termSubs == nil {
		c.termSubs = map[[3]string]bool{}
	}
	c.termSubs[[3]string{machineID, sessionID, asked}] = true
	c.mu.Unlock()
	if t.relays == nil {
		t.relays = map[[2]string]*termRelay{}
	}
	r := t.relays[key]
	first := r == nil
	if first {
		r = &termRelay{subs: map[*client]map[string]devicewire.TerminalPace{}}
		r.life, r.end = context.WithCancel(context.Background())
		t.relays[key] = r
	}
	var pace devicewire.TerminalPace
	if len(hint) != 0 {
		pace = hint[0]
	}
	previousGap := r.pace().Gap()
	if r.subs[c] == nil {
		r.subs[c] = map[string]devicewire.TerminalPace{}
	}
	r.subs[c][asked] = pace
	paceChanged := r.pacing && r.pace().Gap() != previousGap
	sync := first
	switch {
	case ctl != nil && !fit && r.fitted && (r.controller != c || r.controllerID != asked):
		// An app that can only drive a stream asks to drive a terminal fitted to another device: it could not drive it
		// (nothing streams), so it reads the screen at the fitted size and the device that has it keeps it.
	case ctl != nil && (r.controller != c || r.controllerID != asked):
		// The newest device drives; the one before watches. So does a page of the same app that drove it by the
		// computer's other id: each page knows only the id it asked by.
		if old := r.controller; old != nil {
			old.sendTerm(termControlMessage(r.controllerID, sessionID, "taken", nil, i18n.T(old.lang(), "hub-terminal.taken_by_device")))
		}
		r.controller, r.controllerID, r.ctl, r.takeover, r.fit, r.controlNotified, sync = c, asked, *ctl, takeover, fit, termControlTarget{}, true
	case ctl != nil: // the same app again (it lost frames, or reconnected): continue, at its size now
		if takeover && !r.takeover {
			r.takeover, r.controlNotified, sync = true, termControlTarget{}, true
		}
		if fit != r.fit {
			r.fit, r.controlNotified, sync = fit, termControlTarget{}, true
		}
		if *ctl != r.ctl {
			r.ctl = *ctl
			if r.synced != nil {
				h.terminalNotify(m, "terminal.resize", map[string]any{"session_id": sessionID, "cols": ctl.Cols, "rows": ctl.Rows})
			}
		}
	case r.controller == c && r.controllerID == asked: // it only watches now
		r.controller, r.controllerID, r.takeover, r.fit, r.controlNotified, sync = nil, "", false, false, termControlTarget{}, true
	}
	// Under the lock: the replay goes out before any frame that arrives meanwhile. A sync starts the stream over. A
	// fitted terminal sends no frames: its driver hears it is fitted again, any other app that it is read by screen.
	if !sync {
		switch {
		case r.fitted && r.controller == c && r.controllerID == asked:
			c.sendTerm(termControlMessage(asked, sessionID, "fitted", &r.fitSize, ""))
		case r.fitted:
			c.sendTerm(termPlainMessage(asked, sessionID))
		default:
			for _, f := range r.replay(epoch, after) {
				c.sendTerm(termMessage(asked, sessionID, r.epoch, f))
			}
		}
	}
	t.mu.Unlock()
	h.fleetClientsChanged()
	if sync || paceChanged {
		go h.terminalSync(context.WithoutCancel(ctx), m, key, r, sync)
	}
}

func termControlMessage(machineID, sessionID, state string, ctl *termCtl, why string) map[string]any {
	msg := map[string]any{"type": "terminal_control", "machine_id": machineID, "session_id": sessionID, "state": state}
	if ctl != nil {
		msg["cols"], msg["rows"] = ctl.Cols, ctl.Rows
	}
	if why != "" {
		msg["error"] = why
	}
	return msg
}

// termPlain is the terminal message that tells an app a terminal sends no frames, so it reads the screen instead (as
// for a node or host that cannot stream). Typed like termPush, fields in sorted key order.
type termPlain struct {
	Error       string `json:"error"`
	MachineID   string `json:"machine_id"`
	SessionID   string `json:"session_id"`
	Type        string `json:"type"` // "terminal"
	Unsupported bool   `json:"unsupported"`
}

// termPlainMessage is the plain view's message while the terminal is fitted to the app that drives it.
func termPlainMessage(machineID, sessionID string) termPlain {
	return termPlain{Type: "terminal", MachineID: machineID, SessionID: sessionID,
		Error: "unsupported: the terminal is read by screen while an app drives it at its size", Unsupported: true}
}

type termControlTarget struct {
	client    *client
	machineID string
}

// terminalSync makes the node stream the relay as it now wants: driven at the controller's size, or watched at the
// pane's. The controller hears how that went (terminal_control): active, busy (another program holds the terminal:
// the app asks its user before it takes over; meanwhile it watches), unsupported (an old node or herdr: it watches).
func (h *Hub) terminalSync(ctx context.Context, m *Machine, key [2]string, r *termRelay, notifyControl bool) {
	mu := h.terms.callLock(key)
	mu.Lock()
	defer mu.Unlock()
	for h.terminalSyncOnce(ctx, m, key, r, notifyControl) {
	}
}

// terminalSyncOnce is one watch call; true when what is wanted changed meanwhile (sync again). A relay gone by then
// has nothing to sync.
func (h *Hub) terminalSyncOnce(ctx context.Context, m *Machine, key [2]string, r *termRelay, notifyControl bool) bool {
	t := &h.terms
	t.mu.Lock()
	if t.relays[key] != r {
		t.mu.Unlock()
		return false
	}
	controller, controllerID, ctl, takeover, fit := r.controller, r.controllerID, r.ctl, r.takeover, r.fit
	target := termControlTarget{controller, controllerID}
	pace := r.pace()
	fittedFor := r.fitted && r.fitFor == controller && r.fitForID == controllerID
	if controller == nil && r.observing ||
		controller != nil && r.synced != nil && !takeover && (fittedFor && fit || !r.fitted && *r.synced == ctl) {
		// A device that took it over at the size the node drives it at drives it now. A terminal fitted to this device
		// keeps the size it was fitted to (one fit per drive); another device that takes it is a drive of its own.
		if notifyControl && controller != nil && r.controlNotified != target {
			state, size := "active", ctl
			if r.fitted {
				state, size = "fitted", r.fitSize
			}
			controller.sendTerm(termControlMessage(controllerID, key[1], state, &size, ""))
			r.controlNotified = target
		}
		updatePace := !r.fitted && r.pacing && (r.syncedPace == nil || r.syncedPace.Gap() != pace.Gap())
		t.mu.Unlock()
		if updatePace {
			return h.terminalSyncPace(ctx, m, key, r, pace)
		}
		return false
	}
	r.stopTerminalOutputs()
	t.mu.Unlock()

	params := map[string]any{"session_id": key[1]}
	var output terminalOutputWatch
	if terminalLocalOutputEnabled() {
		if target := h.terminalOutputTarget(m); target.manager != nil {
			output = terminalOutputWatch{devicewire.TerminalOutputWatchID(newTerminalOutputSecret()), target}
			params["output_watch_id"] = output.id
		}
	}
	if pace != "" {
		params["pace"] = pace
	}
	if controller != nil {
		c := map[string]any{"cols": ctl.Cols, "rows": ctl.Rows, "takeover": takeover}
		if fit {
			c["fit"] = true
		}
		params["control"] = c
	}
	var res struct {
		Control     *bool `json:"control"`
		Fitted      bool  `json:"fitted"`
		Pacing      bool  `json:"pacing"`
		LocalOutput bool  `json:"local_output"`
		Cols        int   `json:"cols"`
		Rows        int   `json:"rows"`
	}
	err := r.call(ctx, m, 20*time.Second, "terminal.watch", params, &res)

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.relays[key] != r {
		return false
	}
	if err == nil && !res.Fitted && res.LocalOutput && output.id != "" && output.target == h.terminalOutputTarget(m) {
		r.outputWatch = output
	}
	var rerr *rpc.Error
	if err != nil || !res.Fitted {
		r.fitted, r.fitFor, r.fitForID = false, nil, ""
	}
	r.pacing, r.syncedPace = err == nil && !res.Fitted && res.Pacing, &pace
	sameController := r.controller == controller && r.controllerID == controllerID
	switch {
	case controller != nil && errors.As(err, &rerr) && rerr.Code == "attach_busy":
		if sameController {
			r.controller, r.controllerID, r.takeover, r.fit, r.controlNotified = nil, "", false, false, termControlTarget{}
			controller.sendTerm(termControlMessage(controllerID, key[1], "busy", nil, i18n.T(controller.lang(), "hub-terminal.busy")))
		}
		r.synced, r.observing = nil, false // the node stopped watching to try: watch again
		return true
	case err != nil:
		go h.terminalEnded(key[0], key[1], err.Error(), r)
		return false
	case controller != nil && fit && res.Fitted && res.Control != nil && *res.Control:
		// Fitted to the app's size: no frames come. The app reads the screen at its size; any other app that only
		// watches reads it too (it is not at its own size any more).
		r.synced, r.observing = &termCtl{ctl.Cols, ctl.Rows}, false
		r.fitted, r.fitFor, r.fitForID = true, controller, controllerID
		r.fitSize = termCtl{res.Cols, res.Rows}
		if r.fitSize.Cols <= 0 || r.fitSize.Rows <= 0 {
			r.fitSize = ctl
		}
		if sameController {
			r.takeover = false
			controller.sendTerm(termControlMessage(controllerID, key[1], "fitted", &r.fitSize, ""))
			r.controlNotified = target
			for c, ids := range r.subs {
				for id := range ids {
					if c != controller || id != controllerID {
						c.sendTerm(termPlainMessage(id, key[1]))
					}
				}
			}
		}
	case controller != nil && (res.Control == nil || !*res.Control):
		if sameController {
			r.controller, r.controllerID, r.takeover, r.fit, r.controlNotified = nil, "", false, false, termControlTarget{}
			controller.sendTerm(termControlMessage(controllerID, key[1], "unsupported", nil, i18n.T(controller.lang(), "hub-terminal.unsupported")))
		}
		r.synced, r.observing = nil, true // it ignored control and watches
	case controller != nil:
		r.synced, r.observing = &termCtl{ctl.Cols, ctl.Rows}, false
		if sameController {
			r.takeover = false
			controller.sendTerm(termControlMessage(controllerID, key[1], "active", &ctl, ""))
			r.controlNotified = target
			if r.ctl != ctl { // it resized while the node was starting
				r.synced = &termCtl{r.ctl.Cols, r.ctl.Rows}
				h.terminalNotify(m, "terminal.resize", map[string]any{"session_id": key[1], "cols": r.ctl.Cols, "rows": r.ctl.Rows})
			}
		}
	default:
		r.synced, r.observing = nil, true
	}
	return r.controller != controller || r.controllerID != controllerID || r.controller != nil && (r.takeover || r.fit != fit) || r.pacing && r.pace().Gap() != pace.Gap()
}

// terminalSyncPace shares the watch/unwatch call lock. A pace change can neither overtake a watch nor restart one.
func (h *Hub) terminalSyncPace(ctx context.Context, m *Machine, key [2]string, r *termRelay, pace devicewire.TerminalPace) bool {
	params := devicewire.TerminalPaceParams{SessionID: wireids.SessionID(key[1]), Pace: pace}
	err := r.call(ctx, m, 3*time.Second, devicewire.MethodTerminalPace, params, nil)
	t := &h.terms
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.relays[key] != r {
		return false
	}
	if err != nil {
		r.syncedPace = nil // a later subscription change can reconcile an update whose reply was lost
		return false
	}
	r.syncedPace = &pace
	return r.pace().Gap() != pace.Gap()
}

func (r *termRelay) call(ctx context.Context, m *Machine, timeout time.Duration, method string, params, result any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if r.life != nil { // a call to the old connection must release the lock as soon as the connection ends
		stop := context.AfterFunc(r.life, cancel)
		defer stop()
	}
	return m.call(ctx, method, params, result)
}

// terminalNotify sends the node an event about a terminal it streams (keys, sizes, the lease); events keep their order.
func (h *Hub) terminalNotify(m *Machine, event string, params map[string]any) {
	go func() { _ = m.notify(event, params) }()
}

// terminalInput forwards what the driving app typed: bytes for the terminal, as they are; and the wheel (scroll lines,
// > 0 back in history) over a cell of its screen, at ([column, row]; older apps do not say, the node takes the middle).
// From an app that does not drive it, nothing.
func (h *Hub) terminalInput(c *client, machineID, sessionID, text string, ctl *termCtl, scroll int, at []int) {
	m := h.localMachine(machineID)
	if m == nil {
		return
	}
	t := &h.terms
	t.mu.Lock()
	r := t.relays[[2]string{m.cfg.ID, sessionID}]
	if r == nil || r.controller != c || r.controllerID != machineID { // only the page that drives it
		t.mu.Unlock()
		return
	}
	resize := false
	if ctl != nil && *ctl != r.ctl && ctl.Cols > 0 && ctl.Rows > 0 {
		r.ctl = *ctl
		if r.synced != nil {
			r.synced = &termCtl{ctl.Cols, ctl.Rows}
			resize = true
		}
	}
	live := r.synced != nil
	t.mu.Unlock()
	// Written here, not from a goroutine: the app's messages come in order and so must the keys.
	if resize {
		_ = m.notify("terminal.resize", map[string]any{"session_id": sessionID, "cols": ctl.Cols, "rows": ctl.Rows})
	}
	if text != "" && live {
		_ = m.notify("terminal.input", map[string]any{"session_id": sessionID, "text": text})
	}
	if scroll != 0 && live {
		lines := scroll
		if lines < 0 {
			lines = -lines
		}
		params := map[string]any{"session_id": sessionID, "lines": lines, "up": scroll > 0}
		if len(at) == 2 && at[0] >= 0 && at[1] >= 0 {
			params["column"], params["row"] = at[0], at[1]
		}
		_ = m.notify("terminal.scroll", params)
	}
}

// terminalClick is a tap on a terminal the app drives, to its node in order with the keys (the driver's only).
func (h *Hub) terminalClick(c *client, machineID, sessionID string, column, row int) {
	m := h.localMachine(machineID)
	if m == nil || column < 0 || row < 0 {
		return
	}
	t := &h.terms
	t.mu.Lock()
	r := t.relays[[2]string{m.cfg.ID, sessionID}]
	live := r != nil && r.controller == c && r.controllerID == machineID && r.synced != nil
	t.mu.Unlock()
	if live {
		_ = m.notify("terminal.click", map[string]any{"session_id": sessionID, "column": column, "row": row})
	}
}

// termMouse is terminal_input.mouse: one event of the pointer on a terminal the app drives. Action is down | up | drag
// (moving with the button held) | move (no button; herdr hands it to a program that asked for any-event tracking only),
// Button left | middle | right, At the cell of its screen ([column, row], 0-based) and Mods the modifier bits
// (shift 1, ctrl 2, alt 4).
type termMouse struct {
	Action string `json:"action"`
	Button string `json:"button"`
	At     []int  `json:"at"`
	Mods   int    `json:"mods"`
}

// termMouseMax bounds a cell: a screen is never this big, and a number past it is not a cell.
const termMouseMax = 4096

// valid is whether this is an event herdr takes; anything else is dropped here rather than relayed.
func (e termMouse) valid() bool {
	switch e.Action {
	case "down", "up", "drag", "move":
	default:
		return false
	}
	switch e.Button {
	case "left", "middle", "right":
	default:
		return false
	}
	return len(e.At) == 2 && e.At[0] >= 0 && e.At[1] >= 0 && e.At[0] < termMouseMax && e.At[1] < termMouseMax
}

// terminalMouse relays a mouse event to the node in order with the keys (the driver's only: from any other connection it
// is dropped, as are keys). The hub does not know what the program wants of the mouse; herdr decides.
func (h *Hub) terminalMouse(c *client, machineID, sessionID string, e termMouse) {
	m := h.localMachine(machineID)
	if m == nil || !e.valid() {
		return
	}
	t := &h.terms
	t.mu.Lock()
	r := t.relays[[2]string{m.cfg.ID, sessionID}]
	live := r != nil && r.controller == c && r.controllerID == machineID && r.synced != nil
	t.mu.Unlock()
	if live {
		_ = m.notify("terminal.mouse", map[string]any{"session_id": sessionID, "action": e.Action, "button": e.Button,
			"column": e.At[0], "row": e.At[1], "modifiers": e.Mods & 7})
	}
}

// terminalKeepalive renews the node's lease on every terminal an app drives; a node that stops hearing it lets the
// terminal go (docs/integrations/terminal.md).
func (h *Hub) terminalKeepalive(ctx context.Context) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		byMachine := map[string][]string{}
		t := &h.terms
		t.mu.Lock()
		for k, r := range t.relays {
			if r.controller != nil && r.synced != nil {
				byMachine[k[0]] = append(byMachine[k[0]], k[1])
			}
		}
		t.mu.Unlock()
		for mid, ids := range byMachine {
			if m := h.localMachine(mid); m != nil {
				_ = m.notify("terminal.keepalive", map[string]any{"session_ids": ids})
			}
		}
	}
}

// terminalUnsubscribe takes the id the app asked by off its subscription; the app leaves the relay with its last one.
func (h *Hub) terminalUnsubscribe(c *client, asked, sessionID string) {
	// Use the canonical machine recorded at subscribe time. The alias might
	// have disappeared or moved while the page still had it open.
	var machines []string
	c.mu.Lock()
	for sub := range c.termSubs {
		if sub[1] == sessionID && sub[2] == asked {
			machines = append(machines, sub[0])
		}
	}
	c.mu.Unlock()
	for _, machineID := range machines {
		h.terminalLeave(c, h.localMachine(machineID), [2]string{machineID, sessionID}, asked)
	}
}

// terminalLeave takes asked off the app's subscription to the relay under key (the computer's own id); m is that
// computer (nil: it is gone, the relay only goes).
func (h *Hub) terminalLeave(c *client, m *Machine, key [2]string, asked string) {
	c.mu.Lock()
	delete(c.termSubs, [3]string{key[0], key[1], asked})
	c.mu.Unlock()
	h.fleetClientsChanged()
	t := &h.terms
	t.mu.Lock()
	r := t.relays[key]
	if r == nil {
		t.mu.Unlock()
		return
	}
	if _, ok := r.subs[c][asked]; !ok {
		t.mu.Unlock()
		return
	}
	previousGap := r.pace().Gap()
	r.stopTerminalOutput(terminalOutputSubscriber{c, asked})
	delete(r.subs[c], asked)
	if len(r.subs[c]) == 0 {
		delete(r.subs, c)
	}
	last := len(r.subs) == 0
	if last {
		delete(t.relays, key)
	}
	// The page that drove it is the one that asked by this id; one of the same app under the other id only watched.
	drove := r.controller == c && (r.controllerID == asked || r.subs[c] == nil)
	if drove {
		r.controller, r.controllerID, r.takeover, r.fit, r.controlNotified = nil, "", false, false, termControlTarget{} // the pane goes back to its size; whoever still watches sees it there
	}
	paceChanged := r.pacing && r.pace().Gap() != previousGap
	t.mu.Unlock()
	if m == nil {
		return
	}
	if last {
		go h.terminalUnwatch(m, key)
	} else if drove || paceChanged {
		go h.terminalSync(context.Background(), m, key, r, drove)
	}
}

// terminalUnwatch stops the node's stream of a relay that went, after any watch on its way; one subscribed again
// meanwhile keeps it (its own watch replaces the stream).
func (h *Hub) terminalUnwatch(m *Machine, key [2]string) {
	t := &h.terms
	mu := t.callLock(key)
	mu.Lock()
	defer mu.Unlock()
	t.mu.Lock()
	again := t.relays[key] != nil
	t.mu.Unlock()
	if again {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = m.call(ctx, devicewire.MethodTerminalUnwatch, devicewire.TerminalUnwatchParams{SessionID: wireids.SessionID(key[1])}, nil)
}

// terminalDrop unsubscribes a client that went away from every terminal it watched.
func (h *Hub) terminalDrop(c *client) {
	type sub struct {
		key   [2]string
		asked string
	}
	var subs []sub
	c.mu.Lock()
	for key := range c.termSubs {
		subs = append(subs, sub{[2]string{key[0], key[1]}, key[2]})
	}
	c.mu.Unlock()
	// By the relay's own key: an id the app asked by may no longer reach the computer.
	for _, s := range subs {
		h.terminalLeave(c, h.localMachine(s.key[0]), s.key, s.asked)
	}
}

// onTerminalFrame keeps a node's frame and sends it to the session's subscribers. A new epoch starts with a whole
// frame; a diff with nothing to apply to (the whole frame was never seen) is dropped.
func (h *Hub) onTerminalFrame(machineID string, params json.RawMessage) {
	var p struct {
		SessionID string `json:"session_id"`
		Epoch     string `json:"epoch"`
		termFrame
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	t := &h.terms
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.relays[[2]string{machineID, p.SessionID}]
	if r == nil {
		return
	}
	if p.Epoch != r.epoch {
		if !p.Full {
			return
		}
		r.epoch = p.Epoch
	}
	if p.Full {
		r.frames = []termFrame{p.termFrame}
	} else if len(r.frames) > 0 {
		r.frames = append(r.frames, p.termFrame)
	} else {
		return
	}
	// Encoded once for every watcher: a frame's data can be a large diff, and it arrives many times a second.
	b, err := json.Marshal(termMessage(machineID, p.SessionID, r.epoch, p.termFrame))
	if err != nil {
		return
	}
	var aliased map[string][]byte // the frame under an absorbed id a page asked by, encoded once each
	for c, ids := range r.subs {
		for id := range ids {
			if id == machineID {
				c.queue(b) // the same non-blocking queue sendTerm uses
				continue
			}
			ab, ok := aliased[id]
			if !ok {
				if ab, err = json.Marshal(termMessage(id, p.SessionID, r.epoch, p.termFrame)); err != nil {
					continue
				}
				if aliased == nil {
					aliased = map[string][]byte{}
				}
				aliased[id] = ab
			}
			c.queue(ab)
		}
	}
}

// terminalControlEnded: the node stopped driving a terminal on its own — someone took the attach slot over (taken),
// or its lease ran out. The app that drove it hears why and watches it from now on.
func (h *Hub) terminalControlEnded(machineID, sessionID, why string, taken bool) {
	h.terminalControlEndedBy(machineID, sessionID, why, taken, false)
}

// terminalControlEndedBy is terminalControlEnded saying whether someone at the computer took the terminal back (a
// fitted one, terminal.end's taken_back).
func (h *Hub) terminalControlEndedBy(machineID, sessionID, why string, taken, back bool) {
	key := [2]string{machineID, sessionID}
	t := &h.terms
	t.mu.Lock()
	r := t.relays[key]
	if r == nil || r.synced == nil {
		t.mu.Unlock()
		return
	}
	state, text := "lost", "hub-terminal.lost"
	switch {
	case taken && back:
		state, text = "taken", "hub-terminal.taken_back"
	case taken:
		state, text = "taken", "hub-terminal.taken_by_program"
	}
	if c := r.controller; c != nil {
		c.sendTerm(termControlMessage(r.controllerID, sessionID, state, nil, i18n.T(c.lang(), text)))
	}
	r.stopTerminalOutputs()
	r.controller, r.controllerID, r.synced, r.observing, r.takeover, r.fit, r.controlNotified = nil, "", nil, false, false, false, termControlTarget{}
	r.fitted, r.fitFor, r.fitForID = false, nil, ""
	t.mu.Unlock()
	h.logf("[%s] terminal %s: control ended: %s", machineID, sessionID, why)
	if m := h.localMachine(machineID); m != nil {
		go h.terminalSync(context.Background(), m, key, r, true)
	}
}

// terminalEnded tells a relay's apps its stream stopped, and drops it. only: the relay the failure is about (nil:
// whichever is there), so a late failure of an old stream leaves a new one alone.
func (h *Hub) terminalEnded(machineID, sessionID, why string, only *termRelay) {
	key := [2]string{machineID, sessionID}
	t := &h.terms
	t.mu.Lock()
	r := t.relays[key]
	if r == nil || (only != nil && r != only) {
		t.mu.Unlock()
		return
	}
	r.stopTerminalOutputs()
	delete(t.relays, key)
	t.mu.Unlock()
	if m := h.localMachine(machineID); m != nil && r.synced != nil {
		go h.terminalUnwatch(m, key) // the node may still drive it (a watch that timed out here but started there)
	}
	// an old node ("unknown method") or herdr: read the screen instead of trying again
	unsupported := strings.Contains(why, "unknown method") || strings.HasPrefix(why, "unsupported")
	for c, ids := range r.subs {
		for id := range ids {
			message := map[string]any{"type": "terminal", "machine_id": id, "session_id": sessionID, "error": apierr.RPCText(c.lang(), why), "unsupported": unsupported}
			if message["error"] != why {
				message["detail"] = why
			}
			c.sendTerm(message)
		}
	}
}

// sendTerm queues a terminal message without ever blocking (it runs under the relays' lock): a client whose queue is
// full is dropped — a missing diff would leave its screen wrong — and continues from its last frame when it reconnects.
func (c *client) sendTerm(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.queue(b)
}

// terminalsEnded ends every terminal stream of the machine, saying why: its connection is gone (connectionEnded). A
// watch still on its way went with that connection; it stops waiting for it, so the next subscribe's watch goes to the
// node's new connection now, not after the old call's deadline (#6327).
func (h *Hub) terminalsEnded(machineID, why string) {
	t := &h.terms
	t.mu.Lock()
	var ids []string
	var relays []*termRelay
	for k, r := range t.relays {
		if k[0] == machineID {
			ids = append(ids, k[1])
			relays = append(relays, r)
		}
	}
	t.mu.Unlock()
	for i, id := range ids {
		h.terminalEnded(machineID, id, why, relays[i]) // one subscribed since, on the new connection, stays
		if relays[i].end != nil {
			relays[i].end()
		}
	}
}
