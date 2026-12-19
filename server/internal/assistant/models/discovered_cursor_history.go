package models

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// Cursor CLI history (docs/integrations/runtimes.md "Cursor CLI history"): a node reads the Cursor CLI conversations
// under ~/.cursor when an active Cursor launcher is present on that computer (core cursor-agent automatically once
// detected unless hidden in launchers.hidden, or an opted-in external Cursor wrapper under execution.discovered_opt_in).
// The manager tells it with node.configure {"cursor_history": bool}: right after a new connection (NodeConnectCalls)
// and whenever the opt-in changes (updateDiscoveredOptIn). A node never decides this itself; an older node ignores the
// field and keeps listing nothing.

// cursorHistoryField is the node.configure field (server/internal/node/cursor_history.go).
const cursorHistoryField = "cursor_history"

// cursorHistoryAllowed reports whether some active, unhidden Cursor launcher is present on the machine.
func (c *Component) cursorHistoryAllowed(ctx context.Context, machine string) bool {
	hidden := c.HiddenLaunchers(ctx)
	for _, l := range c.discoveredSeenSnapshot(ctx)[machine] {
		if l.Agent != "cursor" || slices.Contains(hidden, l.Name) {
			continue
		}
		if c.IsDiscoveredAllowed(ctx, machine, l) {
			return true
		}
	}
	return false
}

// CursorHistoryNodeCall is the node.configure call that turns the machine's Cursor CLI history on or off.
func (c *Component) CursorHistoryNodeCall(ctx context.Context, machine string) (devicewire.NodeCall, bool) {
	if machine == "" {
		return devicewire.NodeCall{}, false
	}
	raw, err := json.Marshal(map[string]bool{cursorHistoryField: c.cursorHistoryAllowed(ctx, machine)})
	if err != nil {
		return devicewire.NodeCall{}, false
	}
	return devicewire.NodeCall{MachineID: machine, Method: "node.configure", Params: raw}, true
}

// pushCursorHistory tells the online computers (only machine when it is not "") whether to list their Cursor CLI
// history, after the opt-in changed. A computer waiting to be confirmed gets nothing; one that misses it is told on
// its next connection.
func (c *Component) pushCursorHistory(ctx context.Context, machine string) {
	layer := c.host.DeviceLayer()
	if layer == nil {
		return
	}
	for _, d := range c.host.DeviceList(ctx) {
		if !d.Online || (machine != "" && d.ID != machine && !c.host.SameMachine(d.ID, machine)) || c.host.MachinePending(ctx, d.ID) {
			continue
		}
		go func() {
			// One push at a time, each with the opt-in as it is when it goes: two quick toggles never leave the
			// earlier value last.
			c.cursorPushMu.Lock()
			defer c.cursorPushMu.Unlock()
			// A fresh context: the request's may hold a memo of the opt-in from before a later change.
			cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			call, ok := c.CursorHistoryNodeCall(cctx, d.ID)
			if !ok {
				return
			}
			if _, err := layer.CallNode(cctx, call.MachineID, call.Method, call.Params); err != nil {
				c.host.Logf("[%s] cursor history configure: %v", call.MachineID, err)
			}
		}()
	}
}
