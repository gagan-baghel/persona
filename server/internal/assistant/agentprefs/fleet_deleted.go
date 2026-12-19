package agentprefs

import (
	"maps"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ---- hub-deleted sessions (#21216) ----

// SetHubDeleted stores the hub's session deletion notes (from Hello.DeletedSessions or fleet.deleted_sessions).
// Returns true when the stored map changed.
func (c *Component) SetHubDeleted(d assistantwire.DeletedSessions) bool {
	next := make(map[string]map[string]time.Time)
	for _, entry := range d.Sessions {
		mid, sid := string(entry.MachineID), string(entry.SessionID)
		if mid == "" || sid == "" {
			continue
		}
		if next[mid] == nil {
			next[mid] = map[string]time.Time{}
		}
		next[mid][sid] = entry.DeletedAt
	}
	c.deletedMu.Lock()
	defer c.deletedMu.Unlock()
	if hubDeletedEqual(c.hubDeleted, next) {
		return false
	}
	c.hubDeleted = next
	return true
}

func hubDeletedEqual(a, b map[string]map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for mid, am := range a {
		bm, ok := b[mid]
		if !ok || !maps.EqualFunc(am, bm, time.Time.Equal) {
			return false
		}
	}
	return true
}

// hubDeletedAt returns the read-only deletion map for machine (nil when none).
func (c *Component) hubDeletedAt(machine string) map[string]time.Time {
	c.deletedMu.RLock()
	defer c.deletedMu.RUnlock()
	return c.hubDeleted[machine]
}

// SessionHiddenByHubDeletion reports whether row is currently hidden by a hub sessions.deleted note.
func (c *Component) SessionHiddenByHubDeletion(machine string, row proto.Session) bool {
	del := c.hubDeletedAt(machine)
	return len(del) > 0 && proto.SessionHiddenByDeletion(row, del)
}

// WithoutHubDeleted returns list with any rows currently hidden by hub deletion notes removed.
// Returns list itself without allocation when nothing is hidden.
func (c *Component) WithoutHubDeleted(machine string, list []proto.Session) []proto.Session {
	del := c.hubDeletedAt(machine)
	if len(del) == 0 {
		return list
	}
	for i := range list {
		if !proto.SessionHiddenByDeletion(list[i], del) {
			continue
		}
		out := make([]proto.Session, i, len(list)-1)
		copy(out, list[:i])
		for j := i + 1; j < len(list); j++ {
			if !proto.SessionHiddenByDeletion(list[j], del) {
				out = append(out, list[j])
			}
		}
		return out
	}
	return list
}

// FilterHubDeletedInPlace removes rows currently hidden by hub deletion notes in place, preserving list's backing array.
func (c *Component) FilterHubDeletedInPlace(machine string, list []proto.Session) []proto.Session {
	del := c.hubDeletedAt(machine)
	if len(del) == 0 {
		return list
	}
	n := 0
	for i := range list {
		if !proto.SessionHiddenByDeletion(list[i], del) {
			if n != i {
				list[n] = list[i]
			}
			n++
		}
	}
	return list[:n]
}
