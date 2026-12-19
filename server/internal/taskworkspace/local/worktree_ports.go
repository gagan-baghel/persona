package local

// Ports for a worktree's dev servers (#23209, docs/integrations/terminal.md "Ports for a worktree's dev servers"):
// Agents working in parallel worktrees of one repository all start their dev servers on the framework defaults
// (3000, 5173, 8000…), so the second fails, or talks to the first one's server. Borrowing Worktrunk's hash_port, each
// linked worktree gets a block of WorktreePortBlockSize ports of its own in [WorktreePortFirst, WorktreePortLast],
// below the Linux (32768+) and macOS (49152+) ephemeral ranges and clear of the hub's default ports. The block is
// derived from the worktree's branch (a task's task/<todo id>), or its path when detached, so a restart, a resume or
// another Agent in the same worktree gets the same ports.
//
// A hash alone collides now and then (1,000 blocks: about 4% for ten worktrees), so the repository's worktrees are
// taken together: in the order of their keys, each takes its own hash's block or the next free one. Given the same
// worktrees the answer never changes. Its one limit: a new worktree whose key sorts before an existing one's and lands
// on its block takes that block for later starts; Agents already running keep the environment they started with.
//
// The main checkout, a folder outside any repository, a bare repository or a git failure get no block: their
// programs keep their defaults.

import (
	"context"
	"hash/fnv"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	WorktreePortFirst     = 20000
	WorktreePortBlockSize = 10
	worktreePortBlocks    = 1000 // blocks in the range: 20000-29999
	WorktreePortLast      = WorktreePortFirst + worktreePortBlocks*WorktreePortBlockSize - 1
	worktreePortTimeout   = 2 * time.Second // the git calls behind one answer, so a start is never held up long
)

// worktreePortSlot is key's own block number in [0, worktreePortBlocks): FNV-1a 64 of the key.
func worktreePortSlot(key string) int {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum64() % worktreePortBlocks)
}

// AssignWorktreePortSlots gives each key a block number no other key has: in key order, the key's own block
// (worktreePortSlot) or, when an earlier key has it, the next free one (wrapping). The answer depends only on the set
// of keys, never on their order. At most worktreePortBlocks keys get one.
func AssignWorktreePortSlots(keys []string) map[string]int {
	sorted := slices.Clone(keys)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	taken := map[int]bool{}
	out := make(map[string]int, len(sorted))
	for _, k := range sorted {
		if len(taken) == worktreePortBlocks {
			break
		}
		slot := worktreePortSlot(k)
		for taken[slot] {
			slot = (slot + 1) % worktreePortBlocks
		}
		taken[slot] = true
		out[k] = slot
	}
	return out
}

// WorktreePortBase is the first port of block slot.
func WorktreePortBase(slot int) int {
	return WorktreePortFirst + slot*WorktreePortBlockSize
}

// WorktreePortRange is "first-last" of the block starting at base.
func WorktreePortRange(base int) string {
	return strconv.Itoa(base) + "-" + strconv.Itoa(base+WorktreePortBlockSize-1)
}

// listedWorktree is one entry of `git worktree list --porcelain`: its folder and its key (the branch's short name,
// or the folder when detached).
type listedWorktree struct {
	path, key string
	bare      bool
}

// ParseWorktreeList reads `git worktree list --porcelain`; the main checkout (or the bare repository) comes first.
func ParseWorktreeList(out string) []listedWorktree {
	var list []listedWorktree
	for _, block := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n\n") {
		var w listedWorktree
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "worktree "):
				w.path = strings.TrimPrefix(line, "worktree ")
			case strings.HasPrefix(line, "branch "):
				w.key = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
			case line == "bare":
				w.bare = true
			}
		}
		if w.path == "" {
			continue
		}
		if w.key == "" {
			w.key = w.path
		}
		list = append(list, w)
	}
	return list
}

// WorktreePortFor is the first port of the block of the linked worktree whose folder is top, among the worktrees
// list names; false for the main checkout, a bare repository or a folder the list does not name.
func WorktreePortFor(list []listedWorktree, top string) (int, bool) {
	if len(list) < 2 || top == "" {
		return 0, false
	}
	top = realPath(filepath.Clean(top))
	keys := make([]string, 0, len(list)-1)
	own := ""
	for i, w := range list {
		if i == 0 || w.bare {
			if realPath(filepath.Clean(filepath.FromSlash(w.path))) == top {
				return 0, false // the main checkout keeps the defaults
			}
			continue
		}
		keys = append(keys, w.key)
		if realPath(filepath.Clean(filepath.FromSlash(w.path))) == top {
			own = w.key
		}
	}
	if own == "" {
		return 0, false
	}
	slot, ok := AssignWorktreePortSlots(keys)[own]
	if !ok {
		return 0, false
	}
	return WorktreePortBase(slot), true
}

// WorktreePort is the first port of the block of the linked worktree dir is in; false when dir is in none (see the
// top of this file).
func WorktreePort(ctx context.Context, dir string) (int, bool) {
	if dir == "" || !filepath.IsAbs(dir) {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, worktreePortTimeout)
	defer cancel()
	top, err := Git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(top) == "" {
		return 0, false
	}
	top = filepath.FromSlash(strings.TrimSpace(top))
	out, err := Git(ctx, top, "worktree", "list", "--porcelain")
	if err != nil {
		return 0, false
	}
	return WorktreePortFor(ParseWorktreeList(out), top)
}

// WorktreePortEnv is what a start tab's shell in dir is given for its dev servers ("KEY=VALUE"): PERSONA_PORT and
// PORT, the block's first port, and PERSONA_PORT_RANGE, the whole block; nil outside a linked worktree.
func WorktreePortEnv(ctx context.Context, dir string) []string {
	base, ok := WorktreePort(ctx, dir)
	if !ok {
		return nil
	}
	p := strconv.Itoa(base)
	return []string{"PERSONA_PORT=" + p, "PERSONA_PORT_RANGE=" + WorktreePortRange(base), "PORT=" + p}
}
