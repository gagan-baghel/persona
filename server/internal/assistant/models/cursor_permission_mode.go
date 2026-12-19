package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Cursor default permission mode: stored per launcher under launchers.default_permission_modes (map agent/launcher
// key -> permission mode) and pushed to nodes via node.configure {"cursor_default_permission_mode": mode} on new
// connections (NodeConnectCalls) and whenever the user changes it in Settings › Launchers. Defaults to
// bypassPermissions so new Cursor sessions start without prompting on every tool call while existing sessions retain
// the mode they were created in.

const (
	LaunchersDefaultPermissionModesKey = "launchers.default_permission_modes"
	cursorDefaultPermissionModeField   = "cursor_default_permission_mode"
)

func normalizeCursorDefaultPermissionMode(mode string) (string, error) {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return proto.ModeBypass, nil
	}
	if !PermissionModeSupported("cursor", 0, mode) {
		return "", fmt.Errorf("unsupported Cursor permission mode: %s", mode)
	}
	return mode, nil
}

// CursorDefaultPermissionMode returns the configured default permission mode for new Cursor sessions
// (default: bypassPermissions).
func (c *Component) CursorDefaultPermissionMode(ctx context.Context) string {
	st := c.host.Store()
	if st == nil {
		return proto.ModeBypass
	}
	var saved map[string]string
	_, err := MemoSetting(ctx, st, LaunchersDefaultPermissionModesKey, &saved)
	if err != nil {
		return proto.ModeBypass
	}
	if mode := strings.TrimSpace(saved["cursor"]); mode != "" && PermissionModeSupported("cursor", 0, mode) {
		return mode
	}
	return proto.ModeBypass
}

// SetCursorDefaultPermissionMode validates, persists, and pushes the default permission mode for new Cursor sessions.
func (c *Component) SetCursorDefaultPermissionMode(ctx context.Context, mode string) (string, error) {
	normalized, err := normalizeCursorDefaultPermissionMode(mode)
	if err != nil {
		return "", err
	}
	st := c.host.Store()
	if st == nil {
		return "", errors.New("no database")
	}
	var saved map[string]string
	if _, err := st.Setting(ctx, LaunchersDefaultPermissionModesKey, &saved); err != nil {
		return "", err
	}
	if saved == nil {
		saved = map[string]string{}
	}
	saved["cursor"] = normalized
	if err := st.PutSetting(ctx, LaunchersDefaultPermissionModesKey, saved); err != nil {
		return "", err
	}
	c.InvalidateLauncherListCache("")
	c.pushCursorDefaultPermissionMode(ctx)
	return normalized, nil
}

// CursorDefaultPermissionModeNodeCall returns the node.configure call that informs machine of the configured
// default permission mode for new Cursor sessions.
func (c *Component) CursorDefaultPermissionModeNodeCall(ctx context.Context, machine string) (devicewire.NodeCall, bool) {
	if machine == "" {
		return devicewire.NodeCall{}, false
	}
	raw, err := json.Marshal(map[string]string{cursorDefaultPermissionModeField: c.CursorDefaultPermissionMode(ctx)})
	if err != nil {
		return devicewire.NodeCall{}, false
	}
	return devicewire.NodeCall{MachineID: machine, Method: "node.configure", Params: raw}, true
}

func (c *Component) pushCursorDefaultPermissionMode(ctx context.Context) {
	layer := c.host.DeviceLayer()
	if layer == nil {
		return
	}
	for _, d := range c.host.DeviceList(ctx) {
		if !d.Online || c.host.MachinePending(ctx, d.ID) {
			continue
		}
		machineID := d.ID
		go func() {
			c.cursorPushMu.Lock()
			defer c.cursorPushMu.Unlock()
			cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			call, ok := c.CursorDefaultPermissionModeNodeCall(cctx, machineID)
			if !ok {
				return
			}
			if _, err := layer.CallNode(cctx, call.MachineID, call.Method, call.Params); err != nil {
				c.host.Logf("[%s] cursor default permission mode configure: %v", call.MachineID, err)
			}
		}()
	}
}

func (c *Component) isCursorLauncher(ctx context.Context, name string) bool {
	if name == "cursor" {
		return true
	}
	for _, list := range c.discoveredSeenSnapshot(ctx) {
		for _, l := range list {
			if l.Name == name && l.Agent == "cursor" {
				return true
			}
		}
	}
	for _, m := range c.ZshrcLaunchers(ctx, false) {
		for _, l := range m.Launchers {
			if l.Name == name && l.Agent == "cursor" {
				return true
			}
		}
	}
	return false
}
