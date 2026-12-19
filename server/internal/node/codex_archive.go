package node

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/node/nodekit"
)

// resolveCodexRolloutPath checks path and, when a .jsonl path is missing on disk, its compressed .jsonl.zst
// counterpart before falling back to a rollout directory lookup.
func resolveCodexRolloutPath(path string, pass *codexListPass) (string, error) {
	path = stripWinExtendedPath(path)
	if path == "" {
		return "", os.ErrNotExist
	}
	if _, err := pass.pathPresence(path); err == nil {
		return path, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if strings.HasSuffix(path, ".jsonl") {
		zst := path + ".zst"
		if _, err := pass.pathPresence(zst); err == nil {
			return zst, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return "", os.ErrNotExist
}

// The registry remembers routing identities, not whether a conversation is still
// listed. Reconcile moved rollouts before consulting stale Desktop/remote caches.
// Keep archived transcripts addressable by ID without advertising them as agents.
// pass (codexListPass) shares the rollout lookup and each directory's resolved path for the threads beside it.
func (n *Node) listedCodexSource(id string, src codexSource, pass *codexListPass) (codexSource, bool) {
	origPath := src.path
	if src.path != "" {
		if !pass.rolloutReadReady(src.home) {
			return src, false
		}
		resolved, err := resolveCodexRolloutPath(src.path, pass)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				n.logf("codex inventory: stat %s: %v", src.thread, err)
				return src, true
			}
			src.path = rolloutPathIn(src.home, src.thread, pass)
		} else {
			src.path = resolved
		}
	} else {
		src.path = rolloutPathIn(src.home, src.thread, pass)
	}
	if pass.homeUnavailable(src.home) {
		return src, false
	}
	// A missed path during refresh is inconclusive. Keep the registry path for revalidation on the next pass.
	if src.path != origPath && (src.path != "" || !pass.refreshingRollouts(src.home)) {
		n.cacheCodexSourcePath(id, origPath, src.path)
	}
	if n.codexSourceArchived(id, src, pass) {
		return src, false
	}
	if src.path != "" {
		return src, true
	}
	// A live app-server thread may not have written a rollout yet. A remembered
	// identity alone (after deletion or disconnection) is not an offline session.
	if _, _, err := n.codexOwner(id); err != errCodexNoOwner {
		return src, true
	}
	// Nor is one without a rollout, unless the Codex App's sidebar lists it and its database has it (codex_appdb.go).
	_, app := codexAppThreadOfIn(src, pass)
	return src, app
}

// codexPathArchived reports whether path lies directly inside home's archived_sessions directory.
// It compares directory identity via os.SameFile (reusing parent stats already recorded in pass)
// before falling back to pass.realPath, avoiding per-directory EvalSymlinks walks across
// sessions/YYYY/MM/DD on every 1s list pass while still resolving symlinked home aliases.
func codexPathArchived(home, path string, pass *codexListPass) bool {
	if path == "" || home == "" {
		return false
	}
	archivedDir := filepath.Join(home, "archived_sessions")
	var dir string
	if nodekit.CleanAbsolutePollPath(path) {
		dir = nodekit.PollParentDir(path)
	} else {
		dir = filepath.Dir(path)
	}
	if dir == archivedDir {
		return true
	}
	archivedInfo, archivedErr := pass.stat(archivedDir)
	if archivedErr == nil {
		if dirInfo, err := pass.stat(dir); err == nil {
			return os.SameFile(dirInfo, archivedInfo)
		}
	} else if errors.Is(archivedErr, os.ErrNotExist) {
		if _, err := pass.stat(dir); err == nil {
			return false
		}
	}
	return pass.realPath(dir) == archivedDir
}

// codexSourceArchived reports whether Codex has archived src (rollout moved to archived_sessions,
// state_*.sqlite archived != 0, or app-server thread/archived notification).
func (n *Node) codexSourceArchived(id string, src codexSource, pass *codexListPass) bool {
	if codexPathArchived(src.home, src.path, pass) {
		return true
	}
	if pass.archivedInDB(src.home, src.thread) {
		return true
	}
	if _, t, err := n.codexOwner(id); err == nil && t.archived {
		return true
	}
	return false
}

// codexSessionArchived reports whether Codex has archived session id without blocking on unavailable homes.
func (n *Node) codexSessionArchived(id string, pass *codexListPass) bool {
	if _, t, err := n.codexOwner(id); err == nil && t.archived {
		return true
	}
	var home, thread, path string
	if n.codices != nil {
		if src, known := n.codexSource(id); known {
			home, thread, path = src.home, src.thread, src.path
		}
	}
	if home == "" {
		home = canonicalCodexHomeIn(n.codexHome(), n.home, pass)
		thread = id
	}
	if home == "" || pass.homeUnavailable(home) {
		return false
	}
	if pass.archivedInDB(home, thread) {
		return true
	}
	if path != "" {
		if resolved, err := resolveCodexRolloutPath(path, pass); err == nil {
			path = resolved
		} else {
			path = rolloutPathIn(home, thread, pass)
		}
	} else {
		path = rolloutPathIn(home, thread, pass)
	}
	return codexPathArchived(home, path, pass)
}
