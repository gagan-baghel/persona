package nodekit

import (
	"sync"
	"time"
)

// FoldGrantTable is the node process-memory "session × original tool name"
// grant table for folded MCP tool calls (#23568).
//
// When a Claude Code Agent's PermissionRequest card for the
// persona_tool_call / persona_call meta-tool is answered "Always", the grant is
// recorded here under the INNER original tool name (for example mail_send),
// never under the meta-tool name. A later meta-call wrapping the same inner
// name is allowed by the hook directly; a call wrapping a different inner name
// still reaches the phone as its own card. The hook never writes an addRules
// rule for persona_tool_call, so an "Always" answer cannot wildcard every
// folded tool.
//
// The table is memory-only: it is never serialized, never written into the
// shared mcp.json or Claude's settings, and it dies with the node process.
// ClearSession drops one conversation's grants when that session is cleared or
// retired; the bounded stale eviction keeps a long-lived resident node from
// accumulating records for sessions that never return.
const (
	// foldGrantMaxSessions bounds tracked sessions, mirroring hookTurns.
	foldGrantMaxSessions = 512
	// foldGrantMaxNames bounds the granted original names per session. Each
	// grant comes from an explicit "Always" card answer, so the bound is generous;
	// when it is reached a new grant is skipped and the next call asks again
	// (fail closed rather than dropping an existing grant).
	foldGrantMaxNames = 256
	// foldGrantStale is how long a session with no grant activity is retained.
	foldGrantStale = 7 * 24 * time.Hour
)

// FoldGrantTable is safe for concurrent use by hook goroutines. The zero value
// is ready to use (a Node embeds it by value).
type FoldGrantTable struct {
	mu       sync.Mutex
	sessions map[string]map[string]struct{}
	touched  map[string]time.Time
}

// Grant records that sessionID may call innerName through a fold meta-tool
// without another card.
func (g *FoldGrantTable) Grant(sessionID, innerName string) {
	if g == nil || sessionID == "" || innerName == "" {
		return
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sessions == nil {
		g.sessions = make(map[string]map[string]struct{})
		g.touched = make(map[string]time.Time)
	}
	names := g.sessions[sessionID]
	if names == nil {
		if len(g.sessions) >= foldGrantMaxSessions {
			g.evictStaleLocked(now)
		}
		if len(g.sessions) >= foldGrantMaxSessions {
			g.evictOldestLocked()
		}
		names = make(map[string]struct{})
		g.sessions[sessionID] = names
	}
	if _, exists := names[innerName]; !exists && len(names) >= foldGrantMaxNames {
		return // fail closed: the next call for this new name asks again
	}
	names[innerName] = struct{}{}
	g.touched[sessionID] = now
}

// Allow reports whether sessionID has an "Always" grant for innerName.
func (g *FoldGrantTable) Allow(sessionID, innerName string) bool {
	if g == nil || sessionID == "" || innerName == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	names := g.sessions[sessionID]
	if names == nil {
		return false
	}
	_, ok := names[innerName]
	if ok {
		g.touched[sessionID] = time.Now()
	}
	return ok
}

// ClearSession drops every grant for one session (session clear/retire/exit).
// It is safe to call for an unknown session.
func (g *FoldGrantTable) ClearSession(sessionID string) {
	if g == nil || sessionID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.sessions, sessionID)
	delete(g.touched, sessionID)
}

// Clear drops every grant (tests and node shutdown).
func (g *FoldGrantTable) Clear() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sessions = nil
	g.touched = nil
}

// Len reports the number of tracked sessions (tests).
func (g *FoldGrantTable) Len() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.sessions)
}

// Names returns a copy of the granted inner names for one session (tests).
func (g *FoldGrantTable) Names(sessionID string) []string {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	names := g.sessions[sessionID]
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	return out
}

// evictStaleLocked removes sessions quiet for longer than foldGrantStale.
func (g *FoldGrantTable) evictStaleLocked(now time.Time) {
	for id, at := range g.touched {
		if now.Sub(at) > foldGrantStale {
			delete(g.sessions, id)
			delete(g.touched, id)
		}
	}
}

// evictOldestLocked removes the least recently touched session.
func (g *FoldGrantTable) evictOldestLocked() {
	var oldestID string
	var oldestAt time.Time
	for id, at := range g.touched {
		if oldestID == "" || at.Before(oldestAt) {
			oldestID, oldestAt = id, at
		}
	}
	if oldestID != "" {
		delete(g.sessions, oldestID)
		delete(g.touched, oldestID)
	}
}
