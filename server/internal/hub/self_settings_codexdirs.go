package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// persona_settings agents.blocked_codex_dirs: the Codex home directories (CODEX_HOME) kept out of Agents, per
// machine (codex_dirs.go, #24650). Same as PUT /api/v1/machines/{mid}/codex-dirs/blocked.

func (h *Hub) blockedCodexDirsSetting() selfSetting {
	return selfSetting{
		key:   "agents.blocked_codex_dirs",
		title: i18n.T(h.userLang(), "hub-self_settings_codexdirs.title"),
		about: "per machine, Codex home directories (CODEX_HOME) kept out of Agents: " +
			"not discovered, not remembered in codex_inventory, not hooked, not scanned with sqlite3, their sessions not listed " +
			"(for automations that run codex with ephemeral CODEX_HOME directories). get lists each machine's directories and patterns",
		value: `add: {"machine": machine id, "pattern": a path or glob starting with /, ~/ or * (~ is that machine's home) or, on ` +
			`Windows, with a drive or share (C:\…, \\server\share\…), e.g. "~/multica_workspaces_*/**/codex-home"}; remove: "<machine id>:<pattern>"`,
		get: h.getBlockedCodexDirs, add: h.addBlockedCodexDir, remove: h.removeBlockedCodexDir,
	}
}

func (h *Hub) getBlockedCodexDirs(ctx context.Context) (string, error) {
	var b strings.Builder
	for _, m := range h.machinesNow() {
		st := m.codexDirsState(ctx)
		fmt.Fprintf(&b, "%s (%s): blocked %s\n", m.cfg.ID, m.name(), orNone(strings.Join(st.Blocked, ", ")))
		for _, d := range st.Dirs {
			state := "listed"
			switch {
			case d.Default:
				state = "default, never blocked"
			case d.Blocked:
				state = "blocked"
			}
			fmt.Fprintf(&b, "  - %s (%s; %d sessions, %d running)\n", d.Path, state, d.Sessions, d.Running)
		}
	}
	if b.Len() == 0 {
		return "No machines.", nil
	}
	return b.String(), nil
}

func (h *Hub) addBlockedCodexDir(ctx context.Context, v json.RawMessage) (*selfChange, error) {
	var a struct {
		Machine string `json:"machine"`
		Pattern string `json:"pattern"`
	}
	if err := json.Unmarshal(v, &a); err != nil {
		return nil, errors.New(`value must be {"machine", "pattern"}`)
	}
	m := h.localMachine(a.Machine)
	if m == nil {
		return nil, fmt.Errorf("no machine %q", a.Machine)
	}
	p := strings.TrimSuffix(strings.TrimSpace(a.Pattern), "/")
	if len(proto.CleanCodexDirPatterns([]string{p})) == 0 || !proto.ValidCodexDirPattern(p) {
		return nil, fmt.Errorf("bad pattern %q: a path or glob starting with /, ~/ or * (on Windows also a drive or share: C:\\…, \\\\server\\share\\…)", a.Pattern)
	}
	now, err := m.readBlockedCodexDirs(ctx)
	if err != nil {
		return nil, err
	}
	if slices.Contains(now, p) {
		return &selfChange{summary: p + " is already blocked on " + m.cfg.ID + "."}, nil
	}
	return &selfChange{
		summary: i18n.T(h.userLang(), "hub-self_settings_codexdirs.block", i18n.Args{"machine": m.settingComputerName(), "path": p}),
		apply: func(ctx context.Context, _ map[string]string) (string, error) {
			now, err := m.readBlockedCodexDirs(ctx)
			if err != nil {
				return "", err
			}
			if !slices.Contains(now, p) {
				now = append(now, p)
			}
			if err := m.setBlockedCodexDirs(ctx, now); err != nil {
				return "", err
			}
			return "Blocked " + p + " on " + m.cfg.ID + ".", nil
		},
	}, nil
}

func (h *Hub) removeBlockedCodexDir(ctx context.Context, id string) (*selfChange, error) {
	mid, p, ok := strings.Cut(id, ":")
	m := h.localMachine(strings.TrimSpace(mid))
	if !ok || m == nil {
		return nil, fmt.Errorf("remove takes \"<machine id>:<pattern>\", got %q", id)
	}
	p = strings.TrimSuffix(strings.TrimSpace(p), "/")
	now, err := m.readBlockedCodexDirs(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(now, p) {
		return nil, fmt.Errorf("%s is not blocked on %s (get lists the patterns)", p, m.cfg.ID)
	}
	return &selfChange{
		summary: i18n.T(h.userLang(), "hub-self_settings_codexdirs.unblock", i18n.Args{"machine": m.settingComputerName(), "path": p}),
		apply: func(ctx context.Context, _ map[string]string) (string, error) {
			now, err := m.readBlockedCodexDirs(ctx)
			if err != nil {
				return "", err
			}
			rest := slices.DeleteFunc(now, func(s string) bool { return s == p })
			if err := m.setBlockedCodexDirs(ctx, rest); err != nil {
				return "", err
			}
			return "Unblocked " + p + " on " + m.cfg.ID + ".", nil
		},
	}, nil
}
