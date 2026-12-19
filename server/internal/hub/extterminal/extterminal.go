// Package extterminal is the hub's part of an extension's interactive terminal and of machines.exec (#16741): what it
// checks and relays, kept out of the hub's root package. The hub supplies the connection, the bus call and its
// computers; this decides who may open or type, which manager a frame goes to and comes from, and whether a command
// may reach a computer.
//
// The relay is private to one connection: only a full device opens or writes to an extension terminal, a frame from
// a manager reaches only the connection it names and only when that connection has asked that manager, and nothing of
// it enters the hub's broadcast or replay. It is apart from the herdr terminal streams (terminal_subscribe).
//
//persona:layer library
package extterminal

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
)

const (
	// MaxClientFrame caps one ext_terminal_* frame either way: 64 KiB of PTY bytes in base64, with room for the JSON.
	MaxClientFrame = 128 << 10
	// maxManagers bounds the managers one connection may reach; pending bounds its calls on their way.
	maxManagers = 16
	pending     = 16
	callTimeout = 20 * time.Second
)

// Message says whether a client frame type is an extension terminal's (ext_terminal_open, …).
func Message(typ string) bool { return extwire.ExtTerminalClientAction(typ).Valid() }

// Conn is one app connection's extension terminal state: the managers it has asked, and its calls on their way.
type Conn struct {
	mu       sync.Mutex
	managers map[string]bool
	calls    chan struct{}
}

// NewConn is the state of a connection that has asked nothing yet. A nil *Conn is one that may not open any.
func NewConn() *Conn { return &Conn{managers: map[string]bool{}, calls: make(chan struct{}, pending)} }

// A Call hands env to manager on the bus, for this connection.
type Call func(ctx context.Context, manager string, env extwire.ExtTerminalClientEnvelope) error

// Forward relays one client frame to its manager (env.manager, else defaultManager's). full says the connection is a
// full device's with a page identity; send writes a reply to that connection alone. A refusal is answered as an
// ext_terminal_error; the call itself runs in the background, at most pending at once.
func (c *Conn) Forward(ctx context.Context, full bool, raw []byte, send func(any), defaultManager func(context.Context) string, call Call) {
	var env extwire.ExtTerminalClientEnvelope
	bad := json.Unmarshal(raw, &env)
	full = full && c != nil
	refuse := func(code string, msg extwire.ExtTerminalErrorText) {
		send(extwire.ExtTerminalEvent{Type: extwire.ExtTerminalEventError, SessionID: env.SessionID, Extension: env.Extension, Target: env.Target, Code: code, Error: msg})
	}
	switch {
	case !full:
		refuse("forbidden", "interactive extension terminal requires a full device")
		return
	case len(raw) > MaxClientFrame:
		refuse("frame_too_large", "terminal frame exceeds size limit")
		return
	case bad != nil:
		send(extwire.ExtTerminalEvent{Type: extwire.ExtTerminalEventError, Code: "invalid_message", Error: "invalid terminal message"})
		return
	}
	manager := env.Manager
	if manager == "" {
		manager = defaultManager(ctx)
	}
	c.mu.Lock()
	if len(c.managers) >= maxManagers && !c.managers[manager] {
		c.mu.Unlock()
		return
	}
	c.managers[manager] = true
	c.mu.Unlock()
	select {
	case c.calls <- struct{}{}:
	default:
		refuse("busy", "too many pending terminal requests")
		return
	}
	go func() {
		defer func() { <-c.calls }()
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		if call(callCtx, manager, env) != nil {
			send(extwire.ExtTerminalEvent{Type: extwire.ExtTerminalEventError, SessionID: env.SessionID, Extension: env.Extension, Target: env.Target,
				Manager: manager, Code: "manager_unavailable", Error: "extension manager unavailable"})
		}
	}()
}

// Asked says whether the connection has asked manager, so a frame from it may reach the connection.
func (c *Conn) Asked(manager string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.managers[manager]
}

// Managers are the managers the connection asked: each is told when it goes (EventExtTerminalConnectionGone).
func (c *Conn) Managers() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.managers))
	for m := range c.managers {
		out = append(out, m)
	}
	return out
}

// Event reads a manager's EventExtTerminal for this hub: the connection it is for and the frame to queue there,
// stamped with the manager it came from. ok is false for anything to drop.
func Event(params json.RawMessage, hubID, manager string) (who extwire.UIPrincipal, frame []byte, ok bool) {
	if len(params) > MaxClientFrame+(16<<10) {
		return who, nil, false
	}
	var target extwire.ExtTerminalTarget
	if json.Unmarshal(params, &target) != nil || target.Who.Hub != hubID || !target.Event.Type.Valid() {
		return who, nil, false
	}
	ev := target.Event
	ev.Manager = manager
	raw, err := json.Marshal(ev)
	if err != nil || len(raw) > MaxClientFrame {
		return who, nil, false
	}
	return target.Who, raw, true
}
