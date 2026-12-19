package mcpcatalog

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// PersonaToolPrefix is the canonical MCP tool name prefix negotiated by current nodes.
const PersonaToolPrefix = "mcp__persona__"

// DefaultRebuildCooldown bounds repeated process restarts for one conversation whose
// startup catalog keeps reporting no Persona tools. The first rebuild is immediate;
// later attempts wait this long while the missing state persists.
const DefaultRebuildCooldown = 10 * time.Minute

// HasPersonaTool reports whether a startup tool list contains any Persona MCP tool.
// Other MCP server names and ordinary built-in tools do not count.
func HasPersonaTool(tools []string) bool {
	return slices.ContainsFunc(tools, func(name string) bool {
		return strings.HasPrefix(name, PersonaToolPrefix)
	})
}

// DiffTools returns the names present in current but not before, and vice versa, in
// their input order. Both lists are the sorted startup snapshots the node keeps.
func DiffTools(before, current []string) (added, gone []string) {
	for _, name := range current {
		if !slices.Contains(before, name) {
			added = append(added, name)
		}
	}
	for _, name := range before {
		if !slices.Contains(current, name) {
			gone = append(gone, name)
		}
	}
	return added, gone
}

type missingState struct {
	tried bool
	last  time.Time
}

// MissingGuard remembers conversations whose latest eligible startup advertised no
// Persona MCP tool. Its zero value is ready for use. A healthy or ineligible startup
// clears the entry; a persistent missing entry permits at most one rebuild per cooldown.
type MissingGuard struct {
	mu       sync.Mutex
	missing  map[string]missingState
	now      func() time.Time
	cooldown time.Duration
}

// Observe records the startup result for id. eligible is false for guests and for
// tool-disabled/resume-without-tools launches, where an empty Persona set is expected.
// It returns true only when this observation newly marks the conversation missing, so
// the caller can warn once per incident rather than on every Claude init line.
func (g *MissingGuard) Observe(id string, tools []string, eligible bool) bool {
	if !eligible || HasPersonaTool(tools) {
		g.mu.Lock()
		delete(g.missing, id)
		g.mu.Unlock()
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.missing[id]; ok {
		return false
	}
	if g.missing == nil {
		g.missing = make(map[string]missingState)
	}
	g.missing[id] = missingState{}
	return true
}

// RebuildPending reports whether the next idle send should reuse the stale-catalog restart
// path. It is a pure peek: an aborted or busy send does not consume the cooldown. The caller
// invokes MarkRebuildAttempted only once it is committed to replacing the process.
func (g *MissingGuard) RebuildPending(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.missing[id]
	if !ok {
		return false
	}
	if !state.tried {
		return true
	}
	return g.nowLocked().Sub(state.last) >= g.cooldownLocked()
}

// MarkRebuildAttempted consumes the current rebuild opportunity after the caller has
// passed every busy/detach/delivery guard and is about to stop the process. A later
// startup that still lacks Persona tools then waits for the cooldown before another try.
func (g *MissingGuard) MarkRebuildAttempted(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.missing[id]
	if !ok {
		return
	}
	state.tried = true
	state.last = g.nowLocked()
	g.missing[id] = state
}

func (g *MissingGuard) nowLocked() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

func (g *MissingGuard) cooldownLocked() time.Duration {
	if g.cooldown > 0 {
		return g.cooldown
	}
	return DefaultRebuildCooldown
}
