package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Blocked Codex home directories per machine (node/codexdirs.go, #24650), parallel to claudedirs.go: the patterns of
// CODEX_HOME directories the user keeps out of Persona on that machine. The node keeps matching homes out of discovery,
// hooks, SQLite scans, its Codex inventory and session lists; the machine's default ~/.codex (or legacy_home) is never
// blocked. The hub keeps the machine's Codex inventory (hub/codex_inventory.go) and prunes it by the same patterns,
// which it reads from the same settings row.

// codexDirsBlockedKey is where the patterns are kept; the hub kept them under the same key before they were the
// manager's (#25688), so those saved then still apply.
func codexDirsBlockedKey(machine string) string { return "codex_dirs_blocked/" + machine }

// codexInventoryKey is the Codex inventory the hub keeps for the machine (hub/codex_inventory.go): the homes the node
// last reported, which the directory list shows while the node is offline.
func codexInventoryKey(machine string) string { return "codex_inventory/" + machine }

func (m *Machine) blockedCodexDirs(ctx context.Context) []string {
	out, _ := m.readBlockedCodexDirs(ctx)
	return out
}

// blockedCodexDirsParam is node.configure's codex_dirs_blocked: [] when none are blocked (clears the node's
// blocklist when lifting the last pattern), nil (null on the wire) when the store read failed (the node keeps its
// persisted blocklist).
func (m *Machine) blockedCodexDirsParam(ctx context.Context) []string {
	out, err := m.readBlockedCodexDirs(ctx)
	if err != nil {
		m.d.logf("[%s] blocked codex dirs for the node: %v (the node keeps its blocked directories)", m.cfg.ID, err)
		return nil
	}
	if out == nil {
		return []string{}
	}
	return out
}

// readBlockedCodexDirs is blockedCodexDirs with the read error.
func (m *Machine) readBlockedCodexDirs(ctx context.Context) ([]string, error) {
	if m.d.opts.Store == nil {
		return nil, nil
	}
	var out []string
	_, err := m.d.opts.Store.Setting(ctx, codexDirsBlockedKey(m.cfg.ID), &out)
	return proto.CleanCodexDirPatterns(out), err
}

// setBlockedCodexDirs keeps the machine's blocked Codex directory patterns and hands them to its node at once, which
// prunes its inventory and reports it again (node/codexdirs.go), so the hub's copy loses the blocked homes too.
func (m *Machine) setBlockedCodexDirs(ctx context.Context, patterns []string) error {
	if m.d.opts.Store == nil {
		return errors.New("no database")
	}
	patterns = proto.CleanCodexDirPatterns(patterns)
	for _, p := range patterns {
		if !proto.ValidCodexDirPattern(p) {
			return fmt.Errorf("%w %q: a path or glob starting with /, ~/ or * (on Windows also a drive or share: C:\\…, \\\\server\\share\\…)", errBadPattern, p)
		}
	}
	if err := m.d.opts.Store.PutSetting(ctx, codexDirsBlockedKey(m.cfg.ID), patterns); err != nil {
		return err
	}
	m.d.logf("[%s] blocked codex dirs: %v", m.cfg.ID, patterns)
	m.reconfigureCodexDirs(ctx)
	return nil
}

// reconfigureCodexDirs hands an online node its blocked Codex directory patterns again. Offline, the next connection
// does it (configureNode). m.call adds the Claude directories to the node.configure (withClaudeDirs).
func (m *Machine) reconfigureCodexDirs(ctx context.Context) {
	m.mu.Lock()
	online := m.peer != nil
	m.mu.Unlock()
	if !online {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	blocked := m.blockedCodexDirsParam(ctx)
	if blocked == nil {
		return
	}
	if err := m.call(ctx, "node.configure", map[string]any{"codex_dirs_blocked": blocked}, nil); err != nil {
		m.d.logf("[%s] configure codex dirs: %v", m.cfg.ID, err)
	}
}

// codexPathIsDefault: dir is the machine's default Codex home (its legacy_home or ~/.codex), which is never blocked.
func codexPathIsDefault(dir, legacyHome, nodeHome string) bool {
	if dir == "" {
		return false
	}
	clean := filepath.Clean(proto.ExpandHome(dir, nodeHome))
	if legacyHome != "" && clean == filepath.Clean(proto.ExpandHome(legacyHome, nodeHome)) {
		return true
	}
	if nodeHome != "" && clean == filepath.Clean(filepath.Join(nodeHome, ".codex")) {
		return true
	}
	return clean == filepath.Clean("~/.codex")
}

// codexDirsState is what GET /api/v1/machines/{mid}/codex-dirs answers: the machine's Codex home directories
// (blocked ones marked) and the blocked patterns.
type codexDirsState struct {
	Dirs    []proto.CodexDir `json:"dirs"`
	Blocked []string         `json:"blocked"`
	Home    string           `json:"home,omitempty"`
	Live    bool             `json:"live"`
}

// codexDirsState lists the node's Codex homes (codex.dirs.list) and the configured ones; while the node is offline, the
// homes the hub's inventory last kept stand in for its list.
func (m *Machine) codexDirsState(ctx context.Context) codexDirsState {
	blocked, home := m.blockedCodexDirs(ctx), m.nodeHome()
	if blocked == nil {
		blocked = []string{}
	}
	st := codexDirsState{Blocked: blocked, Home: home, Dirs: []proto.CodexDir{}}
	var res struct {
		Dirs []proto.CodexDir `json:"dirs"`
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := m.call(cctx, "codex.dirs.list", map[string]any{}, &res); err == nil && res.Dirs != nil {
		st.Dirs, st.Live = res.Dirs, true
	}
	has := func(d string) bool {
		clean := filepath.Clean(proto.ExpandHome(d, home))
		return slices.ContainsFunc(st.Dirs, func(c proto.CodexDir) bool {
			return c.Path == d || filepath.Clean(proto.ExpandHome(c.Path, home)) == clean
		})
	}
	var stored proto.CodexConfig
	if m.d.opts.Store != nil {
		_, _ = m.d.opts.Store.Setting(ctx, codexInventoryKey(m.cfg.ID), &stored)
	}
	add := func(d, source string, isDef bool) {
		if d != "" && !has(d) {
			st.Dirs = append(st.Dirs, proto.CodexDir{
				Path:    d,
				Default: isDef,
				Source:  source,
				Blocked: !isDef && proto.CodexDirBlocked(d, home, blocked),
			})
		}
	}
	if !st.Live && stored.LegacyHome != "" {
		add(stored.LegacyHome, "default", true)
	}
	for _, d := range m.cfg.CodexHomes {
		add(d, "config", codexPathIsDefault(d, stored.LegacyHome, home))
	}
	if !st.Live {
		for _, d := range stored.Homes {
			add(d, "found", codexPathIsDefault(d, stored.LegacyHome, home))
		}
	}
	for i := range st.Dirs {
		d := &st.Dirs[i]
		if slices.ContainsFunc(m.cfg.CodexHomes, func(ch string) bool {
			return ch == d.Path || filepath.Clean(proto.ExpandHome(ch, home)) == filepath.Clean(proto.ExpandHome(d.Path, home))
		}) && !d.Default {
			d.Source = "config"
		}
		if d.Default || codexPathIsDefault(d.Path, stored.LegacyHome, home) {
			d.Default, d.Blocked, d.BlockedBy = true, false, ""
			continue
		}
		d.BlockedBy = proto.CodexDirBlockedBy(d.Path, home, blocked)
		d.Blocked = d.BlockedBy != "" || (st.Live && d.Blocked)
	}
	return st
}

// getCodexDirs answers GET /api/v1/machines/{mid}/codex-dirs; only a full device may read it.
func (d *Devices) getCodexDirs(w http.ResponseWriter, r *http.Request, m *Machine) {
	if !fullRole(r) {
		writeErrCode(w, http.StatusForbidden, proto.CodeReadOnly, i18n.Err("devices-api.codex_dirs_read_only"))
		return
	}
	writeJSON(w, m.codexDirsState(r.Context()))
}

// putCodexDirsBlocked answers PUT /api/v1/machines/{mid}/codex-dirs/blocked {"blocked": [...]}: the patterns replace
// the machine's whole list; only a full device may change it.
func (d *Devices) putCodexDirsBlocked(w http.ResponseWriter, r *http.Request, m *Machine) {
	if !fullRole(r) {
		writeErrCode(w, http.StatusForbidden, proto.CodeReadOnly, i18n.Err("devices-api.codex_dirs_read_only"))
		return
	}
	var in struct {
		Blocked []string `json:"blocked"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("bad body: %w", err))
		return
	}
	if err := m.setBlockedCodexDirs(r.Context(), in.Blocked); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errBadPattern) {
			code = http.StatusBadRequest
		}
		writeErr(w, code, err)
		return
	}
	writeJSON(w, m.codexDirsState(r.Context()))
}
