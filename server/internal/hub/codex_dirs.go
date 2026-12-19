package hub

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// Blocked Codex home directories per machine (#24650) are the manager's (devices/codexdirs.go): it keeps the patterns,
// answers GET /api/v1/machines/{mid}/codex-dirs and PUT …/codex-dirs/blocked, and hands them to the node, which keeps
// matching homes out of discovery, hooks, SQLite scans, its Codex inventory and session lists. The hub keeps the
// machine's Codex inventory (codex_inventory.go) and prunes it by the same patterns, read from the same settings row,
// so a report from an older node or the inventory handed back on reconnect never brings a blocked home back. The
// machine's default ~/.codex / legacy_home is never blocked.

func codexDirsBlockedKey(machine string) string { return "codex_dirs_blocked/" + machine }

func (m *Machine) nodeHome() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.info.Home
}

// blockedCodexDirs are the machine's blocked patterns as the manager keeps them (nil when there are none or the read
// failed), for pruning the hub's inventory.
func (m *Machine) blockedCodexDirs(ctx context.Context) []string {
	if m.hub.store == nil {
		return nil
	}
	var out []string
	_, _ = m.hub.store.Setting(ctx, codexDirsBlockedKey(m.cfg.ID), &out)
	return proto.CleanCodexDirPatterns(out)
}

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

func pruneCodexConfigForBlocked(cfg proto.CodexConfig, nodeHome string, blocked []string) proto.CodexConfig {
	if len(blocked) == 0 {
		return cfg
	}
	isBlocked := func(dir string) bool {
		if dir == "" || codexPathIsDefault(dir, cfg.LegacyHome, nodeHome) {
			return false
		}
		return proto.CodexDirBlocked(dir, nodeHome, blocked)
	}
	if len(cfg.Homes) > 0 {
		cfg.Homes = slices.DeleteFunc(slices.Clone(cfg.Homes), isBlocked)
	}
	if len(cfg.Servers) > 0 {
		prunedServers := map[string]bool{}
		cfg.Servers = slices.DeleteFunc(slices.Clone(cfg.Servers), func(s proto.CodexServer) bool {
			if isBlocked(s.Home) {
				prunedServers[s.ID] = true
				return true
			}
			return false
		})
		if len(prunedServers) > 0 && len(cfg.Joined) > 0 {
			joined := make(map[string]string, len(cfg.Joined))
			for sid, inst := range cfg.Joined {
				if !prunedServers[inst] {
					joined[sid] = inst
				}
			}
			cfg.Joined = joined
		}
	}
	return cfg
}

// codexDirsState is what GET /api/v1/machines/{mid}/codex-dirs answers (the manager's, codexdirs.go there).
type codexDirsState struct {
	Dirs    []proto.CodexDir `json:"dirs"`
	Blocked []string         `json:"blocked"`
	Home    string           `json:"home,omitempty"`
	Live    bool             `json:"live"`
}

func (m *Machine) codexDirsState(ctx context.Context) codexDirsState {
	var st codexDirsState
	if err := m.hub.managerHTTP(ctx, m.hub.machineOwner(m.cfg.ID), http.MethodGet, "/api/v1/machines/"+m.cfg.ID+"/codex-dirs", nil, &st); err != nil {
		m.hub.logf("[%s] codex dirs: %v", m.cfg.ID, err)
	}
	return st
}

// readBlockedCodexDirs is codexDirsState's Blocked with the error, for changing the list: a failed read is not "none
// blocked", or the PUT that follows would replace every pattern with just the one changed.
func (m *Machine) readBlockedCodexDirs(ctx context.Context) ([]string, error) {
	var st codexDirsState
	if err := m.hub.managerHTTP(ctx, m.hub.machineOwner(m.cfg.ID), http.MethodGet, "/api/v1/machines/"+m.cfg.ID+"/codex-dirs", nil, &st); err != nil {
		return nil, fmt.Errorf("read blocked codex dirs: %w", err)
	}
	return st.Blocked, nil
}

func (m *Machine) setBlockedCodexDirs(ctx context.Context, patterns []string) error {
	return m.hub.managerHTTP(ctx, m.hub.machineOwner(m.cfg.ID), http.MethodPut, "/api/v1/machines/"+m.cfg.ID+"/codex-dirs/blocked",
		map[string]any{"blocked": patterns}, nil)
}
